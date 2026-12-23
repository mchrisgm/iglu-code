package source

import (
	"context"
	"crypto/sha1" //nolint:gosec // G505: git names commits by it; nothing is protected
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// PullRequest is one pull request (spec §10, §11.2).
type PullRequest struct {
	Number         int
	Title, Author  string
	Source, Target string // branch names
	WebURL         string
	Draft          bool
	// Head is the newest commit of the source branch.
	Head string
	// State is Open, Closed or Merged.
	State string
	// Fork is the full name of the repository the source branch is in when
	// that is another one, GoneFork once that was deleted, else empty.
	Fork string
	// Checks is ChecksPassed, ChecksFailed or ChecksRunning; empty when
	// there are none, or the person's token cannot read them.
	Checks string
}

// What a pull request and its checks can be.
const (
	Open   = "open"
	Closed = "closed"
	Merged = "merged"

	ChecksPassed  = "passed"
	ChecksFailed  = "failed"
	ChecksRunning = "running"

	// GoneFork is no repository's name.
	GoneFork = "(deleted)"
)

// ErrNoPull means there is no such pull request, or the person cannot see it.
var ErrNoPull = errors.New("source: no such pull request")

// Pulls lists a repository's open pull requests, newest first, if the
// person may clone it.
func (s *Service) Pulls(ctx context.Context, userID, provider, fullName string) ([]PullRequest, error) {
	repo, token, err := s.reach(ctx, userID, provider, fullName)
	if err != nil {
		return nil, err
	}
	return s.providers[provider].PullRequests(ctx, token, repo)
}

// Pull is one pull request, open or not, of a repository the person may
// clone; ErrNoPull when there is none.
func (s *Service) Pull(ctx context.Context, userID, provider, fullName string, number int) (Repo, PullRequest, error) {
	repo, token, err := s.reach(ctx, userID, provider, fullName)
	if err != nil {
		return repo, PullRequest{}, err
	}
	pr, err := s.providers[provider].PullRequest(ctx, token, repo, number)
	return repo, pr, err
}

func (s *Service) reach(ctx context.Context, userID, provider, fullName string) (Repo, string, error) {
	repo, err := s.Repo(ctx, userID, provider, fullName)
	if err != nil {
		return repo, "", err
	}
	token, err := s.tokens(ctx, userID, provider)
	return repo, token, err
}

// githubPull is a pull request as GitHub's REST API gives it.
// https://docs.github.com/en/rest/pulls/pulls
type githubPull struct {
	Number   int     `json:"number"`
	Title    string  `json:"title"`
	Draft    bool    `json:"draft"`
	State    string  `json:"state"`
	MergedAt *string `json:"merged_at"`
	URL      string  `json:"html_url"`
	User     struct {
		Login string `json:"login"`
	} `json:"user"`
	Head struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

func (p githubPull) pull(repo Repo) PullRequest {
	out := PullRequest{Number: p.Number, Title: p.Title, Author: p.User.Login, Source: p.Head.Ref, Target: p.Base.Ref,
		WebURL: p.URL, Draft: p.Draft, Head: p.Head.SHA, State: Open}
	switch {
	case p.Head.Repo == nil:
		out.Fork = GoneFork
	case !strings.EqualFold(p.Head.Repo.FullName, repo.FullName):
		out.Fork = p.Head.Repo.FullName
	}
	switch {
	case p.MergedAt != nil:
		out.State = Merged
	case p.State != "open":
		out.State = Closed
	}
	return out
}

func githubRepoPath(repo Repo) string {
	return "/repos/" + url.PathEscape(repo.Org) + "/" + url.PathEscape(repo.Name)
}

// PullRequests implements Provider: the newest 100 open ones. The GitHub
// App needs "Pull requests: read" for it, and "Checks: read" and "Commit
// statuses: read" for their checks.
func (g *GitHubProvider) PullRequests(ctx context.Context, token string, repo Repo) ([]PullRequest, error) {
	var got []githubPull
	if err := g.get(ctx, token, githubRepoPath(repo)+"/pulls?state=open&per_page=100", &got); err != nil {
		return nil, err
	}
	out := make([]PullRequest, len(got))
	for i, p := range got {
		out[i] = p.pull(repo)
	}
	if len(out) > 0 {
		checks, err := g.checks(ctx, token, repo)
		if err != nil { // the list is worth having without them
			slog.WarnContext(ctx, "the checks of pull requests could not be read", "event", "source.checks_failed", "provider", GitHub, "error", err.Error())
		}
		for i := range out {
			out[i].Checks = checks[out[i].Number]
		}
	}
	return out, nil
}

// PullRequest implements Provider. Its checks are left out.
func (g *GitHubProvider) PullRequest(ctx context.Context, token string, repo Repo, number int) (PullRequest, error) {
	var got githubPull
	status, err := send(ctx, g.client, http.MethodGet, g.api+githubRepoPath(repo)+"/pulls/"+strconv.Itoa(number), githubHeader(token), nil, &got)
	if err := pullError("github", status, err); err != nil {
		return PullRequest{}, err
	}
	return got.pull(repo), nil
}

func pullError(provider string, status int, err error) error {
	switch {
	// 203 is Azure DevOps' sign-in page, which is no JSON.
	case status == http.StatusUnauthorized || status == http.StatusNonAuthoritativeInfo:
		return fmt.Errorf("%s: %w", provider, ErrSignIn)
	case err != nil:
		return fmt.Errorf("%s: %w", provider, err)
	case status == http.StatusNotFound:
		return ErrNoPull
	case status != http.StatusOK:
		return fmt.Errorf("%s: reading a pull request: status %d", provider, status)
	}
	return nil
}

// pullChecks asks for what GitHub shows next to each pull request, checks
// and commit statuses together, in one call; REST would take two for each.
// https://docs.github.com/en/graphql/reference/pulls
const pullChecks = `query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) {
 pullRequests(states: OPEN, first: 100, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { number statusCheckRollup { state } } } } }`

func (g *GitHubProvider) checks(ctx context.Context, token string, repo Repo) (map[int]string, error) {
	var got struct {
		Data struct {
			Repository struct {
				PullRequests struct {
					Nodes []struct {
						Number int `json:"number"`
						Rollup *struct {
							State string `json:"state"`
						} `json:"statusCheckRollup"`
					} `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	status, err := send(ctx, g.client, http.MethodPost, g.api+"/graphql", githubHeader(token),
		map[string]any{"query": pullChecks, "variables": map[string]string{"owner": repo.Org, "name": repo.Name}}, &got)
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("status %d", status)
	}
	if err == nil && len(got.Errors) > 0 {
		err = errors.New(got.Errors[0].Message)
	}
	out := map[int]string{}
	for _, n := range got.Data.Repository.PullRequests.Nodes {
		if n.Rollup != nil {
			out[n.Number] = map[string]string{"SUCCESS": ChecksPassed, "FAILURE": ChecksFailed, "ERROR": ChecksFailed, "PENDING": ChecksRunning, "EXPECTED": ChecksRunning}[n.Rollup.State]
		}
	}
	return out, err
}

// adoPull is a pull request as Azure DevOps gives it.
// https://learn.microsoft.com/en-us/rest/api/azure/devops/git/pull-requests/get-pull-request
type adoPull struct {
	ID         int     `json:"pullRequestId"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	Source     string  `json:"sourceRefName"`
	Target     string  `json:"targetRefName"`
	Draft      bool    `json:"isDraft"`
	Repository adoRepo `json:"repository"`
	CreatedBy  struct {
		Name string `json:"displayName"`
	} `json:"createdBy"`
	LastSource struct {
		ID string `json:"commitId"`
	} `json:"lastMergeSourceCommit"`
	Fork *struct {
		Repository adoRepo `json:"repository"`
	} `json:"forkSource"`
}

type adoRepo struct {
	Name    string `json:"name"`
	Project struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"project"`
}

func (p adoPull) pull(repo Repo) PullRequest {
	out := PullRequest{Number: p.ID, Title: p.Title, Author: p.CreatedBy.Name,
		Source: strings.TrimPrefix(p.Source, "refs/heads/"), Target: strings.TrimPrefix(p.Target, "refs/heads/"),
		WebURL: repo.WebURL + "/pullrequest/" + strconv.Itoa(p.ID), Draft: p.Draft, Head: p.LastSource.ID, State: Open}
	switch p.Status {
	case "completed":
		out.State = Merged
	case "abandoned":
		out.State = Closed
	}
	if p.Fork != nil {
		out.Fork = GoneFork
		if r := p.Fork.Repository; r.Name != "" && r.Project.Name != "" {
			out.Fork = repo.Org + "/" + r.Project.Name + "/" + r.Name
		}
	}
	return out
}

// adoChecked is how many pull requests have their checks read.
// shortcut: Azure DevOps answers for one pull request at a time, so only the
// newest 20 show their checks; ask for the others as they come into view if
// a firm needs more.
const adoChecked = 20

// PullRequests implements Provider: the newest 100 active ones.
func (a *AzureDevOpsProvider) PullRequests(ctx context.Context, token string, repo Repo) ([]PullRequest, error) {
	var got struct {
		Value []adoPull `json:"value"`
	}
	path := strings.TrimPrefix(a.repoPath(repo.Org, repo.Project), a.api) + "/" + url.PathEscape(repo.Name) + "/pullrequests?searchCriteria.status=active&$top=100&api-version=7.1"
	if _, err := a.get(ctx, token, path, &got); err != nil {
		return nil, err
	}
	out := make([]PullRequest, len(got.Value))
	var wg sync.WaitGroup
	for i, p := range got.Value {
		out[i] = p.pull(repo)
		if i < adoChecked {
			wg.Go(func() { out[i].Checks = a.checks(ctx, token, repo, p) })
		}
	}
	wg.Wait()
	return out, nil
}

// checks sums up the builds and status checks a pull request's branch
// policies ask for; a reviewer policy is no check. This is still a preview
// version of the API, so an answer it cannot use shows nothing.
// https://learn.microsoft.com/en-us/rest/api/azure/devops/policy/evaluations/list
func (a *AzureDevOpsProvider) checks(ctx context.Context, token string, repo Repo, p adoPull) string {
	var got struct {
		Value []struct {
			Status        string `json:"status"`
			Configuration struct {
				IsEnabled bool `json:"isEnabled"`
				Type      struct {
					DisplayName string `json:"displayName"`
				} `json:"type"`
			} `json:"configuration"`
		} `json:"value"`
	}
	path := "/" + url.PathEscape(repo.Org) + "/" + url.PathEscape(repo.Project) + "/_apis/policy/evaluations?artifactId=" +
		url.QueryEscape("vstfs:///CodeReview/CodeReviewId/"+p.Repository.Project.ID+"/"+strconv.Itoa(p.ID)) + "&api-version=7.1-preview.1"
	if _, err := a.get(ctx, token, path, &got); err != nil {
		slog.WarnContext(ctx, "the checks of a pull request could not be read", "event", "source.checks_failed", "provider", AzureDevOps, "error", err.Error())
		return ""
	}
	sum := ""
	for _, e := range got.Value {
		if !e.Configuration.IsEnabled || !slices.Contains([]string{"Build", "Status"}, e.Configuration.Type.DisplayName) {
			continue
		}
		switch e.Status {
		case "rejected", "broken":
			return ChecksFailed
		case "queued", "running":
			sum = ChecksRunning
		case "approved":
			if sum == "" {
				sum = ChecksPassed
			}
		}
	}
	return sum
}

// PullRequest implements Provider. Its checks are left out.
func (a *AzureDevOpsProvider) PullRequest(ctx context.Context, token string, repo Repo, number int) (PullRequest, error) {
	var got adoPull
	status, err := send(ctx, a.client, http.MethodGet, a.repoPath(repo.Org, repo.Project)+"/"+url.PathEscape(repo.Name)+
		"/pullrequests/"+strconv.Itoa(number)+"?api-version=7.1", adoHeader(token), nil, &got)
	if err := pullError("azure devops", status, err); err != nil {
		return PullRequest{}, err
	}
	return got.pull(repo), nil
}

// MockPulls changes the pull requests of mock mode (spec §30).
type MockPulls struct {
	mu     sync.Mutex
	states map[string]string
	pushes map[string]int
}

func mockPull(repo string, number int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(number)
}

// Set makes a pull request Open, Closed or Merged.
func (m *MockPulls) Set(repo string, number int, state string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.states == nil {
		m.states = map[string]string{}
	}
	m.states[mockPull(repo, number)] = state
}

// Push gives a pull request a new commit.
func (m *MockPulls) Push(repo string, number int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pushes == nil {
		m.pushes = map[string]int{}
	}
	m.pushes[mockPull(repo, number)]++
}

func (m *MockPulls) now(repo Repo, p PullRequest) PullRequest {
	p.State = Open
	key, pushes := mockPull(repo.FullName, p.Number), 0
	if m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s := m.states[key]; s != "" {
			p.State = s
		}
		pushes = m.pushes[key]
	}
	sum := sha1.Sum([]byte(key + "@" + strconv.Itoa(pushes))) //nolint:gosec // G401: as above
	p.Head = hex.EncodeToString(sum[:])
	p.WebURL = repo.WebURL + "/pull/" + strconv.Itoa(p.Number)
	return p
}

// mockPulls are the pull requests of some mock repositories, by name; the
// others have one.
var mockPulls = map[string][]PullRequest{
	"risk-dashboard": {
		{Number: 14, Title: "Use colours that colour-blind people can tell apart", Author: "Alice Adams", Source: "accessible-colours", Target: "main", Draft: true, Checks: ChecksRunning},
		{Number: 12, Title: "Show yesterday's close next to today's price", Author: "Alice Adams", Source: "previous-close", Target: "main", Checks: ChecksPassed},
		{Number: 9, Title: "Read prices from a CSV file", Author: "Casey Contractor", Source: "csv-prices", Target: "main", Fork: "contractor/risk-dashboard", Checks: ChecksFailed},
	},
	"risk-models": {{Number: 31, Title: "Price swaptions with the new vol surface", Author: "Alice Adams", Source: "swaption-vols", Target: "main", Checks: ChecksPassed}},
	"notebooks":   {},
}

func (m MockProvider) pulls(repo Repo) []PullRequest {
	list, ok := mockPulls[repo.Name]
	if !ok {
		list = []PullRequest{{Number: 1, Title: "Add a risk limit check", Author: "Alice Adams", Source: "develop", Target: "main"}}
	}
	out := make([]PullRequest, len(list))
	for i, p := range list {
		out[i] = m.Pulls.now(repo, p)
	}
	return out
}

// PullRequests implements Provider.
func (m MockProvider) PullRequests(_ context.Context, token string, repo Repo) ([]PullRequest, error) {
	if !strings.HasPrefix(token, m.Prefix) {
		return nil, ErrSignIn
	}
	return slices.DeleteFunc(m.pulls(repo), func(p PullRequest) bool { return p.State != Open }), nil
}

// PullRequest implements Provider.
func (m MockProvider) PullRequest(_ context.Context, token string, repo Repo, number int) (PullRequest, error) {
	if !strings.HasPrefix(token, m.Prefix) {
		return PullRequest{}, ErrSignIn
	}
	list := m.pulls(repo)
	if i := slices.IndexFunc(list, func(p PullRequest) bool { return p.Number == number }); i >= 0 {
		return list[i], nil
	}
	return PullRequest{}, ErrNoPull
}

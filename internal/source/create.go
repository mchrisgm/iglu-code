package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// NewRepo is a repository to create as the person (spec §10.1).
type NewRepo struct {
	Org, Project, Name string
	// Visibility is private or internal.
	Visibility string
	// Template, when set, is a GitHub template repository as owner/repo
	// to generate the new one from.
	Template string
}

// Creator creates repositories as the person, with their own token, so
// the provider's permissions and audit apply (spec §10.1).
type Creator interface {
	// Exists says whether the name is taken in that org (and project).
	Exists(ctx context.Context, token, org, project, name string) (bool, error)
	Create(ctx context.Context, token string, r NewRepo) (Repo, error)
	// AddTeam gives a GitHub team push on the repository.
	AddTeam(ctx context.Context, token, org, team, name string) error
}

// ErrRepoTaken means the provider already has a repository by that name.
var ErrRepoTaken = errors.New("source: the repository name is taken")

// ErrCannotCreate means the provider refused to create the repository for
// the person: they lack the permission there.
var ErrCannotCreate = errors.New("source: the provider refused to create the repository")

// ErrNeedsManage means the person has not allowed Iglu to create Azure
// DevOps repositories, so nothing was sent.
var ErrNeedsManage = errors.New("source: azure devops repository management is not allowed yet")

func (s *Service) creator(provider string) (Creator, error) {
	c, ok := s.providers[provider].(Creator)
	if !ok {
		return nil, fmt.Errorf("source: %s cannot create repositories", provider)
	}
	return c, nil
}

// Exists says whether a repository by that name exists at the provider, as
// far as the person can see.
func (s *Service) Exists(ctx context.Context, userID, provider, org, project, name string) (bool, error) {
	c, err := s.creator(provider)
	if err != nil {
		return false, err
	}
	token, err := s.tokens(ctx, userID, provider)
	if err != nil {
		return false, err
	}
	return c.Exists(ctx, token, org, project, name)
}

// CreateRepo creates a repository as the person and forgets their cached
// list, so the new repository can be cloned at once.
func (s *Service) CreateRepo(ctx context.Context, userID, provider string, r NewRepo) (Repo, error) {
	c, err := s.creator(provider)
	if err != nil {
		return Repo{}, err
	}
	token, err := s.createToken(ctx, userID, provider)
	if err != nil {
		return Repo{}, err
	}
	repo, err := c.Create(ctx, token, r)
	if err != nil {
		return Repo{}, err
	}
	s.mu.Lock()
	delete(s.cache, userID+"/"+provider)
	s.mu.Unlock()
	return repo, nil
}

// createToken is the token that may create repositories: the Azure DevOps
// sign-in token only reads, so it is the push app's there.
func (s *Service) createToken(ctx context.Context, userID, provider string) (string, error) {
	if provider != AzureDevOps {
		return s.tokens(ctx, userID, provider)
	}
	if s.ManageTokens == nil {
		return "", ErrNeedsManage
	}
	token, err := s.ManageTokens(ctx, userID, provider)
	if errors.Is(err, ErrSignIn) {
		return "", fmt.Errorf("%w: %w", ErrNeedsManage, err)
	}
	return token, err
}

// AddTeam gives a GitHub team push on a repository, as the person.
func (s *Service) AddTeam(ctx context.Context, userID, org, team, name string) error {
	c, err := s.creator(GitHub)
	if err != nil {
		return err
	}
	token, err := s.tokens(ctx, userID, GitHub)
	if err != nil {
		return err
	}
	return c.AddTeam(ctx, token, org, team, name)
}

// send makes one request with a JSON body and reads a JSON answer into
// into (when not nil), returning the status for the caller to judge.
func send(ctx context.Context, client *http.Client, method, target string, header http.Header, body, into any) (int, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd)
	if err != nil {
		return 0, err
	}
	req.Header = header
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	if into != nil && res.StatusCode/100 == 2 {
		if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(into); err != nil {
			return res.StatusCode, fmt.Errorf("reading the answer: %w", err)
		}
	}
	return res.StatusCode, nil
}

// Exists implements Creator with GET /repos/{owner}/{repo}: 404 is free.
// A private repository the person cannot see also answers 404; Create
// then finds it taken.
func (g *GitHubProvider) Exists(ctx context.Context, token, org, _, name string) (bool, error) {
	status, err := send(ctx, g.client, http.MethodGet, g.api+"/repos/"+url.PathEscape(org)+"/"+url.PathEscape(name), githubHeader(token), nil, nil)
	switch {
	case err != nil:
		return false, fmt.Errorf("github: %w", err)
	case status == http.StatusOK || status == http.StatusMovedPermanently:
		return true, nil
	case status == http.StatusNotFound:
		return false, nil
	case status == http.StatusUnauthorized:
		return false, fmt.Errorf("github: %w", ErrSignIn)
	}
	return false, fmt.Errorf("github: checking %s/%s: status %d", org, name, status)
}

type githubRepo struct {
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	CloneURL      string `json:"clone_url"`
	HTMLURL       string `json:"html_url"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (r githubRepo) repo(push bool) Repo {
	return Repo{Provider: GitHub, Org: r.Owner.Login, Name: r.Name, FullName: r.FullName, CloneURL: r.CloneURL,
		WebURL: r.HTMLURL, DefaultBranch: r.DefaultBranch, Private: r.Private, CanPush: push}
}

// ownAccount says whether org is the account of the token itself, which has
// its repositories elsewhere in the API than an organisation. Only at home can
// it be.
func (g *GitHubProvider) ownAccount(ctx context.Context, token, org string) (bool, error) {
	if !g.personal {
		return false, nil
	}
	var user struct {
		Login string `json:"login"`
	}
	err := g.get(ctx, token, "/user", &user)
	return strings.EqualFold(user.Login, org), err
}

// Create implements Creator: POST /orgs/{org}/repos, at home POST /user/repos
// for the person's own account, or POST
// /repos/{template_owner}/{template_repo}/generate for a template
// repository. All answer 201; 422 is a taken name (or another refusal
// GitHub validates), 403 a missing permission.
func (g *GitHubProvider) Create(ctx context.Context, token string, r NewRepo) (Repo, error) {
	var got githubRepo
	var status int
	var err error
	if r.Template != "" {
		owner, name, ok := strings.Cut(r.Template, "/")
		if !ok {
			return Repo{}, fmt.Errorf("github: template %q is not owner/repo", r.Template)
		}
		status, err = send(ctx, g.client, http.MethodPost, g.api+"/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(name)+"/generate", githubHeader(token),
			map[string]any{"owner": r.Org, "name": r.Name, "private": true}, &got)
	} else if own, ownErr := g.ownAccount(ctx, token, r.Org); ownErr != nil {
		return Repo{}, ownErr
	} else if own {
		// "internal" is for organisations, so this one is always private.
		status, err = send(ctx, g.client, http.MethodPost, g.api+"/user/repos", githubHeader(token),
			map[string]any{"name": r.Name, "private": true}, &got)
	} else {
		status, err = send(ctx, g.client, http.MethodPost, g.api+"/orgs/"+url.PathEscape(r.Org)+"/repos", githubHeader(token),
			map[string]any{"name": r.Name, "visibility": r.Visibility}, &got)
	}
	switch {
	case err != nil:
		return Repo{}, fmt.Errorf("github: %w", err)
	case status == http.StatusCreated:
		return got.repo(true), nil
	case status == http.StatusUnauthorized:
		return Repo{}, fmt.Errorf("github: %w", ErrSignIn)
	case status == http.StatusForbidden || status == http.StatusNotFound:
		return Repo{}, fmt.Errorf("github: %w", ErrCannotCreate)
	case status == http.StatusUnprocessableEntity:
		// shortcut: GitHub answers 422 for any failed validation; a check
		// for the name just before creating makes "taken" the likely one.
		return Repo{}, fmt.Errorf("github: %w", ErrRepoTaken)
	}
	return Repo{}, fmt.Errorf("github: creating %s/%s: status %d", r.Org, r.Name, status)
}

// AddTeam implements Creator: PUT /orgs/{org}/teams/{team}/repos/{org}/{repo}
// with permission push, which answers 204.
func (g *GitHubProvider) AddTeam(ctx context.Context, token, org, team, name string) error {
	status, err := send(ctx, g.client, http.MethodPut,
		g.api+"/orgs/"+url.PathEscape(org)+"/teams/"+url.PathEscape(team)+"/repos/"+url.PathEscape(org)+"/"+url.PathEscape(name),
		githubHeader(token), map[string]any{"permission": "push"}, nil)
	switch {
	case err != nil:
		return fmt.Errorf("github: %w", err)
	case status == http.StatusNoContent:
		return nil
	case status == http.StatusUnauthorized:
		return fmt.Errorf("github: %w", ErrSignIn)
	}
	return fmt.Errorf("github: adding team %s to %s/%s: status %d", team, org, name, status)
}

func (a *AzureDevOpsProvider) repoPath(org, project string) string {
	return a.api + "/" + url.PathEscape(org) + "/" + url.PathEscape(project) + "/_apis/git/repositories"
}

// Exists implements Creator with Get Repository, which takes the name in
// place of the id.
func (a *AzureDevOpsProvider) Exists(ctx context.Context, token, org, project, name string) (bool, error) {
	status, err := send(ctx, a.client, http.MethodGet, a.repoPath(org, project)+"/"+url.PathEscape(name)+"?api-version=7.1", adoHeader(token), nil, nil)
	switch {
	case err != nil:
		return false, fmt.Errorf("azure devops: %w", err)
	case status == http.StatusOK:
		return true, nil
	// shortcut: Microsoft documents only 200 here; 404 for a missing
	// repository is what the service answers, not a documented contract.
	case status == http.StatusNotFound:
		return false, nil
	case status == http.StatusUnauthorized || status == http.StatusNonAuthoritativeInfo:
		return false, fmt.Errorf("azure devops: %w", ErrSignIn)
	}
	return false, fmt.Errorf("azure devops: checking %s: status %d", name, status)
}

// Create implements Creator: POST
// {org}/{project}/_apis/git/repositories?api-version=7.1 with the name,
// which answers 201 with the repository. It needs the person's
// create-repository permission in that project (scope vso.code_manage).
// Azure DevOps has no internal visibility per repository: the project's
// visibility applies.
func (a *AzureDevOpsProvider) Create(ctx context.Context, token string, r NewRepo) (Repo, error) {
	var got struct {
		Name   string `json:"name"`
		WebURL string `json:"webUrl"`
	}
	status, err := send(ctx, a.client, http.MethodPost, a.repoPath(r.Org, r.Project)+"?api-version=7.1", adoHeader(token),
		map[string]any{"name": r.Name}, &got)
	switch {
	case err != nil:
		return Repo{}, fmt.Errorf("azure devops: %w", err)
	case status == http.StatusCreated:
		return Repo{Provider: AzureDevOps, Org: r.Org, Project: r.Project, Name: got.Name,
			FullName:      r.Org + "/" + r.Project + "/" + got.Name,
			CloneURL:      a.api + "/" + url.PathEscape(r.Org) + "/" + url.PathEscape(r.Project) + "/_git/" + url.PathEscape(got.Name),
			WebURL:        got.WebURL,
			DefaultBranch: "", Private: true, CanPush: true}, nil
	case status == http.StatusUnauthorized || status == http.StatusNonAuthoritativeInfo:
		return Repo{}, fmt.Errorf("azure devops: %w", ErrSignIn)
	case status == http.StatusForbidden:
		return Repo{}, fmt.Errorf("azure devops: %w", ErrCannotCreate)
	// shortcut: 409 for a taken name is not in Microsoft's table either;
	// the name is checked just before, so a race is the only way here.
	case status == http.StatusConflict:
		return Repo{}, fmt.Errorf("azure devops: %w", ErrRepoTaken)
	}
	return Repo{}, fmt.Errorf("azure devops: creating %s: status %d", r.Name, status)
}

// AddTeam implements Creator; Azure DevOps has no teams on repositories.
func (a *AzureDevOpsProvider) AddTeam(context.Context, string, string, string, string) error {
	return errors.New("azure devops: teams are not added to repositories")
}

// MockMade remembers the repositories created in mock mode, so they list
// and collide like real ones.
type MockMade struct {
	mu    sync.Mutex
	repos []Repo
}

func (m MockProvider) made() []Repo {
	if m.Made == nil {
		return nil
	}
	m.Made.mu.Lock()
	defer m.Made.mu.Unlock()
	var out []Repo
	for _, r := range m.Made.repos {
		if r.Provider == m.Name {
			out = append(out, r)
		}
	}
	return out
}

// Exists implements Creator. A name starting with "taken-" is always
// taken, so a demo can show a collision.
func (m MockProvider) Exists(ctx context.Context, token, org, project, name string) (bool, error) {
	repos, err := m.Repos(ctx, token)
	if err != nil {
		return false, err
	}
	if strings.HasPrefix(name, "taken-") {
		return true, nil
	}
	for _, r := range repos {
		if strings.EqualFold(r.Org, org) && strings.EqualFold(r.Project, project) && strings.EqualFold(r.Name, name) {
			return true, nil
		}
	}
	return false, nil
}

// Create implements Creator.
func (m MockProvider) Create(ctx context.Context, token string, r NewRepo) (Repo, error) {
	taken, err := m.Exists(ctx, token, r.Org, r.Project, r.Name)
	if err != nil {
		return Repo{}, err
	}
	if taken {
		return Repo{}, ErrRepoTaken
	}
	full := r.Org + "/" + r.Name
	if r.Project != "" {
		full = r.Org + "/" + r.Project + "/" + r.Name
	}
	repo := Repo{Provider: m.Name, Org: r.Org, Project: r.Project, Name: r.Name, FullName: full,
		CloneURL: "https://git.mock.invalid/" + full + ".git", WebURL: "https://git.mock.invalid/" + full,
		DefaultBranch: "main", Private: true, CanPush: true}
	if m.Made != nil {
		m.Made.mu.Lock()
		m.Made.repos = append(m.Made.repos, repo)
		m.Made.mu.Unlock()
	}
	return repo, nil
}

// AddTeam implements Creator. A team named "missing" fails, so a demo can
// show a step to retry.
func (m MockProvider) AddTeam(_ context.Context, token, _, team, _ string) error {
	if !strings.HasPrefix(token, m.Prefix) {
		return ErrSignIn
	}
	if team == "missing" {
		return errors.New("mock: no such team")
	}
	return nil
}

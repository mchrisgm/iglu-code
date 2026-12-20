package source

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// githubAPIVersion is the REST API version these calls were checked
// against (as internal/github).
const githubAPIVersion = "2026-03-10"

// GitHubConfig is where the firm's GitHub is and which organisations count.
type GitHubConfig struct {
	// APIURL is GitHub's REST API; empty means api.github.com.
	APIURL string
	// Orgs are the firm's organisations (GITHUB_ORGS): only installations
	// of the GitHub App on these are listed.
	Orgs []string
}

// GitHubProvider lists repositories through the firm's GitHub App, as the
// person: the installations they can reach, then the repositories they
// have explicit access to in each (GET /user/installations and
// /user/installations/{id}/repositories). GitHub enforces org SSO and
// repository permissions.
type GitHubProvider struct {
	api    string
	orgs   []string
	client *http.Client
}

// NewGitHub returns a GitHub provider.
func NewGitHub(cfg GitHubConfig) *GitHubProvider {
	api := cfg.APIURL
	if api == "" {
		api = "https://api.github.com"
	}
	return &GitHubProvider{api: strings.TrimSuffix(api, "/"), orgs: cfg.Orgs, client: &http.Client{Timeout: 15 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.GitHub)}}}
}

// githubPages bounds how many pages of 100 are read per list.
// shortcut: a person with more than 5,000 repositories in one installation
// (or a repository with more than 5,000 branches) sees the first 5,000;
// raise it, or add a search box, if a firm ever hits it.
const githubPages = 50

// Repos implements Provider.
func (g *GitHubProvider) Repos(ctx context.Context, token string) ([]Repo, error) {
	var installs struct {
		Installations []struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
			} `json:"account"`
		} `json:"installations"`
	}
	if err := g.get(ctx, token, "/user/installations?per_page=100", &installs); err != nil {
		return nil, err
	}
	repos := []Repo{}
	for _, in := range installs.Installations {
		if !slices.ContainsFunc(g.orgs, func(o string) bool { return strings.EqualFold(o, in.Account.Login) }) {
			continue
		}
		for page := 1; page <= githubPages; page++ {
			var got struct {
				Repositories []struct {
					Name          string `json:"name"`
					FullName      string `json:"full_name"`
					Private       bool   `json:"private"`
					DefaultBranch string `json:"default_branch"`
					CloneURL      string `json:"clone_url"`
					HTMLURL       string `json:"html_url"`
					Owner         struct {
						Login string `json:"login"`
					} `json:"owner"`
					Permissions struct {
						Push bool `json:"push"`
					} `json:"permissions"`
				} `json:"repositories"`
			}
			path := "/user/installations/" + strconv.FormatInt(in.ID, 10) + "/repositories?per_page=100&page=" + strconv.Itoa(page)
			if err := g.get(ctx, token, path, &got); err != nil {
				return nil, err
			}
			for _, r := range got.Repositories {
				repos = append(repos, Repo{
					Provider: GitHub, Org: r.Owner.Login, Name: r.Name, FullName: r.FullName,
					CloneURL: r.CloneURL, WebURL: r.HTMLURL, DefaultBranch: r.DefaultBranch,
					Private: r.Private, CanPush: r.Permissions.Push,
				})
			}
			if len(got.Repositories) < 100 {
				break
			}
		}
	}
	return repos, nil
}

// Branches implements Provider.
func (g *GitHubProvider) Branches(ctx context.Context, token string, repo Repo) ([]string, error) {
	branches := []string{}
	for page := 1; page <= githubPages; page++ {
		var got []struct {
			Name string `json:"name"`
		}
		path := "/repos/" + url.PathEscape(repo.Org) + "/" + url.PathEscape(repo.Name) + "/branches?per_page=100&page=" + strconv.Itoa(page)
		if err := g.get(ctx, token, path, &got); err != nil {
			return nil, err
		}
		for _, b := range got {
			branches = append(branches, b.Name)
		}
		if len(got) < 100 {
			break
		}
	}
	return branches, nil
}

func (g *GitHubProvider) get(ctx context.Context, token, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api+path, nil)
	if err != nil {
		return fmt.Errorf("github: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	res, err := g.client.Do(req)
	if err != nil {
		return fmt.Errorf("github: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return fmt.Errorf("github: %s: %w", path, ErrSignIn)
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("github: %s: status %d", path, res.StatusCode)
	}
	// A page of 100 repositories is well under 4 MiB.
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(into); err != nil {
		return fmt.Errorf("github: %s: reading the answer: %w", path, err)
	}
	return nil
}

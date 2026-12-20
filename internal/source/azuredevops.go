package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// AzureDevOpsConfig is where the firm's Azure DevOps is and which
// organisations count.
type AzureDevOpsConfig struct {
	// APIURL is Azure DevOps; empty means https://dev.azure.com.
	APIURL string
	// Orgs are the firm's organisations (ADO_ORGS).
	Orgs []string
}

// AzureDevOpsProvider lists repositories with the person's own Entra token
// for Azure DevOps (scope vso.code), one organisation at a time, so they see
// only what Azure DevOps already lets them see (spec §10).
type AzureDevOpsProvider struct {
	api    string
	orgs   []string
	client *http.Client
}

// NewAzureDevOps returns an Azure DevOps provider.
func NewAzureDevOps(cfg AzureDevOpsConfig) *AzureDevOpsProvider {
	api := cfg.APIURL
	if api == "" {
		api = "https://dev.azure.com"
	}
	return &AzureDevOpsProvider{api: strings.TrimSuffix(api, "/"), orgs: cfg.Orgs, client: &http.Client{Timeout: 15 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.AzureDevOps)}}}
}

// adoPages bounds how many pages of 1,000 branches are read.
// shortcut: a repository with more than 5,000 branches shows the first
// 5,000; add a search box if a firm ever hits it.
const adoPages = 5

// Repos implements Provider. The organisation-wide repository list carries
// each repository's project, so one call per organisation is enough. An
// organisation that refuses the person (not a member) is left out; if every
// one refuses, the token is the problem.
func (a *AzureDevOpsProvider) Repos(ctx context.Context, token string) ([]Repo, error) {
	repos := []Repo{}
	refused := 0
	for _, org := range a.orgs {
		var got struct {
			Value []struct {
				Name          string `json:"name"`
				DefaultBranch string `json:"defaultBranch"`
				WebURL        string `json:"webUrl"`
				IsDisabled    bool   `json:"isDisabled"`
				Project       struct {
					Name       string `json:"name"`
					Visibility string `json:"visibility"`
				} `json:"project"`
			} `json:"value"`
		}
		_, err := a.get(ctx, token, "/"+url.PathEscape(org)+"/_apis/git/repositories?api-version=7.1", &got)
		if errors.Is(err, ErrSignIn) {
			refused++
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, r := range got.Value {
			if r.IsDisabled {
				continue
			}
			repos = append(repos, Repo{
				Provider: AzureDevOps, Org: org, Project: r.Project.Name, Name: r.Name,
				FullName: org + "/" + r.Project.Name + "/" + r.Name,
				// The documented clone address, without the user name
				// Azure DevOps puts in remoteUrl.
				CloneURL:      a.api + "/" + url.PathEscape(org) + "/" + url.PathEscape(r.Project.Name) + "/_git/" + url.PathEscape(r.Name),
				WebURL:        r.WebURL,
				DefaultBranch: strings.TrimPrefix(r.DefaultBranch, "refs/heads/"),
				Private:       r.Project.Visibility != "public",
				// Azure DevOps does not say here whether the person may push.
			})
		}
	}
	if refused > 0 && refused == len(a.orgs) {
		return nil, fmt.Errorf("azure devops: %w", ErrSignIn)
	}
	return repos, nil
}

// Branches implements Provider: the repository's refs under heads/, paged
// by the continuation token Azure DevOps returns in a header.
func (a *AzureDevOpsProvider) Branches(ctx context.Context, token string, repo Repo) ([]string, error) {
	base := "/" + url.PathEscape(repo.Org) + "/" + url.PathEscape(repo.Project) + "/_apis/git/repositories/" + url.PathEscape(repo.Name) +
		"/refs?filter=heads/&$top=1000&api-version=7.1"
	branches := []string{}
	next := ""
	for page := 0; page < adoPages; page++ {
		path := base
		if next != "" {
			path += "&continuationToken=" + url.QueryEscape(next)
		}
		var got struct {
			Value []struct {
				Name string `json:"name"`
			} `json:"value"`
		}
		h, err := a.get(ctx, token, path, &got)
		if err != nil {
			return nil, err
		}
		for _, r := range got.Value {
			branches = append(branches, strings.TrimPrefix(r.Name, "refs/heads/"))
		}
		if next = h.Get("X-MS-ContinuationToken"); next == "" {
			break
		}
	}
	return branches, nil
}

func (a *AzureDevOpsProvider) get(ctx context.Context, token, path string, into any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.api+path, nil)
	if err != nil {
		return nil, fmt.Errorf("azure devops: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("azure devops: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	// 203 is Azure DevOps' sign-in page, served to a token it does not take.
	case http.StatusUnauthorized, http.StatusNonAuthoritativeInfo:
		return nil, fmt.Errorf("azure devops: %s: %w", req.URL.Path, ErrSignIn)
	default:
		return nil, fmt.Errorf("azure devops: %s: status %d", req.URL.Path, res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(into); err != nil {
		return nil, fmt.Errorf("azure devops: %s: reading the answer: %w", req.URL.Path, err)
	}
	return res.Header, nil
}

package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// PullRequest is one open pull request (spec §10).
type PullRequest struct {
	Number         int
	Title, Author  string
	Source, Target string // branch names
	WebURL         string
	Draft          bool
}

// ErrNoFile means there is no such file at that ref.
var ErrNoFile = errors.New("source: no such file")

// maxFile bounds ReadFile: it is for settings files, not data.
const maxFile = 1 << 20

// readFile fetches one file's bytes. A path that is not a plain relative
// one is refused before it reaches a URL.
func readFile(client *http.Client, req *http.Request, path string) ([]byte, string, error) {
	if !fs.ValidPath(path) || path == "." {
		return nil, "", ErrNoFile
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, "", ErrNoFile
	case http.StatusUnauthorized, http.StatusNonAuthoritativeInfo:
		return nil, "", ErrSignIn
	default:
		return nil, "", fmt.Errorf("status %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxFile+1))
	if err == nil && len(b) > maxFile {
		err = errors.New("the file is over 1 MiB")
	}
	return b, res.Header.Get("Content-Type"), err
}

// PullRequests implements Provider: the newest 100 open ones. The GitHub
// App needs "Pull requests: read" for it.
func (g *GitHubProvider) PullRequests(ctx context.Context, token string, repo Repo) ([]PullRequest, error) {
	var got []struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		Draft  bool   `json:"draft"`
		URL    string `json:"html_url"`
		User   struct {
			Login string `json:"login"`
		} `json:"user"`
		Head, Base struct {
			Ref string `json:"ref"`
		}
	}
	if err := g.get(ctx, token, "/repos/"+url.PathEscape(repo.Org)+"/"+url.PathEscape(repo.Name)+"/pulls?state=open&per_page=100", &got); err != nil {
		return nil, err
	}
	out := []PullRequest{}
	for _, p := range got {
		out = append(out, PullRequest{Number: p.Number, Title: p.Title, Author: p.User.Login, Source: p.Head.Ref, Target: p.Base.Ref, WebURL: p.URL, Draft: p.Draft})
	}
	return out, nil
}

// ReadFile implements Provider.
func (g *GitHubProvider) ReadFile(ctx context.Context, token string, repo Repo, ref, path string) ([]byte, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api+"/repos/"+url.PathEscape(repo.Org)+"/"+url.PathEscape(repo.Name)+
		"/contents/"+strings.Join(parts, "/")+"?ref="+url.QueryEscape(ref), nil)
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	req.Header = githubHeader(token)
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	b, kind, err := readFile(g.client, req, path)
	// A folder comes back as its JSON listing instead of raw bytes.
	if err == nil && strings.HasPrefix(kind, "application/json") {
		err = ErrNoFile
	}
	if err != nil {
		return nil, fmt.Errorf("github: reading %s: %w", path, err)
	}
	return b, nil
}

// PullRequests implements Provider: the newest 100 active ones.
func (a *AzureDevOpsProvider) PullRequests(ctx context.Context, token string, repo Repo) ([]PullRequest, error) {
	var got struct {
		Value []struct {
			ID        int    `json:"pullRequestId"`
			Title     string `json:"title"`
			Source    string `json:"sourceRefName"`
			Target    string `json:"targetRefName"`
			Draft     bool   `json:"isDraft"`
			CreatedBy struct {
				Name string `json:"displayName"`
			} `json:"createdBy"`
		} `json:"value"`
	}
	path := strings.TrimPrefix(a.repoPath(repo.Org, repo.Project), a.api) + "/" + url.PathEscape(repo.Name) + "/pullrequests?searchCriteria.status=active&$top=100&api-version=7.1"
	if _, err := a.get(ctx, token, path, &got); err != nil {
		return nil, err
	}
	out := []PullRequest{}
	for _, p := range got.Value {
		out = append(out, PullRequest{Number: p.ID, Title: p.Title, Author: p.CreatedBy.Name,
			Source: strings.TrimPrefix(p.Source, "refs/heads/"), Target: strings.TrimPrefix(p.Target, "refs/heads/"),
			WebURL: repo.WebURL + "/pullrequest/" + strconv.Itoa(p.ID), Draft: p.Draft})
	}
	return out, nil
}

// ReadFile implements Provider. Azure DevOps is told what kind of ref it
// has: a full commit id, a tag under refs/tags/, else a branch.
func (a *AzureDevOpsProvider) ReadFile(ctx context.Context, token string, repo Repo, ref, path string) ([]byte, error) {
	kind := "branch"
	if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		ref, kind = tag, "tag"
	} else if len(ref) == 40 && strings.Trim(ref, "0123456789abcdef") == "" {
		kind = "commit"
	}
	ref = strings.TrimPrefix(ref, "refs/heads/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.repoPath(repo.Org, repo.Project)+"/"+url.PathEscape(repo.Name)+
		"/items?path="+url.QueryEscape("/"+path)+"&versionDescriptor.version="+url.QueryEscape(ref)+
		"&versionDescriptor.versionType="+kind+"&$format=octetStream&api-version=7.1", nil)
	if err != nil {
		return nil, fmt.Errorf("azure devops: %w", err)
	}
	req.Header = adoHeader(token)
	req.Header.Set("Accept", "application/octet-stream")
	b, _, err := readFile(a.client, req, path)
	if err != nil {
		return nil, fmt.Errorf("azure devops: reading %s: %w", path, err)
	}
	return b, nil
}

// PullRequests implements Provider.
func (m MockProvider) PullRequests(_ context.Context, token string, repo Repo) ([]PullRequest, error) {
	if !strings.HasPrefix(token, m.Prefix) {
		return nil, ErrSignIn
	}
	return []PullRequest{{Number: 1, Title: "Add a risk limit check", Author: "Alice Adams",
		Source: "develop", Target: "main", WebURL: repo.WebURL + "/pull/1"}}, nil
}

// ReadFile implements Provider: every repository has a README.md, and some
// have a file for Iglu.
func (m MockProvider) ReadFile(_ context.Context, token string, repo Repo, _, path string) ([]byte, error) {
	if !strings.HasPrefix(token, m.Prefix) {
		return nil, ErrSignIn
	}
	if path == "README.md" {
		return []byte("# " + repo.Name + "\n"), nil
	}
	if text, ok := MockFiles[repo.Name+"/"+path]; ok {
		return []byte(text), nil
	}
	return nil, ErrNoFile
}

// MockFiles are the setup files of the mock repositories (spec §30), by
// repository and path. The mock agents read them as their clones.
var MockFiles = map[string]string{
	"risk-dashboard/.iglu.yml": `version: 1
template: base
size: { cores: 2, memory_mb: 4096 }
network: { egress_sets: [python-docs] }
runtimes: { python: "3.12" }
extensions: [ms-python.python, ms-toolsai.jupyter]
env: { APP_ENV: dev, DESK: rates }
setup:
  - name: Install dependencies
    run: ["uv", "sync"]
    timeout_minutes: 10
  - name: Load sample data
    run: ["python", "scripts/sample_data.py", "--days", "30"]
sites:
  - { label: Dashboard, port: 8501, start: ["streamlit", "run", "app.py", "--server.port", "8501"] }
jobs:
  - name: Nightly refresh
    run: ["python", "scripts/refresh.py"]
`,
	// The variable makes the mock agents fail the step.
	"risk-models/.iglu.yml": `version: 1
setup:
  - name: Install dependencies
    run: ["uv", "sync"]
  - name: Build the pricing library
    run: ["env", "IGLU_MOCK_EXIT=2", "make", "build"]
`,
	"pricing/.iglu.yml": `version: 1
size: { cores: two }
setup:
  - name: Install dependencies
`,
	"iglu-demo/.devcontainer/devcontainer.json": `{
  // The parts Iglu reads.
  "image": "mcr.microsoft.com/devcontainers/python:3",
  "customizations": { "vscode": { "extensions": ["ms-python.python"] } },
  "forwardPorts": [8000],
  "postCreateCommand": "pip install -r requirements.txt",
}
`,
	"notebooks/.iglu.yml": `version: 1
setup:
  - name: Install dependencies
    run: ["uv", "sync"]
`,
}

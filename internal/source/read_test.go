package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// server answers each request URI with a type and a body, else 404.
func server(t *testing.T, answers map[string][2]string) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := answers[r.URL.RequestURI()]
		if !ok || r.Header.Get("Authorization") != "Bearer tok" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", a[0])
		_, _ = w.Write([]byte(a[1]))
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func TestProvidersListPullRequestsAndReadFiles(t *testing.T) {
	ctx := context.Background()
	gh := NewGitHub(GitHubConfig{APIURL: server(t, map[string][2]string{
		"/repos/firm/app/pulls?state=open&per_page=100": {"application/json",
			`[{"number":7,"title":"Fix","user":{"login":"alice"},"state":"open","head":{"ref":"fix","sha":"abc","repo":{"full_name":"Firm/app"}},"base":{"ref":"main"},"html_url":"https://gh/7","draft":true}]`},
		"/graphql": {"application/json", `{"data":{"repository":{"pullRequests":{"nodes":[{"number":7,"statusCheckRollup":{"state":"SUCCESS"}},{"number":6,"statusCheckRollup":null}]}}}}`},
		"/repos/firm/app/contents/.iglu/a%20b.yml?ref=refs%2Fpull%2F7%2Fhead": {"application/vnd.github.raw+json", "a: 1\n"},
		"/repos/firm/app/contents/.iglu?ref=main":                             {"application/json; charset=utf-8", "[]"},
	})})
	ado := NewAzureDevOps(AzureDevOpsConfig{APIURL: server(t, map[string][2]string{
		"/firm/Quant/_apis/git/repositories/app/pullrequests?searchCriteria.status=active&$top=100&api-version=7.1": {"application/json",
			`{"value":[{"pullRequestId":7,"title":"Fix","createdBy":{"displayName":"alice"},"sourceRefName":"refs/heads/fix","targetRefName":"refs/heads/main","isDraft":true,"status":"active",
				"lastMergeSourceCommit":{"commitId":"abc"},"repository":{"name":"app","project":{"id":"p-1","name":"Quant"}}}]}`},
		"/firm/Quant/_apis/policy/evaluations?artifactId=vstfs%3A%2F%2F%2FCodeReview%2FCodeReviewId%2Fp-1%2F7&api-version=7.1-preview.1": {"application/json",
			`{"value":[{"status":"approved","configuration":{"isEnabled":true,"type":{"displayName":"Build"}}},
				{"status":"queued","configuration":{"isEnabled":true,"type":{"displayName":"Minimum number of reviewers"}}},
				{"status":"rejected","configuration":{"isEnabled":false,"type":{"displayName":"Status"}}}]}`},
		"/firm/Quant/_apis/git/repositories/app/items?path=%2F.iglu%2Fa+b.yml&versionDescriptor.version=v1&versionDescriptor.versionType=tag&$format=octetStream&api-version=7.1": {"application/octet-stream", "a: 1\n"},
	})})
	for _, c := range []struct {
		name string
		p    Provider
		repo Repo
		ref  string
		web  string
	}{
		{"github", gh, Repo{Org: "firm", Name: "app", FullName: "firm/app"}, "refs/pull/7/head", "https://gh/7"},
		{"azure devops", ado, Repo{Org: "firm", Project: "Quant", Name: "app", WebURL: "https://ado/app"}, "refs/tags/v1", "https://ado/app/pullrequest/7"},
	} {
		prs, err := c.p.PullRequests(ctx, "tok", c.repo)
		want := PullRequest{Number: 7, Title: "Fix", Author: "alice", Source: "fix", Target: "main", WebURL: c.web, Draft: true, Head: "abc", State: Open, Checks: ChecksPassed}
		if err != nil || len(prs) != 1 || prs[0] != want {
			t.Errorf("%s: pull requests = %+v, %v", c.name, prs, err)
		}
		if b, err := c.p.ReadFile(ctx, "tok", c.repo, c.ref, ".iglu/a b.yml"); err != nil || string(b) != "a: 1\n" {
			t.Errorf("%s: file = %q, %v", c.name, b, err)
		}
		if _, err := c.p.ReadFile(ctx, "tok", c.repo, "main", "none"); !errors.Is(err, ErrNoFile) {
			t.Errorf("%s: a missing file = %v", c.name, err)
		}
		// A path cannot climb out of the repository's part of the API.
		if _, err := c.p.ReadFile(ctx, "tok", c.repo, c.ref, "../../other"); !errors.Is(err, ErrNoFile) {
			t.Errorf("%s: a climbing path = %v", c.name, err)
		}
	}
	if _, err := gh.ReadFile(ctx, "tok", Repo{Org: "firm", Name: "app"}, "main", ".iglu"); !errors.Is(err, ErrNoFile) {
		t.Errorf("a folder = %v", err)
	}
	mock := MockProvider{Name: GitHub, Prefix: "tok"}
	if prs, err := mock.PullRequests(ctx, "tok", Repo{}); err != nil || len(prs) != 1 {
		t.Errorf("mock pull requests = %+v, %v", prs, err)
	}
	if _, err := mock.ReadFile(ctx, "nope", Repo{}, "main", ".iglu.yml"); !errors.Is(err, ErrSignIn) {
		t.Errorf("mock without a token = %v", err)
	}
}

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/source"
)

type sourceEnts struct{}

func (sourceEnts) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{
		"source.providers":           {Value: json.RawMessage(`["github"]`)},
		"source.repo_allow_patterns": {Value: json.RawMessage(`["firm/*"]`)},
	}, nil
}

func TestReposAndBranchesAreListedForThePerson(t *testing.T) {
	s, _ := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	if rec := call(s, http.MethodGet, "/api/repos", alice); rec.Code != http.StatusOK || decode[struct{ Repos []Repo }](t, rec).Repos == nil {
		t.Fatalf("without providers = %d %s", rec.Code, rec.Body)
	}

	tokens := func(_ context.Context, _, _ string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok"}}, tokens, sourceEnts{})
	got := decode[struct {
		Repos    []Repo
		Problems []any
	}](t, call(s, http.MethodGet, "/api/repos?refresh=true", alice))
	if len(got.Repos) != 2 || got.Repos[0].FullName != "firm/iglu-demo" || got.Repos[0].Project != nil || !got.Repos[0].CanPush || len(got.Problems) != 0 {
		t.Errorf("repos %+v, problems %v", got.Repos, got.Problems)
	}
	rec := call(s, http.MethodGet, "/api/repos/branches?provider=github&repo=firm/iglu-demo", alice)
	if b := decode[struct{ Branches []string }](t, rec).Branches; rec.Code != http.StatusOK || len(b) != 2 {
		t.Errorf("branches = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/repos/branches?provider=github&repo=firm-ds/notebooks", alice); rec.Code != http.StatusNotFound {
		t.Errorf("a repository outside the patterns = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/repos"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}

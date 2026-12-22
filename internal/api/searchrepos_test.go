package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/source"
)

// Spec §29.2: repositories from the cached provider lists are searchable, and
// a search never asks a provider itself.
func TestSearchFindsCachedProviderRepos(t *testing.T) {
	s, _ := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok"}}, tokens, sourceEnts{})
	found := func() []SearchResult {
		for _, g := range decode[SearchResults](t, send(s, http.MethodGet, "/api/search?q=risk+dash", "", alice)).Groups {
			if g.Type == "repo" {
				return g.Results
			}
		}
		return nil
	}
	if got := found(); len(got) != 0 {
		t.Errorf("before the list was read: %+v", got)
	}
	send(s, http.MethodGet, "/api/repos", "", alice)
	if got := found(); len(got) != 1 || got[0].Id != "github firm/risk-dashboard" || got[0].Link != nil {
		t.Errorf("cached repos = %+v", got)
	}
	// Outside the person's patterns.
	if got := decode[SearchResults](t, send(s, http.MethodGet, "/api/search?q=notebooks&type=repo", "", alice)); len(got.Groups) != 0 {
		t.Errorf("a repository they may not clone: %+v", got.Groups)
	}
}

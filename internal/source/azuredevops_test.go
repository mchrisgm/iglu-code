package source

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestAzureDevOpsListsTheReposOfTheAllowedOrgs(t *testing.T) {
	var refsPages []string
	ado := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ado-alice" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("api-version") != "7.1" {
			t.Errorf("%s without api-version 7.1", r.URL)
		}
		switch r.URL.EscapedPath() {
		case "/firm/_apis/git/repositories":
			_, _ = w.Write([]byte(`{"count":3,"value":[
				{"id":"r1","name":"risk models","defaultBranch":"refs/heads/main","webUrl":"https://dev.azure.com/firm/Quant%20Research/_git/risk%20models",
				 "remoteUrl":"https://firm@dev.azure.com/firm/Quant%20Research/_git/risk%20models","project":{"name":"Quant Research","visibility":"private"}},
				{"id":"r2","name":"old","isDisabled":true,"project":{"name":"Quant Research","visibility":"private"}},
				{"id":"r3","name":"empty","project":{"name":"Ops","visibility":"private"}}]}`))
		case "/elsewhere/_apis/git/repositories":
			// Not a member of this org: Azure DevOps answers as if signed out.
			w.WriteHeader(http.StatusUnauthorized)
		case "/firm/Quant%20Research/_apis/git/repositories/risk%20models/refs":
			if q := r.URL.Query(); q.Get("filter") != "heads/" || q.Get("$top") != "1000" {
				t.Errorf("refs asked with %s", r.URL.RawQuery)
			}
			refsPages = append(refsPages, r.URL.Query().Get("continuationToken"))
			if r.URL.Query().Get("continuationToken") == "" {
				w.Header().Set("X-MS-ContinuationToken", "next")
				_, _ = w.Write([]byte(`{"count":1,"value":[{"name":"refs/heads/main"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"count":1,"value":[{"name":"refs/heads/feature/x"}]}`))
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ado.Close()
	p := NewAzureDevOps(AzureDevOpsConfig{APIURL: ado.URL, Orgs: []string{"firm", "elsewhere"}})

	repos, err := p.Repos(context.Background(), "ado-alice")
	if err != nil || len(repos) != 2 {
		t.Fatalf("Repos = %+v, %v; want the two enabled repositories of firm", repos, err)
	}
	r := repos[0]
	if r.Provider != AzureDevOps || r.Org != "firm" || r.Project != "Quant Research" || r.Name != "risk models" ||
		r.FullName != "firm/Quant Research/risk models" || r.DefaultBranch != "main" || !r.Private ||
		r.CloneURL != ado.URL+"/firm/Quant%20Research/_git/risk%20models" ||
		r.WebURL != "https://dev.azure.com/firm/Quant%20Research/_git/risk%20models" {
		t.Errorf("repo = %+v", r)
	}
	if repos[1].DefaultBranch != "" {
		t.Errorf("an empty repository has default branch %q", repos[1].DefaultBranch)
	}

	branches, err := p.Branches(context.Background(), "ado-alice", r)
	if err != nil || !slices.Equal(branches, []string{"main", "feature/x"}) || !slices.Equal(refsPages, []string{"", "next"}) {
		t.Fatalf("Branches = %v, %v (pages %q); want both pages", branches, err, refsPages)
	}

	// Refused by every org means the token itself is no good.
	if _, err := p.Repos(context.Background(), "stale"); !errors.Is(err, ErrSignIn) {
		t.Errorf("Repos with a stale token = %v, want ErrSignIn", err)
	}
}

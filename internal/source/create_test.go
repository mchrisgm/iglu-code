package source

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGitHubCreatesChecksAndAddsTeams(t *testing.T) {
	var bodies []map[string]any
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-alice" || r.Header.Get("X-GitHub-Api-Version") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/firm-ds/taken":
			_, _ = w.Write([]byte(`{"name":"taken"}`))
		case "GET /repos/firm-ds/free":
			w.WriteHeader(http.StatusNotFound)
		case "POST /orgs/firm-ds/repos":
			if body["name"] == "clash" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			if body["name"] == "denied" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"free","full_name":"firm-ds/free","private":true,"default_branch":"main",
				"clone_url":"https://github.com/firm-ds/free.git","html_url":"https://github.com/firm-ds/free","owner":{"login":"firm-ds"}}`))
		case "POST /repos/firm/starter/generate":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"gen","full_name":"firm-ds/gen","private":true,"owner":{"login":"firm-ds"}}`))
		case "PUT /orgs/firm-ds/teams/data-science/repos/firm-ds/free":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()
	p := NewGitHub(GitHubConfig{APIURL: gh.URL})
	ctx := context.Background()

	if got, err := p.Exists(ctx, "gh-alice", "firm-ds", "", "taken"); err != nil || !got {
		t.Fatalf("taken: %v %v", got, err)
	}
	if got, err := p.Exists(ctx, "gh-alice", "firm-ds", "", "free"); err != nil || got {
		t.Fatalf("free: %v %v", got, err)
	}
	if _, err := p.Exists(ctx, "nope", "firm-ds", "", "free"); !errors.Is(err, ErrSignIn) {
		t.Fatalf("bad token: %v", err)
	}
	repo, err := p.Create(ctx, "gh-alice", NewRepo{Org: "firm-ds", Name: "free", Visibility: "internal"})
	if err != nil || repo.FullName != "firm-ds/free" || repo.CloneURL == "" || !repo.CanPush {
		t.Fatalf("create: %+v %v", repo, err)
	}
	if last := bodies[len(bodies)-1]; last["visibility"] != "internal" || last["name"] != "free" {
		t.Errorf("create body %v", last)
	}
	if _, err := p.Create(ctx, "gh-alice", NewRepo{Org: "firm-ds", Name: "clash"}); !errors.Is(err, ErrRepoTaken) {
		t.Errorf("clash: %v", err)
	}
	if _, err := p.Create(ctx, "gh-alice", NewRepo{Org: "firm-ds", Name: "denied"}); !errors.Is(err, ErrCannotCreate) {
		t.Errorf("denied: %v", err)
	}
	gen, err := p.Create(ctx, "gh-alice", NewRepo{Org: "firm-ds", Name: "gen", Template: "firm/starter"})
	if err != nil || gen.FullName != "firm-ds/gen" {
		t.Fatalf("generate: %+v %v", gen, err)
	}
	if last := bodies[len(bodies)-1]; last["owner"] != "firm-ds" || last["name"] != "gen" || last["private"] != true {
		t.Errorf("generate body %v", last)
	}
	if err := p.AddTeam(ctx, "gh-alice", "firm-ds", "data-science", "free"); err != nil {
		t.Fatal(err)
	}
	if last := bodies[len(bodies)-1]; last["permission"] != "push" {
		t.Errorf("team body %v", last)
	}
}

func TestAzureDevOpsCreatesAndChecks(t *testing.T) {
	ado := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ado-alice" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("api-version") != "7.1" {
			t.Errorf("%s without api-version 7.1", r.URL)
		}
		switch r.Method + " " + r.URL.EscapedPath() {
		case "GET /firm/Quant%20Research/_apis/git/repositories/risk-models":
			_, _ = w.Write([]byte(`{"name":"risk-models"}`))
		case "GET /firm/Quant%20Research/_apis/git/repositories/new-one":
			w.WriteHeader(http.StatusNotFound)
		case "POST /firm/Quant%20Research/_apis/git/repositories":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] == "nope" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"new-one","webUrl":"https://dev.azure.com/firm/Quant%20Research/_git/new-one"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer ado.Close()
	p := NewAzureDevOps(AzureDevOpsConfig{APIURL: ado.URL, Orgs: []string{"firm"}})
	ctx := context.Background()
	if got, err := p.Exists(ctx, "ado-alice", "firm", "Quant Research", "risk-models"); err != nil || !got {
		t.Fatalf("taken: %v %v", got, err)
	}
	if got, err := p.Exists(ctx, "ado-alice", "firm", "Quant Research", "new-one"); err != nil || got {
		t.Fatalf("free: %v %v", got, err)
	}
	repo, err := p.Create(ctx, "ado-alice", NewRepo{Org: "firm", Project: "Quant Research", Name: "new-one"})
	if err != nil || repo.FullName != "firm/Quant Research/new-one" || repo.CloneURL != ado.URL+"/firm/Quant%20Research/_git/new-one" {
		t.Fatalf("create: %+v %v", repo, err)
	}
	if _, err := p.Create(ctx, "ado-alice", NewRepo{Org: "firm", Project: "Quant Research", Name: "nope"}); !errors.Is(err, ErrCannotCreate) {
		t.Errorf("refused: %v", err)
	}
	if _, err := p.Create(ctx, "bad", NewRepo{Org: "firm", Project: "Quant Research", Name: "x"}); !errors.Is(err, ErrSignIn) {
		t.Errorf("signed out: %v", err)
	}
}

func TestMockRemembersWhatItMade(t *testing.T) {
	ctx := context.Background()
	m := MockProvider{Name: GitHub, Prefix: "tok", Made: &MockMade{}}
	if _, err := m.Create(ctx, "tok", NewRepo{Org: "firm", Name: "iglu-demo"}); !errors.Is(err, ErrRepoTaken) {
		t.Fatalf("existing name: %v", err)
	}
	if _, err := m.Create(ctx, "tok", NewRepo{Org: "firm", Name: "new"}); err != nil {
		t.Fatal(err)
	}
	if taken, _ := m.Exists(ctx, "tok", "firm", "", "new"); !taken {
		t.Error("made repository is not taken")
	}
	repos, _ := m.Repos(ctx, "tok")
	if repos[len(repos)-1].FullName != "firm/new" {
		t.Errorf("repos %v", repos)
	}
	if taken, _ := m.Exists(ctx, "tok", "firm", "", "taken-x"); !taken {
		t.Error("taken- names should be taken")
	}
	if err := m.AddTeam(ctx, "tok", "firm", "missing", "new"); err == nil {
		t.Error("missing team should fail")
	}
}

func TestGitHubCreatesInThePersonsOwnAccountAtHome(t *testing.T) {
	var asked []string
	var body map[string]any
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"login":"Robin"}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"name":"garden","full_name":"Robin/garden","private":true,"owner":{"login":"Robin"}}`))
	}))
	defer gh.Close()
	p := NewGitHub(GitHubConfig{APIURL: gh.URL, Personal: true})

	repo, err := p.Create(context.Background(), "tok", NewRepo{Org: "robin", Name: "garden", Visibility: "private"})
	if err != nil || repo.FullName != "Robin/garden" || body["name"] != "garden" || body["private"] != true {
		t.Errorf("create: %+v %v, sent %v", repo, err, body)
	}
	if _, err := p.Create(context.Background(), "tok", NewRepo{Org: "robins-club", Name: "garden", Visibility: "private"}); err != nil {
		t.Error(err)
	}
	if got := strings.Join(asked, ", "); got != "GET /user, POST /user/repos, GET /user, POST /orgs/robins-club/repos" {
		t.Errorf("asked %s", got)
	}
}

package source

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

type ents map[string]string

func (e ents) For(context.Context, string) (map[string]entitlements.Field, error) {
	out := map[string]entitlements.Field{}
	for k, v := range e {
		out[k] = entitlements.Field{Value: json.RawMessage(v)}
	}
	return out, nil
}

// counting counts how often a provider is asked.
type counting struct {
	Provider
	asked int
}

func (c *counting) Repos(ctx context.Context, token string) ([]Repo, error) {
	c.asked++
	return c.Provider.Repos(ctx, token)
}

func tokens(_ context.Context, userID, provider string) (string, error) {
	if userID == "nobody" {
		return "", ErrSignIn
	}
	return "mock-" + provider, nil
}

func names(repos []Repo) string {
	var out []string
	for _, r := range repos {
		out = append(out, r.Provider+":"+r.FullName)
	}
	return strings.Join(out, " ")
}

func TestReposFollowTheEntitledProvidersAndPatterns(t *testing.T) {
	ctx := context.Background()
	gh := &counting{Provider: MockProvider{Name: GitHub, Prefix: "mock-github"}}
	ado := &counting{Provider: MockProvider{Name: AzureDevOps, Prefix: "mock-azure_devops"}}
	s := New(map[string]Provider{GitHub: gh, AzureDevOps: ado}, tokens, ents{
		"source.providers":           `["github"]`,
		"source.repo_allow_patterns": `["firm/*"]`,
	})

	repos, problems, err := s.Repos(ctx, "alice", false)
	if err != nil || len(problems) != 0 {
		t.Fatal(err, problems)
	}
	if got := names(repos); got != "github:firm/iglu-demo github:firm/risk-dashboard" {
		t.Errorf("repos %s", got)
	}
	if ado.asked != 0 {
		t.Error("a provider the person is not entitled to was asked")
	}
	if _, _, err := s.Repos(ctx, "alice", false); err != nil || gh.asked != 1 {
		t.Errorf("the list was not cached: asked %d, %v", gh.asked, err)
	}
	s.Now = func() time.Time { return time.Now().Add(CacheFor + time.Second) }
	if _, _, _ = s.Repos(ctx, "alice", false); gh.asked != 2 {
		t.Errorf("an old list was used: asked %d", gh.asked)
	}
	if _, _, _ = s.Repos(ctx, "alice", true); gh.asked != 3 {
		t.Errorf("a fresh list was not asked for: asked %d", gh.asked)
	}

	if _, err := s.Branches(ctx, "alice", GitHub, "firm-ds/notebooks"); !errors.Is(err, ErrNoRepo) {
		t.Errorf("branches of a repository outside the patterns: %v", err)
	}
	if b, err := s.Branches(ctx, "alice", GitHub, "FIRM/iglu-demo"); err != nil || strings.Join(b, ",") != "develop,main" {
		t.Errorf("branches %v, %v", b, err)
	}
	paths := []string{".iglu.yml", ".devcontainer/devcontainer.json"}
	if repo, path, data, err := s.FirstFile(ctx, "alice", GitHub, "firm/iglu-demo", "", paths); err != nil || repo.Name != "iglu-demo" || path != paths[1] || !strings.Contains(string(data), "forwardPorts") {
		t.Errorf("the second file: %q %v", path, err)
	}
	if _, _, _, err := s.FirstFile(ctx, "alice", GitHub, "firm/iglu-demo", "", paths[:1]); !errors.Is(err, ErrNoFile) {
		t.Errorf("neither file: %v", err)
	}
	if _, _, _, err := s.FirstFile(ctx, "alice", GitHub, "firm-ds/notebooks", "", paths); !errors.Is(err, ErrNoRepo) {
		t.Errorf("a file of a repository outside the patterns: %v", err)
	}
	repos, problems, err = s.Repos(ctx, "nobody", false)
	if err != nil || len(repos) != 0 || len(problems) != 1 || !strings.Contains(problems[0].Message, "Sign in") {
		t.Errorf("without a token: %v %v %v", repos, problems, err)
	}
}

func TestGitHubListsTheAppsInstallationsOnTheFirmsOrgs(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ghu-alice" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user/installations":
			_, _ = w.Write([]byte(`{"installations":[{"id":1,"account":{"login":"Firm"}},{"id":2,"account":{"login":"elsewhere"}}]}`))
		case "/user/installations/1/repositories":
			_, _ = w.Write([]byte(`{"total_count":1,"repositories":[{"name":"app","full_name":"Firm/app","private":true,"default_branch":"main",
				"clone_url":"https://github.com/Firm/app.git","html_url":"https://github.com/Firm/app","owner":{"login":"Firm"},"permissions":{"push":true}}]}`))
		case "/repos/Firm/app/branches":
			_, _ = w.Write([]byte(`[{"name":"main"},{"name":"feature/x"}]`))
		default:
			t.Errorf("unexpected %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer gh.Close()
	p := NewGitHub(GitHubConfig{APIURL: gh.URL, Orgs: []string{"firm"}})

	repos, err := p.Repos(context.Background(), "ghu-alice")
	if err != nil || len(repos) != 1 {
		t.Fatalf("repos %v, %v", repos, err)
	}
	want := Repo{Provider: GitHub, Org: "Firm", Name: "app", FullName: "Firm/app", CloneURL: "https://github.com/Firm/app.git",
		WebURL: "https://github.com/Firm/app", DefaultBranch: "main", Private: true, CanPush: true}
	if repos[0] != want {
		t.Errorf("repo %+v", repos[0])
	}
	if b, err := p.Branches(context.Background(), "ghu-alice", repos[0]); err != nil || strings.Join(b, ",") != "main,feature/x" {
		t.Errorf("branches %v, %v", b, err)
	}
	if _, err := p.Repos(context.Background(), "expired"); !errors.Is(err, ErrSignIn) {
		t.Errorf("an expired token: %v", err)
	}
}

func TestAuthorizationClonesAsThePerson(t *testing.T) {
	s := New(nil, func(_ context.Context, _, provider string) (string, error) {
		if provider == "none" {
			return "", ErrSignIn
		}
		return "tok", nil
	}, nil)
	for provider, want := range map[string]string{GitHub: "Basic eC1hY2Nlc3MtdG9rZW46dG9r", AzureDevOps: "bearer tok"} {
		if got, err := s.Authorization(context.Background(), "u", provider); err != nil || got != want {
			t.Errorf("Authorization(%s) = %q, %v; want %q", provider, got, err, want)
		}
	}
	if _, err := s.Authorization(context.Background(), "u", "none"); !errors.Is(err, ErrSignIn) {
		t.Errorf("Authorization signed out = %v", err)
	}
}

func TestGitTokensActAsThePerson(t *testing.T) {
	s := New(nil, func(_ context.Context, _, provider string) (string, error) {
		if provider == "none" {
			return "", ErrSignIn
		}
		return "tok", nil
	}, nil)
	ctx := context.Background()
	ado := Repo{Provider: AzureDevOps, FullName: "firm/proj/models"}
	gh := Repo{Provider: GitHub, FullName: "firm/app"}
	if got, err := s.GitToken(ctx, "u", ado, false); err != nil || got != (GitToken{Username: "iglu", Password: "tok"}) {
		t.Errorf("Azure DevOps = %+v, %v", got, err)
	}
	if got, err := s.GitToken(ctx, "u", gh, true); err != nil || got != (GitToken{Username: "x-access-token", Password: "tok"}) {
		t.Errorf("GitHub write = %+v, %v", got, err)
	}
	// A GitHub user token cannot be limited to reading (D-169, 5b).
	if got, err := s.GitToken(ctx, "u", gh, false); err != nil || got != (GitToken{Username: "x-access-token", Password: "tok"}) {
		t.Errorf("GitHub read = %+v, %v", got, err)
	}
	// Azure DevOps pushes use the push app's token once it is linked; until
	// then, the read token.
	if got, _ := s.GitToken(ctx, "u", ado, true); got.Password != "tok" {
		t.Errorf("Azure DevOps write with no push app = %+v", got)
	}
	linked := true
	s.PushTokens = func(_ context.Context, _, _ string) (string, error) {
		if !linked {
			return "", ErrSignIn
		}
		return "push-tok", nil
	}
	if got, err := s.GitToken(ctx, "u", ado, true); err != nil || got.Password != "push-tok" {
		t.Errorf("Azure DevOps write, push app linked = %+v, %v", got, err)
	}
	if got, _ := s.GitToken(ctx, "u", ado, false); got.Password != "tok" {
		t.Errorf("Azure DevOps read, push app linked = %+v; want the read token", got)
	}
	linked = false
	if got, err := s.GitToken(ctx, "u", ado, true); err != nil || got.Password != "tok" {
		t.Errorf("Azure DevOps write, push app not linked = %+v, %v; want the read token", got, err)
	}
	if _, err := s.GitToken(ctx, "u", Repo{Provider: "none"}, true); !errors.Is(err, ErrSignIn) {
		t.Errorf("signed out = %v", err)
	}
}

// failing is a provider whose lists cannot be read just now.
type failing struct{ Provider }

func (failing) Repos(context.Context, string) ([]Repo, error) { return nil, errors.New("502") }

func TestARepositoryIsNotMissingBecauseItsProviderDoesNotAnswer(t *testing.T) {
	ctx := context.Background()
	s := New(map[string]Provider{GitHub: failing{}, AzureDevOps: MockProvider{Name: AzureDevOps, Prefix: "mock-azure_devops"}}, tokens,
		ents{"source.providers": `["github"]`, "source.repo_allow_patterns": `["*"]`})
	if _, err := s.Repo(ctx, "alice", GitHub, "firm/risk-dashboard"); err == nil || errors.Is(err, ErrNoRepo) {
		t.Errorf("while GitHub does not answer: %v", err)
	}
	if _, _, err := s.Pull(ctx, "nobody", GitHub, "firm/risk-dashboard", 12); !errors.Is(err, ErrSignIn) {
		t.Errorf("for someone who is not signed in there: %v", err)
	}
	if _, err := s.Repo(ctx, "alice", AzureDevOps, "firm/platform/api"); !errors.Is(err, ErrNoRepo) {
		t.Errorf("at a provider that is not theirs: %v", err)
	}
}

func TestGitHubListsThePersonsOwnRepositoriesAtHome(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer github_pat_robin" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/user/repos" {
			t.Errorf("unexpected %s", r.URL)
		}
		_, _ = w.Write([]byte(`[{"name":"garden","full_name":"robin/garden","private":true,"default_branch":"main",
			"clone_url":"https://github.com/robin/garden.git","html_url":"https://github.com/robin/garden","owner":{"login":"robin"},"permissions":{"push":true}}]`))
	}))
	defer gh.Close()
	p := NewGitHub(GitHubConfig{APIURL: gh.URL, Personal: true})

	want := Repo{Provider: GitHub, Org: "robin", Name: "garden", FullName: "robin/garden", CloneURL: "https://github.com/robin/garden.git",
		WebURL: "https://github.com/robin/garden", DefaultBranch: "main", Private: true, CanPush: true}
	if repos, err := p.Repos(context.Background(), "github_pat_robin"); err != nil || len(repos) != 1 || repos[0] != want {
		t.Errorf("repos %+v, %v", repos, err)
	}
	if _, err := p.Repos(context.Background(), "expired"); !errors.Is(err, ErrSignIn) {
		t.Errorf("an expired token: %v", err)
	}
}

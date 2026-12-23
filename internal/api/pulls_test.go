package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/source"
)

// letPRs lets everyone open n pull requests in igloos on top of repoServer's
// policy, and gives the providers pull requests that the test can change.
func letPRs(t *testing.T, s *Server, pool *pgxpool.Pool, n string) *source.MockPulls {
	t.Helper()
	exec(t, pool, `UPDATE policies SET fields = fields || '{"source.pr_environments": true, "igloos.max_pr_igloos": `+n+`}' WHERE name = 'Developers'`)
	pulls := &source.MockPulls{}
	s.source = source.New(map[string]source.Provider{
		source.GitHub:      source.MockProvider{Name: source.GitHub, Prefix: "tok", Pulls: pulls},
		source.AzureDevOps: source.MockProvider{Name: source.AzureDevOps, Prefix: "tok", Pulls: pulls},
	}, func(context.Context, string, string) (string, error) { return "tok", nil }, s.entitlements)
	s.igloos.Repos, s.mockPulls = s.source, pulls
	return pulls
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql); err != nil {
		t.Fatal(err)
	}
}

const dashboardPR = `"template_id":"base","pr":{"provider":"github","repo":"firm/risk-dashboard","number":12}`

func TestAPersonSeesARepositorysOpenPullRequests(t *testing.T) {
	s, pool := repoServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	path := "/api/repos/pulls?provider=github&repo="
	if rec := call(s, http.MethodGet, path+"firm/risk-dashboard"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path+"firm/secret", dave); rec.Code != http.StatusNotFound {
		t.Errorf("a repository Dave may not clone = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, path+"firm-ds/notebooks", dave); !strings.Contains(rec.Body.String(), `"pulls":[]`) {
		t.Errorf("none = %s", rec.Body)
	}
	pulls := decode[struct{ Pulls []PullRequest }](t, call(s, http.MethodGet, path+"firm/risk-dashboard", dave)).Pulls
	if len(pulls) != 3 || !pulls[0].Draft || pulls[1].Number != 12 || pulls[1].Author == "" || pulls[1].SourceBranch != "previous-close" || pulls[1].TargetBranch != "main" ||
		deref(pulls[1].Checks) != PullChecksPassed || pulls[1].Fork != nil || deref(pulls[2].Fork) != "contractor/risk-dashboard" {
		t.Errorf("pull requests = %+v", pulls)
	}

	// Seeing them does not mean they may be opened, and the Dashboard offers that only to who may.
	may := func() (out struct {
		MayOpen, Forks, Offered bool
	}) {
		t.Helper()
		got := decode[ListRepoPulls200JSONResponse](t, call(s, http.MethodGet, path+"firm/risk-dashboard", dave))
		out.MayOpen, out.Forks = got.MayOpen, got.Forks
		out.Offered = decode[Onboarding](t, call(s, http.MethodGet, "/api/me/onboarding", dave)).PullRequests
		return out
	}
	if got := may(); got.MayOpen || got.Forks || got.Offered {
		t.Errorf("without the entitlement = %+v", got)
	}
	letPRs(t, s, pool, "0")
	if got := may(); got.MayOpen || got.Offered {
		t.Errorf("with none allowed = %+v", got)
	}
	letPRs(t, s, pool, "1")
	if got := may(); !got.MayOpen || got.Forks || !got.Offered {
		t.Errorf("with one allowed = %+v", got)
	}
}

func TestAPullRequestOpensInASmallerIglooOfItsOwn(t *testing.T) {
	s, pool := repoServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	create := func(body string) *httptest.ResponseRecorder {
		return sendJSONKeyed(s, "/api/igloos", "", body, dave)
	}
	refused := func(what, body string, status int, code string) {
		t.Helper()
		if rec := create(body); rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s = %d %s", what, rec.Code, rec.Body)
		}
	}
	refused("without source.pr_environments", `{"name":"pr-12",`+dashboardPR+`,"settings":{}}`, http.StatusForbidden, "pr_not_allowed")
	if got := decode[IglooChoices](t, call(s, http.MethodGet, "/api/igloos/choices", dave)); got.Pr != nil {
		t.Errorf("the choices offer pull requests: %+v", got.Pr)
	}

	pulls := letPRs(t, s, pool, "1")
	choices := decode[IglooChoices](t, call(s, http.MethodGet, "/api/igloos/choices", dave)).Pr
	if choices == nil || choices.Igloos != 0 || choices.MaxIgloos != 1 || choices.Forks || choices.Size["igloos.cores"] != 2 || choices.Size["igloos.memory_mb"] != 2048 {
		t.Fatalf("choices = %+v", choices)
	}
	refused("with a repository too", `{"name":"pr-12",`+dashboardPR+`,"settings":{},"repos":[{"provider":"github","repo":"firm/iglu-demo"}]}`, http.StatusBadRequest, "bad_request")
	refused("an unknown one", `{"name":"pr-12","template_id":"base","pr":{"provider":"github","repo":"firm/risk-dashboard","number":99},"settings":{}}`, http.StatusNotFound, "not_found")
	refused("one from a fork", `{"name":"pr-9","template_id":"base","pr":{"provider":"github","repo":"firm/risk-dashboard","number":9},"settings":{}}`, http.StatusConflict, "pr_fork")
	pulls.Set("firm/risk-dashboard", 12, source.Merged)
	refused("a merged one", `{"name":"pr-12",`+dashboardPR+`,"settings":{}}`, http.StatusConflict, "pr_closed")
	pulls.Set("firm/risk-dashboard", 12, source.Open)

	// A fork's settings file never counts, even where forks may be opened.
	exec(t, pool, `INSERT INTO settings (key, value_json) VALUES ('source.allow_fork_prs', 'true')`)
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	refused("a fork's settings file", `{"name":"pr-9","template_id":"base","pr":{"provider":"github","repo":"firm/risk-dashboard","number":9},"settings":{},"repo_config":{"sha256":"`+strings.Repeat("a", 64)+`"}}`,
		http.StatusConflict, "repo_config_untrusted")

	rec := create(`{"name":"pr-12",` + dashboardPR + `,"settings":{"igloos.memory_mb":1024}}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	ig := decode[Igloo](t, rec)
	if ig.Pr == nil || ig.Pr.Number != 12 || ig.Pr.State != "open" || ig.Pr.LatestSha == "" || ig.Pr.HeadSha != "" || ig.Pr.Unpushed != UnpushedNone || ig.Pr.Url == "" {
		t.Errorf("its pull request = %+v", ig.Pr)
	}
	if ig.Settings["igloos.cores"] != 2.0 || ig.Settings["igloos.memory_mb"] != 1024.0 || len(ig.Repos) != 1 || deref(ig.Repos[0].Branch) != "previous-close" {
		t.Errorf("settings %v, repositories %+v", ig.Settings, ig.Repos)
	}
	refused("a second one", `{"name":"pr-14","template_id":"base","pr":{"provider":"github","repo":"firm/risk-dashboard","number":14},"settings":{}}`, http.StatusConflict, "pr_igloo_limit")
	// It takes nothing from the normal igloos.
	if got := decode[IglooChoices](t, call(s, http.MethodGet, "/api/igloos/choices", dave)); got.Pr.Igloos != 1 || got.Counts.Igloos != 0 {
		t.Errorf("counts = %+v and %+v", got.Pr, got.Counts)
	}
}

func TestAPullRequestIglooIsUpdatedByItsOwnerAndKept(t *testing.T) {
	s, pool := repoServer(t)
	letPRs(t, s, pool, "2")
	dave, jane := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control
	id := decode[Igloo](t, sendJSONKeyed(s, "/api/igloos", "", `{"name":"pr-12",`+dashboardPR+`,"settings":{}}`, dave)).Id.String()
	exec(t, pool, `UPDATE igloos SET status = 'running'`)
	update, keep := "/api/igloos/"+id+"/pr/update", "/api/igloos/"+id+"/pr/keep"
	if rec := sendJSONKeyed(s, update, "", `{}`, jane); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "owner_only") {
		t.Errorf("Jane updating = %d %s", rec.Code, rec.Body)
	}
	rec := sendJSONKeyed(s, update, "", `{"anyway":true}`, dave)
	if rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != "cloning" {
		t.Errorf("Dave updating = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, keep, "", "", dave); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Pr != nil {
		t.Errorf("Dave keeping it = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, keep, "", "", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_pr" {
		t.Errorf("keeping a normal igloo = %d %s", rec.Code, rec.Body)
	}
}

// post sends a webhook, with no Origin and no session.
func post(s *Server, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for pair := range slices.Chunk(header, 2) {
		req.Header.Set(pair[0], pair[1])
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAWebhookProvesItselfAndOnlyNamesThePullRequest(t *testing.T) {
	s, pool := repoServer(t)
	pulls := letPRs(t, s, pool, "5")
	dave := signIn(t, s, "microsoft", "dave")
	for _, body := range []string{
		`{"name":"pr-12",` + dashboardPR + `,"settings":{}}`,
		`{"name":"pr-31","template_id":"base","pr":{"provider":"azure_devops","repo":"firm/QuantResearch/risk-models","number":31},"settings":{}}`,
	} {
		if rec := sendJSONKeyed(s, "/api/igloos", "", body, dave); rec.Code != http.StatusAccepted {
			t.Fatalf("create = %d %s", rec.Code, rec.Body)
		}
	}
	// state waits for what a webhook sets off in the background.
	state := func(name, want string) {
		t.Helper()
		var got string
		for range 100 {
			if err := pool.QueryRow(t.Context(), `SELECT pr_ref_json->>'state' FROM igloos WHERE name = $1`, name).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got == want {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("%s's pull request is %s, want %s", name, got, want)
	}

	if rec := post(s, "/webhooks/github", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("webhooks off = %d", rec.Code)
	}
	secret := ""
	s.webhookSecret = func(context.Context, string) (string, error) {
		if secret == "broken" {
			return "", errors.New("the vault is away")
		}
		return secret, nil
	}
	if rec := post(s, "/webhooks/ado", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("no secret set = %d", rec.Code)
	}
	secret = "broken"
	if rec := post(s, "/webhooks/github", `{}`); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "vault") {
		t.Errorf("a secret that cannot be read = %d %s", rec.Code, rec.Body)
	}

	// GitHub's own example of a signature.
	secret = "It's a Secret to Everybody"
	const example = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	if rec := post(s, "/webhooks/github", "Hello, World!", "X-Hub-Signature-256", example, "X-GitHub-Event", "ping"); rec.Code != http.StatusAccepted {
		t.Errorf("GitHub's example = %d %s", rec.Code, rec.Body)
	}
	for _, sig := range []string{"", "sha256=", example[7:], strings.Replace(example, "7", "8", 1), "sha1=" + example[7:]} {
		if rec := post(s, "/webhooks/github", "Hello, World!", "X-Hub-Signature-256", sig, "X-GitHub-Event", "ping"); rec.Code != http.StatusUnauthorized {
			t.Errorf("signature %q = %d", sig, rec.Code)
		}
	}
	signed := func(body string) *httptest.ResponseRecorder {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write([]byte(body))
		return post(s, "/webhooks/github", body, "X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)), "X-GitHub-Event", "pull_request")
	}
	if rec := signed(`{"number":12}`); rec.Code != http.StatusBadRequest {
		t.Errorf("no repository = %d", rec.Code)
	}
	if rec := signed(`{"pad":"` + strings.Repeat("x", maxBodyBytes) + `"}`); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a large event = %d", rec.Code)
	}
	event := `{"action":"closed","number":12,"pull_request":{"merged":true},"repository":{"full_name":"Firm/Risk-Dashboard"}}`
	// It says merged, but the provider does not: nothing happens.
	if rec := signed(event); rec.Code != http.StatusAccepted {
		t.Fatalf("an event = %d %s", rec.Code, rec.Body)
	}
	pulls.Push("firm/risk-dashboard", 12)
	signed(event)
	state("pr-12", "open")
	pulls.Set("firm/risk-dashboard", 12, source.Merged)
	signed(event)
	state("pr-12", "merged")
	// Its owner reads when it goes, unless it stays because of a legal hold.
	ends := func() *time.Time {
		t.Helper()
		for _, ig := range decode[struct{ Igloos []Igloo }](t, call(s, http.MethodGet, "/api/igloos", dave)).Igloos {
			if ig.Name == "pr-12" && ig.Pr != nil {
				return ig.Pr.DeletesAt
			}
		}
		t.Fatal("pr-12 is not in the list")
		return nil
	}
	if at := ends(); at == nil || time.Until(*at) > 24*time.Hour || time.Until(*at) < 23*time.Hour {
		t.Errorf("the igloo goes at %v", at)
	}
	exec(t, pool, `UPDATE igloos SET legal_hold = true WHERE name = 'pr-12'`)
	if at := ends(); at != nil {
		t.Errorf("on legal hold, and the igloo goes at %v", at)
	}

	ado := `{"eventType":"git.pullrequest.updated","resource":{"pullRequestId":31,"repository":{"name":"risk-models","project":{"name":"quantresearch"}}}}`
	pulls.Set("firm/QuantResearch/risk-models", 31, source.Closed)
	basic := func(user, password string) string {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.SetBasicAuth(user, password)
		return req.Header.Get("Authorization")
	}
	for _, auth := range []string{"", basic("iglu", ""), basic("iglu", "guess"), basic("someone", secret), "Bearer " + secret} {
		if rec := post(s, "/webhooks/ado", ado, "Authorization", auth); rec.Code != http.StatusUnauthorized {
			t.Errorf("signed in with %q = %d", auth, rec.Code)
		}
	}
	if rec := post(s, "/webhooks/ado", ado, "Authorization", basic("iglu", secret)); rec.Code != http.StatusAccepted {
		t.Errorf("an event = %d %s", rec.Code, rec.Body)
	}
	state("pr-31", "closed")
}

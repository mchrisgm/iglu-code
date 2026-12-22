package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// repoServer has the mock repositories, of which those under firm/ are
// trusted, and a policy that lets everyone use part of what they ask for.
func repoServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	s, pool := authServer(t)
	s.source = source.New(map[string]source.Provider{
		source.GitHub:      source.MockProvider{Name: source.GitHub, Prefix: "tok"},
		source.AzureDevOps: source.MockProvider{Name: source.AzureDevOps, Prefix: "tok"},
	}, func(context.Context, string, string) (string, error) { return "tok", nil }, s.entitlements)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Repos, s.igloos.Settings = s.source, s.settings
	s.egressSets, s.runtimes = egress.NewSets(pool), runtimes.New(pool)
	if _, err := pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO settings (key, value_json) VALUES ('source.trusted_repo_patterns', '["firm/*","firm/QuantResearch/*"]');
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
			('python', '3.12.8', 'current', $1, $1, false, now()), ('python', '3.12.7', 'supported', $1, $1, false, now());
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 4, "igloos.max_running_igloos": 2, "igloos.cores": 4, "igloos.memory_mb": 2048, "igloos.allowed_templates": ["base"],
			  "source.providers": ["github", "azure_devops"], "source.repo_config": "trusted_only", "runtimes.allowed": {"python": ["3.12.*"]},
			  "features.extensions": "allowlist", "features.extension_allowlist": ["ms-python.python"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, "$1", "'"+strings.Repeat("b", 64)+"'")); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, pool
}

func TestARepositorysFileIsCheckedAgainstWhatThePersonMayHave(t *testing.T) {
	s, pool := repoServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	look := func(provider, repo string) RepoConfig {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/source/"+provider+"/repo-config?repo="+repo, dave)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", repo, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "null") {
			t.Errorf("%s has a list that is null: %s", repo, rec.Body)
		}
		return decode[RepoConfig](t, rec)
	}

	got := look("github", "firm/risk-dashboard")
	if !got.Found || !got.Trusted || deref(got.File) != ".iglu.yml" || deref(got.Sha256) != repoconfig.Digest([]byte(source.MockFiles["risk-dashboard/.iglu.yml"])) || deref(got.TemplateId) != "base" {
		t.Fatalf("a trusted repository = %+v", got)
	}
	if got.Settings["igloos.cores"] != 2.0 || len(got.Settings) != 1 || got.Runtimes["python"] != "3.12.8" || len(got.Extensions) != 1 || got.Env["DESK"] != "rates" {
		t.Errorf("may have: settings %v, runtimes %v, extensions %v, env %v", got.Settings, got.Runtimes, got.Extensions, got.Env)
	}
	if len(got.Steps) != 2 || got.Steps[0].Name != "Install dependencies" || len(got.Sites) != 1 || len(got.Jobs) != 1 {
		t.Errorf("steps %v, sites %v, jobs %v", got.Steps, got.Sites, got.Jobs)
	}
	var no []string
	for _, r := range got.Refused {
		no = append(no, r.Field+"="+r.Value)
	}
	if want := "features.extension_allowlist=ms-toolsai.jupyter igloos.memory_mb=4096 MB of memory network.egress_sets=python-docs"; strings.Join(no, " ") != want {
		t.Errorf("refused %q, want %q", strings.Join(no, " "), want)
	}

	if got := look("azure_devops", "firm/QuantResearch/pricing"); !got.Trusted || got.Sha256 != nil || len(got.Errors) == 0 || deref(got.Errors[0].Line) == 0 || len(got.Steps) != 0 {
		t.Errorf("a file with mistakes = %+v", got)
	}
	if got := look("github", "firm/iglu-demo"); deref(got.File) != ".devcontainer/devcontainer.json" || len(got.Ignored) != 1 || len(got.Sites) != 1 {
		t.Errorf("a devcontainer = %+v", got)
	}

	if got := look("azure_devops", "firm/QuantResearch/risk-models"); len(got.Steps) != 2 || len(got.Ignored) != 0 {
		t.Errorf("a file with nothing ignored = %+v", got)
	}
	// Found but not trusted: nothing of the file is given.
	rec := call(s, http.MethodGet, "/api/source/github/repo-config?repo=firm-ds/notebooks", dave)
	if got := decode[RepoConfig](t, rec); !got.Found || got.Trusted || got.Sha256 != nil || strings.Contains(rec.Body.String(), "uv") {
		t.Errorf("an untrusted repository = %s", rec.Body)
	}
	badges := func() (out string) {
		for _, r := range decode[struct{ Repos []Repo }](t, call(s, http.MethodGet, "/api/repos", dave)).Repos {
			if deref(r.TrustedConfig) {
				out += r.Name + " "
			}
		}
		return out
	}
	if got := badges(); got != "iglu-demo risk-dashboard pricing risk-models " && got != "pricing risk-models iglu-demo risk-dashboard " {
		t.Errorf("trusted repositories = %q", got)
	}
	// A commit or a pull request may be a fork's, whose writers nobody trusted.
	for ref, trusted := range map[string]bool{"develop": true, "refs/heads/develop": true, "refs/tags/v1": true, "release/2026": true,
		"refs/pull/5/head": false, "pull/5/head": false, "a1b2c3d": false, strings.Repeat("a", 40): false, "develop~1": false, "develop@{1}": false} {
		if got := look("github", "firm/risk-dashboard&ref="+url.QueryEscape(ref)); got.Trusted != trusted || (got.Sha256 != nil) != trusted {
			t.Errorf("at %s trusted = %v", ref, got.Trusted)
		}
	}
	if rec := call(s, http.MethodGet, "/api/source/github/repo-config?repo=firm/nothing", dave); rec.Code != http.StatusNotFound {
		t.Errorf("no such repository = %d", rec.Code)
	}

	// The list alone is not enough: the person's policy must allow it too.
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields - 'source.repo_config' WHERE name = 'Developers'`); err != nil {
		t.Fatal(err)
	}
	if got := look("github", "firm/risk-dashboard"); !got.Found || got.Trusted || badges() != "" {
		t.Errorf("without the policy = %+v", got)
	}
}

func TestAnIglooIsSetUpFromTheFileThePersonAgreedTo(t *testing.T) {
	s, pool := repoServer(t)
	dave, jane := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane")
	create := func(repo, sha string) (int, string, string) {
		rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"dash","template_id":"base","repos":[`+repo+`],"settings":{},"repo_config":{"sha256":"`+sha+`"}}`, dave)
		if rec.Code != http.StatusAccepted {
			return rec.Code, decode[Error](t, rec).Error, ""
		}
		return rec.Code, "", decode[Igloo](t, rec).Id.String()
	}
	sha := repoconfig.Digest([]byte(source.MockFiles["risk-models/.iglu.yml"]))
	for _, c := range []struct{ repo, sha, code string }{
		{``, sha, "bad_request"},
		{`{"provider":"azure_devops","repo":"firm/QuantResearch/risk-models"}`, strings.Repeat("0", 64), "repo_config_changed"},
		{`{"provider":"azure_devops","repo":"firm/QuantResearch/pricing"}`, sha, "repo_config_invalid"},
		{`{"provider":"github","repo":"firm-ds/notebooks"}`, sha, "repo_config_untrusted"},
	} {
		if status, code, _ := create(c.repo, c.sha); code != c.code {
			t.Errorf("%s = %d %s, want %s", c.repo, status, code, c.code)
		}
	}
	status, code, id := create(`{"provider":"azure_devops","repo":"firm/QuantResearch/risk-models","branch":"develop"}`, sha)
	if status != http.StatusAccepted {
		t.Fatalf("create = %d %s", status, code)
	}
	setup := func(who *http.Cookie) IglooSetup {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/igloos/"+id+"/setup", who)
		if rec.Code != http.StatusOK {
			t.Fatalf("setup = %d %s", rec.Code, rec.Body)
		}
		return decode[IglooSetup](t, rec)
	}
	if got := setup(dave); got.State != "pending" || deref(got.Ref) != "develop" || got.Dir != "risk-models" || len(got.Steps) != 2 || got.Steps[1].State != "waiting" {
		t.Errorf("a new igloo's setup = %+v", got)
	}
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/setup/retry", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "setup_running" {
		t.Errorf("retry of a waiting setup = %d %s", rec.Code, rec.Body)
	}

	// The second step failed.
	if _, err := pool.Exec(t.Context(), `UPDATE igloo_setup SET state = 'failed', step = 1, results_json =
		'[{"name":"Install dependencies","result":"succeeded","run":"a","exit_code":0,"started_at":"2026-01-01T10:00:00Z","ended_at":"2026-01-01T10:00:03Z"},
		  {"name":"Build the pricing library","result":"failed","reason":"It ended with exit code 2.","run":"b","exit_code":2,"started_at":"2026-01-01T10:00:03Z","ended_at":"2126-01-01T10:00:09Z"}]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES ($1, 'setup.step_ended', '{"repo":"firm/x","name":"Build the pricing library","result":"failed","run":"b","output":"make: error 2"}')`, id); err != nil {
		t.Fatal(err)
	}
	got := setup(dave)
	if got.State != "failed" || got.Steps[0].State != "succeeded" || deref(got.Steps[0].HasLog) || got.Steps[1].State != "failed" || !deref(got.Steps[1].HasLog) || deref(got.Steps[1].ExitCode) != 2 {
		t.Errorf("a failed setup = %+v", got.Steps)
	}
	if ig := decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, dave)); ig.Setup == nil || ig.Setup.State != "failed" || ig.Setup.Step != 2 || ig.Setup.Steps != 2 || deref(ig.Setup.Name) != "Build the pricing library" {
		t.Errorf("the igloo's setup = %+v", ig.Setup)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+id+"/setup/steps/1/log", dave); rec.Code != http.StatusOK || rec.Body.String() != "make: error 2" {
		t.Errorf("the step's output = %d %q", rec.Code, rec.Body)
	}
	// The timeline names the step and leaves its output to its owner's log.
	if body := call(s, http.MethodGet, "/api/igloos/"+id+"/timeline", dave).Body.String(); !strings.Contains(body, `"step":"Build the pricing library"`) || strings.Contains(body, "make: error") {
		t.Errorf("timeline = %s", body)
	}
	// Support sees how it went, and neither reads the output nor runs it.
	if got := setup(jane); got.Steps[1].HasLog != nil {
		t.Errorf("another person is offered the output: %+v", got.Steps[1])
	}
	for _, path := range []string{"/steps/1/log", "/steps/1/log/stream"} {
		if rec := call(s, http.MethodGet, "/api/igloos/"+id+"/setup"+path, jane); rec.Code != http.StatusNotFound {
			t.Errorf("%s for another person = %d", path, rec.Code)
		}
	}
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/setup/retry", jane); rec.Code != http.StatusNotFound {
		t.Errorf("another person's retry = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+id+"/setup/steps/1/log/stream", dave); rec.Code != http.StatusConflict {
		t.Errorf("following a step that ended = %d", rec.Code)
	}

	rec := call(s, http.MethodPost, "/api/igloos/"+id+"/setup/retry", dave)
	if got := decode[IglooSetup](t, rec); rec.Code != http.StatusAccepted || got.State != "pending" || got.Steps[0].State != "succeeded" || got.Steps[1].State != "waiting" {
		t.Errorf("retry = %d %s", rec.Code, rec.Body)
	}
	var retried int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'igloo.setup_retry' AND outcome = 'success' AND details_json->>'from_step' = '2'`).Scan(&retried); err != nil || retried != 1 {
		t.Errorf("%d retries audited, %v", retried, err)
	}
	// Once the repository is not trusted any more, its steps are not run again.
	if _, err := pool.Exec(t.Context(), `UPDATE igloo_setup SET state = 'failed'; UPDATE settings SET value_json = '[]' WHERE key = 'source.trusted_repo_patterns'`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/setup/retry", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "repo_config_untrusted" {
		t.Errorf("retry of an untrusted repository = %d %s", rec.Code, rec.Body)
	}
}

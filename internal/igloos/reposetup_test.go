package igloos

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/store"
)

var appSetup = RepoSetup{Provider: "github", Repo: "firm/app", Ref: "main", Dir: "app", File: repoconfig.File, SHA256: strings.Repeat("a", 64),
	Config: repoconfig.Config{Env: map[string]string{"APP_ENV": "dev"}, Extensions: []string{"a.repo"},
		Setup: []repoconfig.Step{{Name: "Install", Run: []string{"uv", "sync"}, TimeoutMinutes: 10}, {Name: "Load", Run: []string{"make"}, TimeoutMinutes: 5}}}}

// setUp is a running igloo made with appSetup, whose steps have not begun.
func (f *fixture) setUp(t *testing.T, d *dialled) (pgtype.UUID, string) {
	t.Helper()
	f.Repos = repos{}
	id := f.built(t, d)
	if err := addSetup(t.Context(), store.New(f.pool), id, appSetup, f.stamp()); err != nil {
		t.Fatal(err)
	}
	return id, id.String()
}

// step begins the setup's next step and returns its run.
func (f *fixture) step(t *testing.T, d *dialled) string {
	t.Helper()
	if err := f.TendSetup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(d.setups) == 0 {
		t.Fatal("the agent was asked for no step")
	}
	return d.setups[len(d.setups)-1].ID
}

func (f *fixture) setupOf(t *testing.T, id pgtype.UUID) Setup {
	t.Helper()
	v, err := f.SetupOf(t.Context(), id)
	if err != nil || v == nil {
		t.Fatalf("the setup: %v, %v", v, err)
	}
	return *v
}

func (f *fixture) record(t *testing.T, id string) Igloo {
	t.Helper()
	ig, err := f.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return ig
}

func (f *fixture) ended(t *testing.T, igloo, run, result string, exit int) {
	t.Helper()
	e := agentapi.JobEvent{Run: run, Event: agentapi.JobEnded, Result: result, ExitCode: &exit}
	if mine, err := f.SetupReport(t.Context(), igloo, e); !mine || err != nil {
		t.Fatalf("the report: mine %v, %v", mine, err)
	}
}

func TestSetupStepsRunOneAfterAnotherAndKeepTheirOutput(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	d := &dialled{jobLog: []byte("resolved\x00 12 packages\n")}
	id, igloo := f.setUp(t, d)
	run := f.step(t, d)
	if got := d.setups[0]; got.Dir != "app" || got.File != ".iglu.yml" || got.SHA256 != appSetup.SHA256 || got.Step != 0 || got.MemoryBytes == 0 {
		t.Fatalf("the agent was asked %+v", got)
	}
	f.step(t, d)
	if len(d.setups) != 1 {
		t.Fatalf("the step was asked for %d times", len(d.setups))
	}
	if out, err := f.SetupOutput(t.Context(), f.record(t, igloo), 0); err != nil || out != "resolved 12 packages\n" {
		t.Errorf("the running step printed %q, %v", out, err)
	}
	other := f.igloo(t, "other", "running", 20050, 0)
	if mine, err := f.SetupReport(t.Context(), other.String(), agentapi.JobEvent{Run: run, Event: agentapi.JobEnded, Result: "succeeded"}); mine || err != nil {
		t.Fatalf("another igloo spoke for the step: %v, %v", mine, err)
	}
	f.ended(t, igloo, run, "succeeded", 0)
	second := f.step(t, d)
	if second == run || d.setups[1].Step != 1 {
		t.Fatalf("then it was asked %+v", d.setups)
	}
	f.ended(t, igloo, second, "succeeded", 0)
	v := f.setupOf(t, id)
	if v.State != "done" || len(v.Results) != 2 || v.Results[1].Name != "Load" || v.Results[0].Run != run {
		t.Fatalf("the setup is %+v", v)
	}
	if out, err := f.SetupOutput(t.Context(), f.record(t, igloo), 0); err != nil || out != "resolved 12 packages\n" {
		t.Errorf("the ended step printed %q, %v", out, err)
	}
	if len(f.events(t, id, "setup.step_ended")) != 2 || len(f.events(t, id, "setup.done")) != 1 || f.audits(t, "igloo.setup", "success") != 1 {
		t.Error("the end was not recorded")
	}
	if n := f.told(t, "igloo.setup_failed"); len(n) != 0 {
		t.Errorf("the owner was told %v", n)
	}

	// Output goes after 30 days, except under a legal hold.
	kept := func() (n int) {
		for _, e := range f.events(t, id, "setup.step_ended") {
			if _, ok := e["output"]; ok {
				n++
			}
		}
		return n
	}
	f.exec(t, `UPDATE igloo_events SET ts = ts - interval '31 days'; UPDATE igloos SET legal_hold = true WHERE id = '`+igloo+`'`)
	if err := f.ForgetSetupOutput(t.Context()); err != nil || kept() != 2 {
		t.Fatalf("under a hold %d outputs are left, %v", kept(), err)
	}
	f.exec(t, `UPDATE igloos SET legal_hold = false`)
	if err := f.ForgetSetupOutput(t.Context()); err != nil || kept() != 0 {
		t.Fatalf("%d outputs are left, %v", kept(), err)
	}
}

func TestAFailedStepStopsTheSetupUntilItIsRetried(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Notices = notify.New(f.pool)
	d := &dialled{}
	id, igloo := f.setUp(t, d)
	f.ended(t, igloo, f.step(t, d), "succeeded", 0)
	f.ended(t, igloo, f.step(t, d), "failed", 2)
	if v := f.setupOf(t, id); v.State != "failed" || v.Step != 1 || v.Results[1].Reason != "It ended with exit code 2." {
		t.Fatalf("the setup is %+v", v)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("the igloo is %s", status)
	}
	if n := f.told(t, "igloo.setup_failed"); len(n) != 1 {
		t.Errorf("the owner was told %v", n)
	}
	f.step(t, d)
	if len(d.setups) != 2 {
		t.Fatal("a failed setup went on by itself")
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if err := f.RetrySetup(t.Context(), by, id, appSetup); err != nil {
		t.Fatal(err)
	}
	if err := f.RetrySetup(t.Context(), by, id, appSetup); refusal(err) != "setup_running" {
		t.Fatalf("a second retry: %v", err)
	}
	f.ended(t, igloo, f.step(t, d), "timed_out", 0)
	if d.setups[2].Step != 1 {
		t.Fatalf("the retry began at step %d", d.setups[2].Step)
	}
	// Another file begins at its first step.
	changed := appSetup
	changed.SHA256 = strings.Repeat("b", 64)
	if err := f.RetrySetup(t.Context(), by, id, changed); err != nil {
		t.Fatal(err)
	}
	f.step(t, d)
	if got := d.setups[3]; got.Step != 0 || got.SHA256 != changed.SHA256 {
		t.Fatalf("with a changed file it asked %+v", got)
	}
	if err := f.RetrySetup(t.Context(), by, f.igloo(t, "plain", "running", 20051, 0), appSetup); refusal(err) != "no_setup" {
		t.Fatalf("an igloo without a setup: %v", err)
	}
}

func TestAStepTheAgentRefusesOrLosesFails(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(f *fixture, d *dialled, id pgtype.UUID)
		want string
	}{
		"another file in the clone": {func(_ *fixture, d *dialled, _ pgtype.UUID) {
			d.setupErr = &agentapi.Refused{Status: 409, Message: "the clone has another .iglu.yml"}
		}, "The step did not begin: the clone has another .iglu.yml."},
		"an old agent": {func(_ *fixture, d *dialled, _ pgtype.UUID) {
			d.setupErr = &agentapi.Refused{Status: 404, Message: "not found"}
		}, "The igloo's template is older than repository setup. Move the igloo to the template's newest version."},
		"no answer": {func(f *fixture, d *dialled, _ pgtype.UUID) {
			d.setupErr = errors.New("connection refused")
			f.step(t, d)
			f.later(11 * time.Minute)
		}, "The igloo's agent did not answer for 10 minutes."},
		"no word": {func(f *fixture, d *dialled, _ pgtype.UUID) {
			f.step(t, d)
			f.later(11 * time.Minute)
		}, "The igloo said nothing about this step for 10 minutes."},
		"a stop": {func(f *fixture, d *dialled, id pgtype.UUID) {
			f.step(t, d)
			f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
		}, "The igloo stopped before this step ended."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			d := &dialled{}
			id, _ := f.setUp(t, d)
			c.do(f, d, id)
			if err := f.TendSetup(t.Context()); err != nil {
				t.Fatal(err)
			}
			if v := f.setupOf(t, id); v.State != "failed" || len(v.Results) != 1 || v.Results[0].Reason != c.want {
				t.Errorf("the setup is %+v", v)
			}
		})
	}
}

func TestSetupWaitsForAnIglooThatRunsAndIsNotHeld(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id, _ := f.setUp(t, d)
	for _, held := range []string{`UPDATE igloos SET status = 'stopped'`, `UPDATE igloos SET status = 'running', network_cut_at = now()`} {
		f.exec(t, held)
		if err := f.TendSetup(t.Context()); err != nil || len(d.setups) != 0 || f.setupOf(t, id).State != "pending" {
			t.Fatalf("%s: asked %v, %v", held, d.setups, err)
		}
	}
	f.exec(t, `UPDATE igloos SET network_cut_at = NULL`)
	f.step(t, d)
}

func TestAResetTakesTheSetupBackUntilTheRepositoryIsClonedAgain(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id, igloo := f.setUp(t, d)
	f.ended(t, igloo, f.step(t, d), "succeeded", 0)
	f.ended(t, igloo, f.step(t, d), "succeeded", 0)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Reset(t.Context(), igloo, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if v := f.setupOf(t, id); v.State != "undone" || v.Step != 0 || len(v.Results) != 0 {
		t.Fatalf("after the reset the setup is %+v", v)
	}
	if _, err := f.Clone(t.Context(), igloo, by, RepoRef{Provider: "github", Repo: "firm/app"}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.step(t, d)
	if len(d.setups) != 3 || d.setups[2].Step != 0 {
		t.Fatalf("after the clone it asked %+v", d.setups)
	}
}

func TestANewIglooKeepsWhatItsRepositoryDeclares(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Repos = repos{}
	f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "2026.12.1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001})
	n := NewIgloo{Owner: f.owner, Name: "with-setup", Template: "base", MaxIgloos: 9, MaxRunning: 9, Setup: &appSetup,
		Repos: []RepoRef{{Provider: "github", Repo: "firm/app"}}, Settings: map[string]json.RawMessage{"igloos.cores": json.RawMessage("2")}}
	ig, err := f.Create(t.Context(), audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	if v := f.setupOf(t, ig.ID); v.State != "pending" || v.Repo != "firm/app" || !slices.Equal(v.Config.Setup[0].Run, []string{"uv", "sync"}) {
		t.Fatalf("the setup is %+v", v)
	}
	if cfg, err := f.agentConfig(t.Context(), ig.ID, ig.OwnerID, ig.WorkspaceKind, ig.SettingsJson); err != nil || cfg.Env["APP_ENV"] != "dev" {
		t.Errorf("the igloo's shells get %v, %v", cfg.Env, err)
	}

	// One that gets its work folder keeps the setup, without running it again.
	f.exec(t, `UPDATE igloo_setup SET state = 'done', step = 2`)
	n.Name, n.Setup, n.Repos, n.MovedFrom, n.SetupFrom = "moved", nil, nil, ig.ID.String(), ig.ID.String()
	moved, err := f.Create(t.Context(), audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	if v := f.setupOf(t, moved.ID); v.State != "done" || v.Config.Env["APP_ENV"] != "dev" {
		t.Errorf("the moved igloo's setup is %+v", v)
	}

	// A file that asks for no steps has nothing to run.
	plain := appSetup
	plain.Config.Setup = nil
	n = NewIgloo{Owner: f.owner, Name: "no-steps", Template: "base", MaxIgloos: 9, MaxRunning: 9, Setup: &plain, Settings: n.Settings}
	if ig, err = f.Create(t.Context(), audit.Event{}, n); err != nil {
		t.Fatal(err)
	}
	if v := f.setupOf(t, ig.ID); v.State != "done" {
		t.Errorf("without steps the setup is %s", v.State)
	}
}

func TestTheRepositorysExtensionsStayOffThePersonsList(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.Entitlements = synced
	d := &dialled{}
	id, _ := f.setUp(t, d)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"features.extensions": "marketplace"}'`)
	f.exec(t, `UPDATE igloo_personal SET repo_extensions_due = true`)
	f.tended(t)
	if !slices.Equal(d.own.asked, []string{"a.repo"}) || len(f.events(t, id, "setup.extensions")) != 1 {
		t.Fatalf("the igloo installed %v", d.own.asked)
	}
	d.own.now.Extensions = append(d.own.now.Extensions, "a.mine")
	d.own.now.Files = fontSize(15)
	f.later(settingsEvery + time.Minute)
	f.tended(t)
	if v := f.versions(t); len(v) != 1 || !slices.Equal(v[0].Extensions, []string{"a.mine"}) {
		t.Errorf("the person's list is %+v", v)
	}
	if len(d.own.asked) != 1 {
		t.Errorf("the extension was asked for again: %v", d.own.asked)
	}
}

// Iglu may have stopped trusting the repository since the igloo was made
// (spec §11.1), and Windows igloos run no steps: both say so, and nothing runs.
func TestStepsThatMayNotRunEndTheSetup(t *testing.T) {
	trusted := ents{"source.repo_config": `"trusted_only"`}
	for name, c := range map[string]struct {
		ents     ents
		patterns string
		kind     string
		why      string
	}{
		"trusted":           {trusted, `["firm/*"]`, KindContainer, ""},
		"no longer listed":  {trusted, `["firm/other"]`, KindContainer, "no longer uses the settings file of firm/app"},
		"off in the policy": {ents{"source.repo_config": `"off"`}, `["firm/*"]`, KindContainer, "no longer uses the settings file of firm/app"},
		"on Windows":        {trusted, `["firm/*"]`, KindWindowsVM, "for Linux igloos"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			d := &dialled{}
			id, _ := f.setUp(t, d)
			f.Entitlements, f.Settings = c.ents, settingsMap{"source.trusted_repo_patterns": json.RawMessage(c.patterns)}
			f.exec(t, `UPDATE igloos SET workspace_kind = $2 WHERE id = $1`, id, c.kind)
			if err := f.TendSetup(t.Context()); err != nil {
				t.Fatal(err)
			}
			v := f.setupOf(t, id)
			if c.why == "" {
				if v.State != "running" || len(d.setups) != 1 {
					t.Fatalf("it is %s, after %d steps", v.State, len(d.setups))
				}
				return
			}
			if v.State != "failed" || len(d.setups) != 0 || len(v.Results) != 1 || !strings.Contains(v.Results[0].Reason, c.why) {
				t.Fatalf("it is %s, after %d steps, with %+v", v.State, len(d.setups), v.Results)
			}
		})
	}
}

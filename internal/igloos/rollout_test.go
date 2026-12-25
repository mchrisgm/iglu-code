package igloos

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAStageShareHoldsTheEarlierStagesIgloos(t *testing.T) {
	n5, n25 := 0, 0
	for i := range 2000 {
		var id pgtype.UUID
		id.Bytes[0], id.Bytes[1], id.Valid = byte(i), byte(i>>8), true
		a, b := inStage(id, "python", "3.12.8", 5), inStage(id, "python", "3.12.8", 25)
		if a && !b {
			t.Fatal("an igloo in the 5% is not in the 25%")
		}
		if !inStage(id, "python", "3.12.8", 100) {
			t.Fatal("an igloo is not in the 100%")
		}
		n5, n25 = n5+boolInt(a), n25+boolInt(b)
	}
	if n5 < 60 || n5 > 140 || n25 < 400 || n25 > 600 {
		t.Errorf("shares of 2000: %d at 5%%, %d at 25%%", n5, n25)
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestAPatchRollsOutToRunningIgloosAndTheOldPatchGoesAtFinish(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	allowed := `{"python": ["3.12.*"]}`
	e := ents{"runtimes.allowed": allowed}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
		('python', '3.12.7', 'supported', '`+sum+`', '`+sum+`', false, now()),
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', false, now())`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb),
		runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.7', 'policy')`, id)
	f.exec(t, `INSERT INTO runtime_rollouts (lang, version, stage) VALUES ('python', '3.12.8', 100)`)

	had, err := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, id))
	if err != nil {
		t.Fatal(err)
	}
	// A rule went missing: it is back before the install, which may take 20 minutes.
	node, vmid := proxmox.FakeNode, f.vmidOf(t, id)
	if err := f.fake.DeleteFirewallRule(ctx, node, vmid, 0); err != nil {
		t.Fatal(err)
	}
	f.onRulesAt(t, d, node, vmid, len(had))

	// The pass installs it beside the old patch and makes it the default; a second pass leaves it.
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		r.patched(t)
	}
	want := agentapi.RuntimesRequest{
		Runtimes: []agentapi.Runtime{{Lang: "python", Version: "3.12.7", SHA256: sum}, {Lang: "python", Version: "3.12.8", SHA256: sum}},
		Defaults: map[string]string{"python": "3.12.8"},
	}
	if len(d.runtimes) != 1 || !reflect.DeepEqual(d.runtimes[0], want) {
		t.Fatalf("the agent was asked %+v,\nwant %+v", d.runtimes, want)
	}
	ig, _ := f.Get(ctx, id.String())
	if !strings.Contains(string(ig.RuntimesJson), `"python": {"source": "policy", "version": "3.12.8"}`) {
		t.Errorf("chosen versions %s", ig.RuntimesJson)
	}
	if f.audits(t, "igloo.runtime.patch", "success") != 1 {
		t.Error("the patch was not audited once")
	}

	// At Finish the old patch is taken out.
	if _, err := f.Finish(ctx, id.String(), Finish{Anyway: true}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if len(d.runtimes) != 2 || !reflect.DeepEqual(d.runtimes[1].Remove, []agentapi.Runtime{{Lang: "python", Version: "3.12.7"}}) {
		t.Fatalf("at Finish the agent was asked %+v", d.runtimes[1:])
	}
	var left []string
	rows, _ := f.pool.Query(ctx, "SELECT version FROM igloo_runtimes WHERE igloo_id = $1", id)
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		left = append(left, v)
	}
	if !reflect.DeepEqual(left, []string{"3.12.8"}) {
		t.Errorf("installed after Finish %v", left)
	}
}

// A Windows igloo is given builds for Windows alone (spec §12.18, §12.22): a pin gets the
// newest one that is published, and a patch without one passes it by. A template
// from before the catalogue follows no pin, and an igloo that was to have a version is told so.
func TestAWindowsIglooGetsBuildsForWindows(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	allowed := `{"python": ["3.12.*"]}`
	e := ents{"runtimes.allowed": allowed}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	linux, windows := strings.Repeat("c", 64), strings.Repeat("d", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at, windows_sha256, windows_published_at) VALUES
		('python', '3.12.7', 'supported', '`+linux+`', '`+linux+`', false, now(), '`+windows+`', now()),
		('python', '3.12.8', 'supported', '`+linux+`', '`+linux+`', false, now(), '`+windows+`', NULL),
		('python', '3.12.9', 'current', '`+linux+`', '`+linux+`', false, now(), '', NULL)`)
	f.exec(t, `UPDATE igloos SET workspace_kind = 'vm_windows', settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb) WHERE id = $1`, id)
	f.exec(t, `INSERT INTO runtime_rollouts (lang, version, stage) VALUES ('python', '3.12.9', 100)`)
	d.repoPins = agentapi.Pins{Repos: map[string]map[string]string{"app": {"python": "3.12"}}}
	pins := func() {
		t.Helper()
		if _, err := f.RefreshPins(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
			t.Fatal(err)
		}
	}

	d.runtimesErr = &agentapi.Refused{Status: http.StatusNotFound}
	pins()
	if _, err := installLanguages(ctx, d, agentapi.RuntimesRequest{}); !errors.Is(err, errNoLanguages) {
		t.Errorf("an old template: %v", err)
	}
	d.runtimes, d.runtimesErr = nil, nil
	pins()
	if len(d.runtimes) != 1 || !reflect.DeepEqual(d.runtimes[0].Runtimes, []agentapi.Runtime{{Lang: "python", Version: "3.12.7", SHA256: windows}}) {
		t.Fatalf("for the pin the agent was asked %+v", d.runtimes)
	}

	f.exec(t, `UPDATE igloos SET runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}}' WHERE id = $1`, id)
	pass := func() {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		r.patched(t)
	}
	pass()
	if len(d.runtimes) != 1 || f.audits(t, "igloo.runtime.patch", "failure") != 0 {
		t.Errorf("a patch without a build for Windows: asked %+v", d.runtimes[1:])
	}
	f.exec(t, `UPDATE runtimes SET windows_sha256 = '`+windows+`', windows_published_at = now() WHERE version = '3.12.9'`)
	pass()
	if len(d.runtimes) != 2 || d.runtimes[1].Defaults["python"] != "3.12.9" {
		t.Errorf("a patch with one: asked %+v", d.runtimes[1:])
	}
}

// patched waits until the installs beside the passes have ended.
func (r *Reconciler) patched(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		r.patches.mu.Lock()
		busy := r.patches.busy
		r.patches.mu.Unlock()
		if !busy {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the installs did not end")
		}
	}
}

// An install takes up to 20 minutes, and an igloo can make it take that long:
// the rest of what a pass does, for everyone, does not wait for it.
func TestAnInstallThatHangsHoldsNoPass(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20300, 20399)
	allowed := `{"python": ["3.12.*"]}`
	e := ents{"runtimes.allowed": allowed}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
		('python', '3.12.7', 'supported', '`+sum+`', '`+sum+`', false, now()),
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', false, now())`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb),
		runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.7', 'policy')`, id)
	f.exec(t, `INSERT INTO runtime_rollouts (lang, version, stage) VALUES ('python', '3.12.8', 100)`)
	hold, began := make(chan struct{}), make(chan struct{}, 1)
	d.onRuntimes = func() { began <- struct{}{}; <-hold }
	free := sync.OnceFunc(func() { close(hold) })
	defer free()
	pass := func() {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- r.Pass(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(20 * time.Second):
			free()
			t.Fatal("the pass waits for the install")
		}
	}
	pass()
	<-began
	node, vmid := proxmox.FakeNode, f.vmidOf(t, id)
	had, _ := f.fake.FirewallRules(ctx, node, vmid)
	if err := f.fake.DeleteFirewallRule(ctx, node, vmid, 0); err != nil {
		t.Fatal(err)
	}
	pass()
	if now, _ := f.fake.FirewallRules(ctx, node, vmid); len(now) != len(had) {
		t.Errorf("%d of %d firewall rules while an install hangs", len(now), len(had))
	}

	// It is stopped before the install ends: that is no fault of the patch.
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
	d.runtimesErr = errors.New("connection refused")
	free()
	r.patched(t)
	if n := f.audits(t, "igloo.runtime.patch", "failure"); n != 0 || len(d.runtimes) != 1 {
		t.Errorf("%d failures counted, %d installs", n, len(d.runtimes))
	}
	f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, id)
	d.runtimesErr, d.onRuntimes = nil, nil
	pass()
	r.patched(t)
	if n := f.audits(t, "igloo.runtime.patch", "success"); n != 1 {
		t.Errorf("installed %d times once it runs again", n)
	}
}

// onRulesAt fails the test if the agent is asked to install languages while
// the igloo's firewall lacks a rule.
func (f *fixture) onRulesAt(t *testing.T, d *dialled, node string, vmid, want int) {
	t.Helper()
	d.onRuntimes = func() {
		rules, err := f.fake.FirewallRules(context.Background(), node, vmid)
		if err != nil || len(rules) != want {
			t.Errorf("the install ran before the firewall was restored: %d rules, %v", len(rules), err)
		}
		d.onRuntimes = nil
	}
}

func TestARolloutAdvancesAfterEachStageAndPausesAboveTwoPercentFailures(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20200, 20299)
	allowed := `{"python": ["3.12.*"]}`
	e := ents{"runtimes.allowed": allowed}
	maps.Copy(e, generous)
	id, d, r := f.running(t, e)
	d.runtimesErr = errors.New("disk full")
	// soaked goes on to 25% in this pass, and does not reach this igloo there
	// either, or its install would fail as well.
	soaked := "3.12.8"
	for n := 9; inStage(id, "python", soaked, 25); n++ {
		soaked = fmt.Sprintf("3.12.%d", n)
	}
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
		('python', '3.12.7', 'supported', '`+sum+`', '`+sum+`', false, now()),
		('python', $1, 'current', '`+sum+`', '`+sum+`', false, now()),
		('python', '3.12.99', 'current', '`+sum+`', '`+sum+`', false, now())`, soaked)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb),
		runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.7', 'policy')`, id)
	f.exec(t, `INSERT INTO runtime_rollouts (lang, version, stage, stage_at) VALUES ('python', $1, 5, now() - interval '25 hours'), ('python', '3.12.99', 100, now())`, soaked)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	r.patched(t)
	if err := f.advanceRollouts(ctx); err != nil { // as the next pass does
		t.Fatal(err)
	}
	var stage int
	var reason string
	if err := f.pool.QueryRow(ctx, "SELECT stage, paused_reason FROM runtime_rollouts WHERE version = '3.12.99'").Scan(&stage, &reason); err != nil || reason != "1 of the 1 igloos it reached failed." {
		t.Errorf("3.12.99: stage %d, paused %q, %v", stage, reason, err)
	}
	if err := f.pool.QueryRow(ctx, "SELECT stage FROM runtime_rollouts WHERE version = $1", soaked).Scan(&stage); err != nil || stage != 25 {
		t.Errorf("%s at stage %d, %v; want 25", soaked, stage, err)
	}
	if f.audits(t, "runtime.rollout.pause", "success") != 1 || f.audits(t, "igloo.runtime.patch", "failure") != 1 {
		t.Error("the failure and the pause were not audited")
	}
	ig, _ := f.Get(ctx, id.String())
	if !strings.Contains(string(ig.RuntimesJson), `"3.12.7"`) {
		t.Errorf("a failed patch changed the default: %s", ig.RuntimesJson)
	}
}

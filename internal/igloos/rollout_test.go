package igloos

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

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
	sum := strings.Repeat("c", 64)
	f.exec(t, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
		('python', '3.12.7', 'supported', '`+sum+`', '`+sum+`', false, now()),
		('python', '3.12.8', 'current', '`+sum+`', '`+sum+`', false, now()),
		('python', '3.12.9', 'current', '`+sum+`', '`+sum+`', false, now())`)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || jsonb_build_object('runtimes.allowed', '`+allowed+`'::jsonb),
		runtimes_json = '{"python": {"version": "3.12.7", "source": "policy"}}' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.7', 'policy')`, id)
	// 3.12.8 has soaked a day at 5% and reaches no igloo of this test's bucket yet; 3.12.9 reaches all.
	f.exec(t, `INSERT INTO runtime_rollouts (lang, version, stage, stage_at) VALUES ('python', '3.12.8', 5, now() - interval '25 hours'), ('python', '3.12.9', 100, now())`)
	if inStage(id, "python", "3.12.8", 5) {
		f.exec(t, `DELETE FROM runtime_rollouts WHERE version = '3.12.8'`) // this igloo would take it; the advance is shown by 3.12.9's pause alone
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var stage int
	var reason string
	if err := f.pool.QueryRow(ctx, "SELECT stage, paused_reason FROM runtime_rollouts WHERE version = '3.12.9'").Scan(&stage, &reason); err != nil || reason != "1 of the 1 igloos it reached failed." {
		t.Errorf("3.12.9: stage %d, paused %q, %v", stage, reason, err)
	}
	if !inStage(id, "python", "3.12.8", 5) {
		if err := f.pool.QueryRow(ctx, "SELECT stage FROM runtime_rollouts WHERE version = '3.12.8'").Scan(&stage); err != nil || stage != 25 {
			t.Errorf("3.12.8 at stage %d, %v; want 25", stage, err)
		}
	}
	if f.audits(t, "runtime.rollout.pause", "success") != 1 || f.audits(t, "igloo.runtime.patch", "failure") != 1 {
		t.Error("the failure and the pause were not audited")
	}
	ig, _ := f.Get(ctx, id.String())
	if !strings.Contains(string(ig.RuntimesJson), `"3.12.7"`) {
		t.Errorf("a failed patch changed the default: %s", ig.RuntimesJson)
	}
}

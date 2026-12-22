package alerts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/notify"
)

// actions lists the newest alert's actions as "action status".
func (f *fixture) actions(t *testing.T) string {
	t.Helper()
	return f.row(t, `SELECT coalesce(string_agg((x->>'action') || ' ' || (x->>'status'), ', '), '') FROM (SELECT actions_json FROM alerts ORDER BY first_at DESC LIMIT 1) a, jsonb_array_elements(a.actions_json) AS x`)
}

func (f *fixture) wantActions(t *testing.T, want string) {
	t.Helper()
	if got := f.actions(t); got != want {
		t.Fatalf("actions %q, want %q", got, want)
	}
}

func (f *fixture) toldTo(who string) (out []notice) {
	for _, n := range f.told {
		if n.to == who {
			out = append(out, n)
		}
	}
	return out
}

func (f *fixture) idleGPU(t *testing.T, percent float64) {
	t.Helper()
	f.busy(t, 61, 1)
	f.exec(t, `UPDATE usage_samples SET gpus = 1, gpu_used = $1`, percent)
}

// Spec §17.2: the owner of an idle GPU is told, and its igloo is saved and
// stopped two hours later if it is still idle.
func TestAnIdleGPUIsStoppedAfterItsNotice(t *testing.T) {
	f := newFixture(t)
	f.only(t, "gpu-idle")
	f.idleGPU(t, 1)
	f.pass(t)
	f.wantActions(t, "notify_owner done, stop waiting")
	f.now = f.now.Add(119 * time.Minute)
	f.idleGPU(t, 1)
	f.pass(t)
	f.wantActions(t, "notify_owner done, stop waiting")
	f.now = f.now.Add(time.Minute)
	f.idleGPU(t, 1)
	f.pass(t)
	f.wantActions(t, "notify_owner done, stop done")
	if want := []string{"stop " + f.igloo}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
	owner := f.toldTo(f.owner)
	if len(owner) != 1 || owner[0].Kind != notify.IglooAlert || owner[0].Title != "GPU idle while allocated: risk" ||
		owner[0].Body != "Used only 1% of its GPUs on average for 1 hour. If that goes on, Iglu saves and stops the igloo in 2 hours." {
		t.Errorf("told the owner %+v", owner)
	}
	// What the owner was told is on the igloo's timeline too.
	var event string
	if err := f.pool.QueryRow(t.Context(), `SELECT string_agg(kind || ' ' || (data_json ->> 'what') || ': ' || (data_json ->> 'error'), '|') FROM igloo_events WHERE igloo_id = $1`, f.igloo).Scan(&event); err != nil ||
		event != "alert.raised GPU idle while allocated: Used only 1% of its GPUs on average for 1 hour." {
		t.Errorf("timeline = %q, %v", event, err)
	}

	// It fires again after its cooldown: it is done again, not before.
	f.now = f.now.Add(121 * time.Minute)
	f.idleGPU(t, 1)
	f.pass(t)
	f.wantActions(t, "notify_owner done, stop done")
	if n := len(f.toldTo(f.owner)); n != 2 || len(f.did) != 1 {
		t.Errorf("told the owner %d times and did %q, want them told a second time", n, f.did)
	}
	f.now = f.now.Add(120 * time.Minute)
	f.idleGPU(t, 1)
	f.pass(t)
	f.wantActions(t, "notify_owner done, stop waiting")
}

func TestAWaitEndsWhenTheRuleStopsFiring(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*testing.T, *fixture)
		note   string
	}{
		"the GPU is used":     {func(t *testing.T, f *fixture) { f.idleGPU(t, 80) }, "It no longer applies."},
		"the rule is off":     {func(t *testing.T, f *fixture) { f.only(t) }, "The rule was turned off."},
		"the rule is deleted": {func(t *testing.T, f *fixture) { f.exec(t, `DELETE FROM anomaly_rules`) }, "The rule was deleted."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.only(t, "gpu-idle")
			f.idleGPU(t, 1)
			f.pass(t)
			f.now = f.now.Add(3 * time.Hour)
			c.change(t, f)
			f.pass(t)
			f.wantActions(t, "notify_owner done, stop cancelled")
			if got := f.row(t, `SELECT actions_json->1->>'note' FROM alerts`); got != c.note {
				t.Errorf("note %q, want %q", got, c.note)
			}
		})
	}
}

func TestAnActionThatFailsSaysSo(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE anomaly_rules SET actions = '{alert,freeze_user,quarantine}' WHERE id = 'crypto-mining'`)
	f.refuse = errors.New("Proxmox did not answer")
	f.busy(t, 31, 4)
	f.pass(t)
	f.wantActions(t, "freeze_user failed, quarantine failed")
	if got := f.row(t, `SELECT outcome || ' ' || count(*) FROM audit_events WHERE action = 'alert.action' GROUP BY outcome`); got != "failure 2" {
		t.Errorf("audited %s, want failure 2", got)
	}
	f.refuse = nil
	f.now = f.now.Add(time.Minute)
	f.busy(t, 31, 4)
	f.pass(t)
	if len(f.did) != 0 {
		t.Errorf("did %q within the cooldown", f.did)
	}
}

// Spec §17.4: security hears of every alert, and administrators of those
// that are high or critical. Compliance hears of information barriers.
func TestWhoHearsOfAnAlert(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `INSERT INTO egress_decisions VALUES ($1, $2, 'a.example', 443, 'not_allowed', $3, 51)`, f.igloo, f.owner, f.now)
	f.pass(t)
	f.exec(t, `INSERT INTO egress_decisions VALUES ($1, $2, 'btc.f2pool.com', 443, '', $3, 1)`, f.igloo, f.owner, f.now)
	f.pass(t)
	f.exec(t, `INSERT INTO barrier_events (actor_id, purpose, created_at) SELECT $1, 'share', $2 FROM generate_series(1, 4)`, f.owner, f.now)
	f.pass(t)
	f.exec(t, `UPDATE igloos SET backup_gap_since = $1`, f.at(50*60))
	f.pass(t)
	f.pass(t)
	want := []struct{ to, kind, title, link string }{
		{"security", notify.AlertRaised, "Medium alert: Denied-connection storm", "/admin/alerts/"},
		{"security admin", notify.AlertCritical, "Critical alert: Mining pool access", "/admin/alerts/"},
		{"compliance", notify.BarrierAttempts, "Medium alert: Information barrier attempts", "/admin/barriers"},
		{"admin", notify.AlertRaised, "Medium alert: Backup coverage gap", "/admin/alerts/"},
	}
	if len(f.told) != len(want) {
		t.Fatalf("told %+v", f.told)
	}
	for i, w := range want {
		if g := f.told[i]; g.to != w.to || g.Kind != w.kind || g.Title != w.title || !strings.HasPrefix(g.Link, w.link) {
			t.Errorf("told %+v, want %+v", g, w)
		}
	}
	if got := f.told[0].Body; got != "Alice, igloo risk. The network refused 51 of its connections in 10 minutes." {
		t.Errorf("body %q", got)
	}
}

// Someone does not hear of an alert about themselves, and an information
// barrier hides the person from those it keeps apart, not the alert.
func TestAnAlertHidesWhoABarrierHides(t *testing.T) {
	f := newFixture(t)
	f.settings["notifications.alert_roles"] = `["harry", "gina", "` + f.owner + `"]`
	f.svc.Barred = func(_ context.Context, viewer, _ string) (bool, error) { return viewer == "gina", nil }
	storm := `INSERT INTO egress_decisions VALUES ($1, $2, 'a.example', 443, 'not_allowed', $3, 51)`
	f.exec(t, storm, f.igloo, f.owner, f.now)
	f.pass(t)
	if len(f.told) != 1 || f.told[0].to != "harry" {
		t.Fatalf("told %+v, want harry alone", f.told)
	}
	f.settings["notifications.alert_roles"] = `["gina"]`
	f.now = f.now.Add(2 * time.Hour)
	f.exec(t, storm, f.igloo, f.owner, f.now)
	f.pass(t)
	if len(f.told) != 2 || f.told[1].to != "gina" || f.told[1].Link != "" || strings.Contains(f.told[1].Body, "Alice") || strings.Contains(f.told[1].Body, "risk") {
		t.Fatalf("told %+v, want gina told without the names", f.told)
	}
}

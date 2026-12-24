package igloos

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) autosaves(t *testing.T, ig Igloo) []string {
	t.Helper()
	points, err := f.SavePoints(context.Background(), ig)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range points {
		if p.Kind == "auto" {
			out = append(out, p.Name)
		}
	}
	return out
}

func (f *fixture) refusedStart(t *testing.T, id pgtype.UUID) string {
	t.Helper()
	_, err := f.Start(context.Background(), id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}})
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("Start = %v, want a refusal", err)
	}
	return r.Code
}

func TestAnIglooPastItsLifetimeIsWarnedThenSavedAndStopped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"igloos.max_lifetime_days": 1}', created_at = now() - interval '23 hours' WHERE id = $1`, id)

	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var warned int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooExpiring).Scan(&warned); err != nil || warned != 1 {
		t.Errorf("lifetime warnings %d, %v", warned, err)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("an igloo with an hour to go is %s", status)
	}

	f.exec(t, `UPDATE igloos SET created_at = now() - interval '25 hours' WHERE id = $1`, id)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "saved" {
		t.Fatalf("after its lifetime: %s (%s)", status, reason)
	}
	ig, _ := f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 1 {
		t.Errorf("autosaves %v", autos)
	}
	if ct, _ := f.fake.Container(f.vmidOf(t, id)); ct.Status != "stopped" {
		t.Errorf("container %s", ct.Status)
	}
	if code := f.refusedStart(t, id); code != "expired" {
		t.Errorf("starting an expired igloo: %s", code)
	}
	if f.audits(t, "igloo.park", "success") != 1 {
		t.Error("the stop was not audited")
	}
}

func TestASuspendedOwnersIglooIsSavedStoppedAndKeptFromStarting(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, f.owner)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "saved" {
		t.Fatalf("after the suspension: %s (%s)", status, reason)
	}
	if code := f.refusedStart(t, id); code != "owner_suspended" {
		t.Errorf("starting a suspended person's igloo: %s", code)
	}

	f.exec(t, `UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1`, f.owner)
	if _, err := f.Start(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Errorf("resumed from saved: %s (%s)", status, reason)
	}
}

func TestOnlyTheThreeNewestAutosavesAreKept(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, _ := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	for _, name := range []string{"auto-a", "auto-b", "auto-c"} {
		if _, err := f.fake.Snapshot(ctx, "pve-mock", vmid, name, ""); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := f.Park(ctx, id.String(), "idle"); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	autos := f.autosaves(t, ig)
	if len(autos) != 3 || autos[0] != "auto-b" {
		t.Errorf("autosaves %v, want auto-b, auto-c and the new one", autos)
	}
	if f.audits(t, "igloo.save_point.prune", "success") != 1 {
		t.Error("the pruning was not audited")
	}
}

func TestAnIglooKeptAsEvidenceKeepsEveryAutosave(t *testing.T) {
	ctx := context.Background()
	for name, mark := range map[string]string{"on legal hold": "legal_hold = true", "cut off": "network_cut_at = now()"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id, _, _ := f.running(t, generous)
			for _, name := range []string{"auto-a", "auto-b", "auto-c"} {
				if _, err := f.fake.Snapshot(ctx, "pve-mock", f.vmidOf(t, id), name, ""); err != nil {
					t.Fatal(err)
				}
			}
			// It happens once the autosave has begun.
			f.pve = snapping{API: f.pve, during: func() { f.exec(t, `UPDATE igloos SET `+mark+` WHERE id = $1`, id) }}
			if _, err := f.Park(ctx, id.String(), "idle"); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			ig, _ := f.Get(ctx, id.String())
			if autos := f.autosaves(t, ig); len(autos) != 4 || f.audits(t, "igloo.save_point.prune", "success") != 0 {
				t.Errorf("autosaves %v, want all four", autos)
			}
		})
	}
}

func TestASuspendedOwnersIgloosAreDeletedAfterTheirDays(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	gone, _, r := f.running(t, generous)
	kept := f.queue(t, "kept", "2026.12.1", size(1, 2048, 10, false))
	f.exec(t, `UPDATE igloos SET legal_hold = true WHERE id = $1`, kept)
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual', suspended_at = now() - interval '13 days' WHERE id = $1`, f.owner)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, gone); status != "saved" {
		t.Fatalf("13 days after the suspension: %s", status)
	}

	f.exec(t, `UPDATE users SET suspended_at = now() - interval '15 days' WHERE id = $1`, f.owner)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	var left []string
	rows, _ := f.pool.Query(ctx, "SELECT name FROM igloos")
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		left = append(left, n)
	}
	if rows.Err() != nil || len(left) != 1 {
		t.Errorf("igloos left %v, %v; want only the one on legal hold", left, rows.Err())
	}
	if f.audits(t, "igloo.delete", "success") != 1 {
		t.Error("the delete was not audited")
	}
}

func TestIgloosOnABlockedTemplateRunUntilTheGraceEnds(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	f.exec(t, `UPDATE templates SET status = 'blocked', blocked_at = now() - interval '13 days'`)

	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var warned int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooTemplateBlocked).Scan(&warned); err != nil || warned != 1 {
		t.Errorf("blocked-template notices %d, %v", warned, err)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("within the grace period: %s", status)
	}

	f.exec(t, `UPDATE templates SET blocked_at = now() - interval '15 days'`)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "saved" {
		t.Fatalf("after the grace period: %s (%s)", status, reason)
	}
	if code := f.refusedStart(t, id); code != "template_blocked" {
		t.Errorf("starting an igloo on a blocked template: %s", code)
	}
}

func TestARunningIglooIsAutosavedOnItsInterval(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"saving.autosave_interval_hours": "4"}
	for k, v := range generous {
		e[k] = v
	}
	id, _, r := f.running(t, e)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"saving.autosave_interval_hours": 4}', status_at = now() - interval '3 hours' WHERE id = $1`, id)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 0 {
		t.Fatalf("autosaved after 3 of 4 hours: %v", autos)
	}

	f.exec(t, `UPDATE igloos SET status_at = now() - interval '5 hours' WHERE id = $1`, id)
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	ig, _ = f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 1 {
		t.Errorf("autosaves %v, want one", autos)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("after the autosave the igloo is %s", status)
	}
	if f.audits(t, "igloo.autosave", "success") != 1 {
		t.Error("the autosave was not audited once")
	}
}

func TestAnIdleIglooIsWarnedThenSavedAndStopped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	count := func(kind string) int {
		var n int
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", kind).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	pass := func() {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}

	// Just started after a long break: the idle time counts from the start.
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"igloos.idle_stop_minutes": 30}',
		last_active_at = now() - interval '3 hours' WHERE id = $1`, id)
	for _, do := range []func(context.Context, string, audit.Event) (Igloo, error){f.Stop, f.Start} {
		if _, err := do(ctx, id.String(), audit.Event{}); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	pass()
	if status, _ := f.statusOf(t, id); status != "running" || count(notify.IglooIdleSoon) != 0 {
		t.Fatalf("a just-started igloo: %s, %d warnings", status, count(notify.IglooIdleSoon))
	}

	f.exec(t, `UPDATE igloos SET last_active_at = now() - interval '25 minutes', status_at = now() - interval '2 hours' WHERE id = $1`, id)
	pass()
	pass()
	if status, _ := f.statusOf(t, id); status != "running" || count(notify.IglooIdleSoon) != 1 {
		t.Fatalf("idle for 25 of 30 minutes: %s, %d warnings", status, count(notify.IglooIdleSoon))
	}

	f.exec(t, `UPDATE igloos SET last_active_at = now() - interval '31 minutes' WHERE id = $1`, id)
	// A shared site set to keep the igloo awake holds the idle stop off (spec §24.5).
	f.exec(t, `INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, keep_awake)
		SELECT id, owner_id, 'myriskapp', 'live_port', 8501, 'iglu_users', true FROM igloos WHERE id = $1`, id)
	pass()
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("kept awake by a shared site: %s", status)
	}
	f.exec(t, `UPDATE sites SET exposure = 'private' WHERE igloo_id = $1`, id)
	// So does a job, running or waiting to (spec §23.3).
	_, run := f.jobRunning(t, id.String())
	pass()
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("with a job running: %s", status)
	}
	f.exec(t, `UPDATE job_runs SET status = 'succeeded', ended_at = now() WHERE id = $1`, run)
	// So does a guest, once they have joined (spec §12.19).
	f.exec(t, `INSERT INTO collab_sessions (igloo_id, started_at, ends_at) VALUES ($1, now(), now() + interval '1 hour')`, id)
	f.exec(t, `INSERT INTO collab_participants (session_id, user_id, role, invited_at, ends_at, joined_at, seen_at)
		SELECT id, $2, 'watch', now(), ends_at, now(), now() FROM collab_sessions WHERE igloo_id = $1`, id, f.owner)
	pass()
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Fatalf("with a guest in it: %s", status)
	}
	f.exec(t, `UPDATE collab_participants SET joined_at = NULL, seen_at = NULL`)
	pass()
	if status, reason := f.statusOf(t, id); status != "saved" {
		t.Fatalf("idle for 31 minutes: %s (%s)", status, reason)
	}
	ig, _ := f.Get(ctx, id.String())
	if autos := f.autosaves(t, ig); len(autos) != 1 {
		t.Errorf("autosaves %v", autos)
	}
	if count(notify.IglooIdleStopped) != 1 {
		t.Errorf("idle-stopped notices %d", count(notify.IglooIdleStopped))
	}
	var reason string
	if err := f.pool.QueryRow(ctx, `SELECT details_json->>'reason' FROM audit_events WHERE action = 'igloo.park'`).Scan(&reason); err != nil || reason != "the igloo was idle for 30 minutes" {
		t.Errorf("park reason %q, %v", reason, err)
	}
	// Idle is not a rule against starting it again.
	if _, err := f.Start(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Errorf("starting it again: %v", err)
	}
}

func TestAnIglooOpenedAgainDuringAPassIsNotStoppedForBeingIdle(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"igloos.idle_stop_minutes": 30}',
		last_active_at = now() - interval '31 minutes', status_at = now() - interval '2 hours' WHERE id = $1`, id)
	listed, err := store.New(f.pool).ReconcileTargets(ctx, id)
	if err != nil || len(listed) != 1 {
		t.Fatalf("%d targets, %v", len(listed), err)
	}
	f.exec(t, `UPDATE igloos SET last_active_at = now() WHERE id = $1`, id)
	if err := r.one(ctx, listed[0]); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Errorf("an igloo somebody just opened is %s (%s)", status, reason)
	}
}

func TestAutosavesDoNotKeepAnIdleIglooRunning(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := ents{"saving.autosave_interval_hours": "1", "igloos.idle_stop_minutes": "120"}
	for k, v := range generous {
		if _, set := e[k]; !set {
			e[k] = v
		}
	}
	id, _, r := f.running(t, e)
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"saving.autosave_interval_hours": 1, "igloos.idle_stop_minutes": 120}' WHERE id = $1`, id)

	// An hour passes and the autosave runs; another hour and a bit, and it is idle.
	for i := range 2 {
		f.Now = func() time.Time { return time.Now().Add(time.Duration(i) * time.Second) } // two save point names
		f.exec(t, `UPDATE igloos SET last_active_at = last_active_at - interval '61 minutes', status_at = status_at - interval '61 minutes' WHERE id = $1`, id)
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
	}
	if status, reason := f.statusOf(t, id); status != "saved" {
		t.Fatalf("idle for 122 of 120 minutes: %s (%s)", status, reason)
	}
}

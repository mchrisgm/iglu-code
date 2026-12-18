package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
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

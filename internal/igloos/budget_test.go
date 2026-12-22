package igloos

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const usedUp = "Your team's budget for December is used up. Ask your group owner."

// billed gives the igloo a billing group whose budget is used up.
func (f *fixture) billed(t *testing.T, id pgtype.UUID) (group pgtype.UUID) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Risk') RETURNING id`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET billing_group_id = $2 WHERE id = $1`, id, group)
	f.Budget = func(_ context.Context, owner, billed pgtype.UUID) (string, error) {
		if billed != group {
			return "", nil
		}
		if owner.String() != f.owner {
			t.Errorf("asked for %s", owner)
		}
		return usedUp, nil
	}
	return group
}

// A used-up budget blocks new starts and resumes billed to its group, and
// nothing else (spec §14.4).
func TestAUsedUpBudgetBlocksStartsAndResumes(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.billed(t, id)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	if ig, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatalf("stopping: %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	for _, status := range []string{"stopped", "saved"} {
		f.exec(t, `UPDATE igloos SET status = $2 WHERE id = $1`, id, status)
		var refused *Refusal
		if _, err := f.Start(ctx, id.String(), by); !errors.As(err, &refused) || refused.Code != "budget_used_up" || refused.Message != usedUp {
			t.Errorf("starting a %s igloo: %v", status, err)
		}
	}
	// Tutorials cost the team nothing (§29.3).
	f.exec(t, `UPDATE igloos SET status = 'stopped', practice = true, practice_tutorial = 'first-igloo' WHERE id = $1`, id)
	if _, err := f.Start(ctx, id.String(), by); err != nil {
		t.Errorf("starting a practice igloo: %v", err)
	}
	f.actions.Wait()
}

func TestAUsedUpBudgetBlocksNewIgloos(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.templates(t, store.UpsertTemplateParams{ID: "base", Version: "1", Name: "Base", Flavour: "base", Status: "current", Vmid: 9001})
	group := f.billed(t, f.igloo(t, "other", "stopped", 0, 0))
	n := NewIgloo{Owner: f.owner, Name: "risk-model", Template: "base", BillingGroup: group.String(), MaxIgloos: 5, MaxRunning: 5}
	if _, err := f.Create(ctx, audit.Event{}, n); refusal(err) != "budget_used_up" {
		t.Errorf("billed to the group: %v", err)
	}
	n.BillingGroup = ""
	if _, err := f.Create(ctx, audit.Event{}, n); err != nil {
		t.Errorf("billed to nobody: %v", err)
	}
}

// A request that waited for room is held to the budget once there is some.
func TestAWaitingRequestEndsWhenTheBudgetIsUsedUp(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.igloo(t, "stopped-one", "stopped", 0, 0)
	made := f.igloo(t, "new-one", "queued", 0, 0)
	group := f.billed(t, id)
	f.exec(t, `UPDATE igloos SET billing_group_id = $1, settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}'`, group)
	f.exec(t, `UPDATE igloos SET wait_action = 'start', wait_since = now(), wait_until = now() + interval '1 hour' WHERE id = $1`, id)
	f.exec(t, `UPDATE igloos SET status = 'waiting', wait_action = 'create', wait_since = now(), wait_until = now() + interval '1 hour' WHERE id = $1`, made)
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []pgtype.UUID{id, made} {
		if ig, _ := f.Get(ctx, id.String()); ig.WaitAction.Valid || ig.Error != usedUp {
			t.Errorf("%s waits %v: %q", ig.Name, ig.WaitAction.Valid, ig.Error)
		}
	}
}

// Running igloos go on past the budget, unless usage.budget_stop_running
// says they are saved and stopped (spec §14.4).
func TestABudgetStopsRunningIgloosOnlyWhenSet(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	f.billed(t, id)
	pass := func() string {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		status, _ := f.statusOf(t, id)
		return status
	}
	if status := pass(); status != "running" {
		t.Fatalf("with the setting off: %s", status)
	}
	f.Settings = settingsMap{"usage.budget_stop_running": true}
	f.exec(t, `UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo' WHERE id = $1`, id)
	if status := pass(); status != "running" {
		t.Fatalf("a practice igloo: %s", status)
	}
	f.exec(t, `UPDATE igloos SET practice = false, practice_tutorial = NULL WHERE id = $1`, id)
	if status := pass(); status != "saved" {
		t.Fatalf("with the setting on: %s", status)
	}
	if told := f.told(t, notify.IglooBudgetStopped); len(told) != 1 {
		t.Errorf("told %v", told)
	}
	var reason string
	if err := f.pool.QueryRow(ctx, `SELECT details_json->>'reason' FROM audit_events WHERE action = 'igloo.park'`).Scan(&reason); err != nil || reason != "the team's budget is used up" {
		t.Errorf("audited as %q, %v", reason, err)
	}
}

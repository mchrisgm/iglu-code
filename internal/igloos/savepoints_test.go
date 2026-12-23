package igloos

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

func names(points []SavePoint) []string {
	var out []string
	for _, p := range points {
		out = append(out, p.Name)
	}
	return out
}

func (f *fixture) points(t *testing.T, id string) []string {
	t.Helper()
	ig, err := f.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	points, err := f.SavePoints(context.Background(), ig)
	if err != nil {
		t.Fatal(err)
	}
	return names(points)
}

func TestSavePointsAreTakenListedAndCapped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d).String()
	clock := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	f.Now = func() time.Time { return clock }

	ig, err := f.Snapshot(ctx, id, "before the refactor", 2, audit.Event{})
	if err != nil || ig.Status != "saving" {
		t.Fatalf("Snapshot = %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, ig.ID); status != "running" {
		t.Errorf("after the snapshot: %s", status)
	}
	if d.synced != 1 {
		t.Errorf("flushed %d times", d.synced)
	}
	ig, _ = f.Get(ctx, id)
	points, err := f.SavePoints(ctx, ig)
	if err != nil || !slices.Equal(names(points), []string{"base", "save-20261218-093000"}) || points[1].Note != "before the refactor" || points[1].Kind != "save" || points[0].Kind != "base" {
		t.Fatalf("save points %+v, %v", points, err)
	}

	clock = clock.Add(time.Minute)
	if _, err := f.Snapshot(ctx, id, "", 2, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	clock = clock.Add(time.Minute)
	var refused *Refusal
	if _, err := f.Snapshot(ctx, id, "", 2, audit.Event{}); !errors.As(err, &refused) || refused.Code != "save_points_full" {
		t.Errorf("a third save point with room for two = %v", err)
	}
	if n := f.audits(t, "igloo.snapshot", audit.Success); n != 2 {
		t.Errorf("%d igloo.snapshot records", n)
	}

	// Delete: named saves only.
	if _, err := f.DeleteSavePoint(ctx, id, "base", audit.Event{}); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("deleting base = %v", err)
	}
	if _, err := f.DeleteSavePoint(ctx, id, "save-nothing", audit.Event{}); !errors.As(err, &refused) || refused.Code != "no_save_point" {
		t.Errorf("deleting nothing = %v", err)
	}
	if _, err := f.DeleteSavePoint(ctx, id, "save-20261218-093000", audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if got := f.points(t, id); !slices.Equal(got, []string{"base", "save-20261218-093100"}) {
		t.Errorf("after the delete: %v", got)
	}
}

func TestRestoreDeletesLaterSavePointsAndStartsTheIglooAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	uid := f.built(t, d)
	id := uid.String()
	clock := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	f.Now = func() time.Time { return clock }
	for range 2 {
		if _, err := f.Snapshot(ctx, id, "", 5, audit.Event{}); err != nil {
			t.Fatal(err)
		}
		f.actions.Wait()
		clock = clock.Add(time.Minute)
	}
	ig, _ := f.Get(ctx, id)
	if later, err := f.Later(ctx, ig, "save-20261218-093000"); err != nil || !slices.Equal(later, []string{"save-20261218-093100"}) {
		t.Fatalf("Later = %v, %v", later, err)
	}
	applied := len(d.applied)
	// The agent enrols again, as its disk went back, between Iglu's reading of
	// its credentials and their rotation.
	sealed, err := f.keys.Seal([]byte("enrolled again"), controlContext(uid))
	if err != nil {
		t.Fatal(err)
	}
	raced := false
	d.onStatus = func() {
		if c, _ := f.fake.Container(f.vmidOf(t, uid)); !raced && len(c.RolledBack) == 1 && c.Status == "running" {
			raced = true
			if _, err := f.pool.Exec(ctx, `UPDATE igloos SET agent_control_sealed = $1 WHERE id = $2`, sealed, uid); err != nil {
				t.Error(err)
			}
		}
	}

	if _, err := f.Restore(ctx, id, "save-20261218-093000", audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if !raced {
		t.Error("the agent did not enrol again")
	}
	if status, reason := f.statusOf(t, uid); status != "running" {
		t.Fatalf("after the restore: %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(f.vmidOf(t, uid))
	if !slices.Equal(c.Snapshots, []string{"base", "save-20261218-093000"}) || !slices.Equal(c.RolledBack, []string{"save-20261218-093000"}) || c.Status != "running" {
		t.Errorf("container: snapshots %v, rolled back to %v, %s", c.Snapshots, c.RolledBack, c.Status)
	}
	if len(d.applied) != applied+1 {
		t.Errorf("the configuration was pushed %d times after the restore", len(d.applied)-applied)
	}
	var discarded []string
	if err := f.pool.QueryRow(ctx, `SELECT ARRAY(SELECT jsonb_array_elements_text(details_json->'discarded')) FROM audit_events WHERE action = 'igloo.restore'`).Scan(&discarded); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(discarded, []string{"save-20261218-093100"}) {
		t.Errorf("audited as discarding %v", discarded)
	}

	// Reset goes back to base; a stopped igloo stays stopped.
	if _, err := f.Stop(ctx, id, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.Reset(ctx, id, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	c, _ = f.fake.Container(f.vmidOf(t, uid))
	if status, _ := f.statusOf(t, uid); status != "stopped" || !slices.Equal(c.Snapshots, []string{"base"}) {
		t.Errorf("after the reset: %s, snapshots %v", status, c.Snapshots)
	}
}

func TestRestoreKeepsForensicSnapshotsAndLegalHolds(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	uid := f.built(t, &dialled{})
	id := uid.String()
	if _, err := f.fake.Snapshot(ctx, "pve-mock", f.vmidOf(t, uid), "forensic-20261218", "evidence"); err != nil {
		t.Fatal(err)
	}
	var refused *Refusal
	if _, err := f.Reset(ctx, id, audit.Event{}); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("a reset past a forensic snapshot = %v", err)
	}
	if _, err := f.DeleteSavePoint(ctx, id, "forensic-20261218", audit.Event{}); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("deleting a forensic snapshot = %v", err)
	}
	if status, _ := f.statusOf(t, uid); status != "running" {
		t.Errorf("a refused action moved the igloo to %s", status)
	}

	if _, err := f.Snapshot(ctx, id, "", 5, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET legal_hold = true WHERE id = $1", uid); err != nil {
		t.Fatal(err)
	}
	saved := f.points(t, id)[2]
	if _, err := f.DeleteSavePoint(ctx, id, saved, audit.Event{}); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("deleting %s on legal hold = %v", saved, err)
	}
}

func TestRestoringASavedIglooResumesItFromThatSavePoint(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	uid := f.built(t, d)
	id := uid.String()
	if _, err := f.Finish(ctx, id, Finish{Keep: 3, Anyway: true}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	applied := len(d.applied)

	if _, err := f.Restore(ctx, id, BaseSnapshot, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, uid); status != "running" {
		t.Fatalf("after resuming from base: %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(f.vmidOf(t, uid))
	if !slices.Equal(c.Snapshots, []string{"base"}) || c.Status != "running" {
		t.Errorf("container: snapshots %v, %s", c.Snapshots, c.Status)
	}
	if len(d.applied) != applied+1 {
		t.Errorf("the configuration was pushed %d times on resume", len(d.applied)-applied)
	}

	// A saved igloo of a suspended owner is not resumed this way either.
	if _, err := f.Finish(ctx, id, Finish{Anyway: true}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, f.owner)
	var refused *Refusal
	if _, err := f.Restore(ctx, id, BaseSnapshot, audit.Event{}); !errors.As(err, &refused) || refused.Code != "owner_suspended" {
		t.Errorf("resuming a suspended owner's igloo = %v", err)
	}
}

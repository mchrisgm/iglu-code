package igloos

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// A small start that fits does not get in ahead of an older, bigger one that
// waits for the same team pool (spec §5.8, D-236).
func TestANewRequestWaitsBehindAnOlderOneForTheSameTeam(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	var team pgtype.UUID
	if err := f.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO group_quotas (group_id, running_cores) VALUES ($1, 8)`, team)
	sized := func(name, status string, cores int) pgtype.UUID {
		id := f.igloo(t, name, status, 0, 0)
		f.exec(t, `UPDATE igloos SET billing_group_id = $2, settings_json = jsonb_build_object('igloos.cores', $3::int) WHERE id = $1`, id, team, cores)
		return id
	}
	sized("busy", "running", 6)
	alice, bob := sized("alice", "stopped", 4), sized("bob", "stopped", 2)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	for _, id := range []pgtype.UUID{alice, bob} {
		if ig, err := f.Start(ctx, id.String(), by); err != nil || ig.Status != "stopped" || !ig.WaitAction.Valid {
			t.Fatalf("start of %s = %s, waiting %v, %v", ig.Name, ig.Status, ig.WaitAction.Valid, err)
		}
	}

	// Room for the older one only: it gets in, and the later one keeps waiting.
	f.exec(t, `UPDATE group_quotas SET running_cores = 10`)
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	for id, waits := range map[pgtype.UUID]bool{alice: false, bob: true} {
		if ig, _ := f.Get(ctx, id.String()); ig.WaitAction.Valid != waits {
			t.Errorf("%s waiting = %v, want %v", ig.Name, ig.WaitAction.Valid, waits)
		}
	}
}

// Two starts at once cannot both take the owner's last running place (spec §12.9).
func TestTwoStartsAtOnceCannotBothTakeTheOwnersLastPlace(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"igloos.max_running_igloos": `1`}
	ids := []pgtype.UUID{f.igloo(t, "alice", "stopped", 0, 0), f.igloo(t, "bob", "stopped", 0, 0)}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	for round := range 5 {
		f.exec(t, `UPDATE igloos SET status = 'stopped', error = ''`)
		errs := make([]error, len(ids))
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = f.Start(ctx, id.String(), by)
			}()
		}
		wg.Wait()
		f.actions.Wait()
		refused := 0
		for _, err := range errs {
			var no *Refusal
			if errors.As(err, &no) && no.Code == "running_limit" {
				refused++
			} else if err != nil {
				t.Fatal(err)
			}
		}
		if refused != 1 {
			t.Fatalf("round %d: %d of 2 starts refused, want 1", round, refused)
		}
	}
}

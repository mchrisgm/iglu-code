package igloos

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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

// heldStarts is a cluster on which a start's work waits at its first call.
type heldStarts struct {
	proxmox.API
	gate chan struct{}
}

func (h *heldStarts) Config(ctx context.Context, node string, vmid int) (map[string]string, error) {
	<-h.gate
	return h.API.Config(ctx, node, vmid)
}

// Two starts at once cannot both take the owner's last running place (spec §12.9).
func TestTwoStartsAtOnceCannotBothTakeTheOwnersLastPlace(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"igloos.max_running_igloos": `1`}
	ids := []pgtype.UUID{f.igloo(t, "alice", "stopped", 0, 0), f.igloo(t, "bob", "stopped", 0, 0)}
	f.exec(t, `UPDATE igloos SET settings_json = '{"igloos.cores": 1, "igloos.memory_mb": 1024, "igloos.disk_gb": 10}'`)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	held := &heldStarts{API: f.pve}
	f.pve = held

	for round := range 5 {
		f.exec(t, `UPDATE igloos SET status = 'stopped', error = ''`)
		held.gate = make(chan struct{}) // the first start keeps its place until both have been answered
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
		close(held.gate)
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

	// A practice igloo takes no place (spec §29.3), so it starts beside one that runs.
	f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, ids[0])
	practice := f.igloo(t, "try-it", "stopped", 0, 0)
	f.exec(t, `UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo' WHERE id = $1`, practice)
	if _, err := f.Start(ctx, practice.String(), by); err != nil {
		t.Errorf("starting a practice igloo at the limit = %v", err)
	}
	f.actions.Wait()
}

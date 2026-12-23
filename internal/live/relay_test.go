package live

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func relayPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// Consoles on a server that does not lead show what the leader sampled, and
// Proxmox is asked by the leader only (spec §15.3).
func TestAConsoleElsewhereShowsTheLeadersSample(t *testing.T) {
	pool := relayPool(t)
	ctx := context.Background()
	id := uuid.New()
	cluster := &fakeSources{now: time.Unix(1060, 0), rows: []store.LiveIgloosRow{row(id, 101, "running")},
		guests: []proxmox.Resource{{VMID: 101, Node: "pve1", Status: "running", CPU: 0.25, NetIn: 1000}}}
	first := true // leads
	src := cluster.sources()
	src.Relay = NewRelay(store.New(pool), func() bool { return first })
	leader := NewSampler(src)

	other := &fakeSources{now: time.Unix(1060, 0), rows: cluster.rows, guests: cluster.guests}
	src = other.sources()
	relay := NewRelay(store.New(pool), func() bool { return !first })
	src.Relay = relay
	follower := NewSampler(src)

	if err := leader.Publish(ctx); err != nil || cluster.calls["vm"] != 0 {
		t.Fatalf("with no console elsewhere the leader sampled %d times, %v", cluster.calls["vm"], err)
	}
	look := func() (Snapshot, error) {
		t.Helper()
		type answer struct {
			snap Snapshot
			err  error
		}
		got := make(chan answer, 1)
		go func() { s, err := follower.Fresh(ctx); got <- answer{s, err} }()
		for until := time.After(10 * time.Second); ; {
			select {
			case a := <-got:
				return a.snap, a.err
			case <-until:
				t.Fatal("no answer")
			case <-time.After(20 * time.Millisecond): // as its live-relay worker, woken
				if err := leader.Publish(ctx); err != nil {
					t.Fatal(err)
				}
				relay.Heard()
			}
		}
	}
	snap, err := look()
	if err != nil {
		t.Fatal(err)
	}
	mine, _ := leader.Fresh(ctx)
	want, _ := json.Marshal(mine)
	if got, _ := json.Marshal(snap); string(got) != string(want) || len(snap.Igloos) != 1 {
		t.Errorf("the console elsewhere shows\n%s\nthe leader has\n%s", got, want)
	}
	if other.calls["vm"] != 0 {
		t.Error("the server that does not lead asked Proxmox")
	}

	// What went wrong on the leader is told there too.
	cluster.now, cluster.failNext, other.now = cluster.now.Add(Every), true, other.now.Add(Every)
	if err := leader.Publish(ctx); err != nil {
		t.Fatal(err)
	}
	relay.Heard()
	if _, err := follower.Fresh(ctx); err == nil {
		t.Error("the leader's failure is not told")
	}

	// The leader is gone: this server samples for itself.
	first = false
	other.now = other.now.Add(Every)
	if _, err := follower.Fresh(ctx); err != nil || other.calls["vm"] != 1 {
		t.Errorf("after the takeover: %v, asked %d times", err, other.calls["vm"])
	}
}

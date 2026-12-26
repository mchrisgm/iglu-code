package igloos

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestHaltStopsAtOnceAndWaitsForTheEnd(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}, Details: map[string]any{"stop_id": "s1"}}

	hard := f.built(t, &dialled{})
	if did, err := f.Halt(ctx, hard.String(), HardStop, by); err != nil || !did {
		t.Fatalf("hard stop = %v %v", did, err)
	}
	if status, _ := f.statusOf(t, hard); status != "stopped" {
		t.Errorf("after a hard stop: %s", status)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, hard)); c.Status != "stopped" {
		t.Errorf("container %s", c.Status)
	}
	if did, err := f.Halt(ctx, hard.String(), HardStop, by); err != nil || did {
		t.Errorf("a stopped igloo has nothing to stop: %v %v", did, err)
	}
	var stopID string
	if err := f.pool.QueryRow(ctx, `SELECT details_json->>'stop_id' FROM audit_events WHERE action = 'igloo.hard_stop'`).Scan(&stopID); err != nil || stopID != "s1" {
		t.Errorf("the igloo's record names the stop: %q %v", stopID, err)
	}

}

func TestHaltSavesAndStops(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	saved := f.built(t, &dialled{})
	if did, err := f.Halt(ctx, saved.String(), SaveAndStop, by); err != nil || !did {
		t.Fatalf("save and stop = %v %v", did, err)
	}
	ig, _ := f.Get(ctx, saved.String())
	if ig.Status != "saved" || len(f.autosaves(t, ig)) != 1 {
		t.Errorf("after save and stop: %s, autosaves %v", ig.Status, f.autosaves(t, ig))
	}

}

func TestHaltCutsTheNetworkAndTheReconcilerKeepsItCut(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Internal = testNetwork.Internal
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	cut, _, r := f.running(t, generous)
	f.site(t, cut, "cut-site", "live", 40000, `null`) // a cut igloo opens no site ports either
	if did, err := f.Halt(ctx, cut.String(), NetworkCut, by); err != nil || !did {
		t.Fatalf("network cut = %v %v", did, err)
	}
	rules := func() []proxmox.Rule {
		got, err := f.fake.FirewallRules(ctx, proxmox.FakeNode, f.vmidOf(t, cut))
		if err != nil {
			t.Fatal(err)
		}
		for i := range got {
			got[i].Pos = 0
		}
		return got
	}
	if got := rules(); !reflect.DeepEqual(got, network.Cut(testNetwork, cut)) || got[0].Dport != "8081" {
		t.Errorf("cut firewall %+v", got)
	}
	if status, _ := f.statusOf(t, cut); status != "running" {
		t.Errorf("a cut igloo keeps running: %s", status)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rules(); len(got) != 1 {
		t.Errorf("the reconciler undid the cut: %+v", got)
	}
	f.exec(t, `UPDATE igloos SET network_cut_at = NULL WHERE id = $1`, cut)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rules(); len(got) != len(network.Baseline(testNetwork, cut))+1 {
		t.Errorf("once restored, the baseline and the site's port are back: %+v", got)
	}
}

func TestHaltWaitsForAnIglooBusyWithAnotherAction(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	haltWait = 10 * time.Millisecond
	t.Cleanup(func() { haltWait = 2 * time.Second })
	id := f.igloo(t, "busy", "saving", 20001, 0)
	f.container(t, 20001, "")
	go func() {
		time.Sleep(50 * time.Millisecond)
		_, _ = f.pool.Exec(ctx, `UPDATE igloos SET status = 'saved' WHERE id = $1`, id)
	}()
	if did, err := f.Halt(ctx, id.String(), HardStop, audit.Event{}); err != nil || did {
		t.Errorf("once saved there is nothing to stop: %v %v", did, err)
	}

	f.exec(t, `UPDATE igloos SET status = 'stopping' WHERE id = $1`, id)
	haltWait = time.Hour // so that the time is up while it waits, not in the middle of a query
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := f.Halt(short, id.String(), HardStop, audit.Event{}); err == nil || !strings.Contains(err.Error(), "stayed stopping") {
		t.Errorf("an igloo that never settles = %v", err)
	}
}

// An action that failed leaves its igloo in error with the container still up.
func TestHaltStopsTheRunningContainerOfAnIglooInError(t *testing.T) {
	for _, mode := range []string{HardStop, SaveAndStop} {
		ctx := context.Background()
		f := newFixture(t, 20000, 20099)
		by := audit.Event{Actor: audit.Actor{UserID: f.owner}, Details: map[string]any{"stop_id": "s1"}}
		id := f.built(t, &dialled{})
		f.exec(t, `UPDATE igloos SET status = 'error', error = 'the agent did not answer' WHERE id = $1`, id)

		if did, err := f.Halt(ctx, id.String(), mode, by); err != nil || !did {
			t.Fatalf("%s = %v %v", mode, did, err)
		}
		if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status != "stopped" {
			t.Errorf("%s: container %s", mode, c.Status)
		}
		if status, reason := f.statusOf(t, id); status != "error" || reason != "the agent did not answer" {
			t.Errorf("%s: %s %q, want the error kept", mode, status, reason)
		}
		var stopID string
		if err := f.pool.QueryRow(ctx, `SELECT details_json->>'stop_id' FROM audit_events WHERE action IN ('igloo.hard_stop', 'igloo.stop')`).Scan(&stopID); err != nil || stopID != "s1" {
			t.Errorf("%s: the igloo's record names the stop: %q %v", mode, stopID, err)
		}
		if did, err := f.Halt(ctx, id.String(), mode, by); err != nil || did {
			t.Errorf("%s: a stopped container has nothing to stop: %v %v", mode, did, err)
		}
	}
}

// Nothing is known of a container on a node that is offline, so a stop must not
// call it stopped.
func TestHaltFailsForAnIglooInErrorOnAnOfflineNode(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.fake.AddNode("pve2", 16, 64)
	id := f.igloo(t, "lost", "error", 20001, 0)
	f.container(t, 20001, "")
	f.exec(t, `UPDATE igloos SET node = 'pve2' WHERE id = $1`, id)
	halt := func() (bool, error) { return f.Halt(t.Context(), id.String(), HardStop, audit.Event{}) }
	if did, err := halt(); err != nil || did {
		t.Errorf("node online, container stopped: %v %v", did, err)
	}
	f.fake.SetNodeStatus("pve2", "offline")
	if did, err := halt(); err == nil || did || !strings.Contains(err.Error(), "pve2 is offline") {
		t.Errorf("node offline: %v %v, want a failure that names it", did, err)
	}
}

// A stop's list leaves out an igloo still being built, so the build worker
// asks about the freeze itself (spec §15.1).
func TestABuildStopsAtAFreeze(t *testing.T) {
	for name, after := range map[string]int{"frozen when claimed": 0, "frozen while it is built": 1} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, 20000, 20099)
			p := f.provisioning(t)
			id := f.queue(t, "next", "2026.12.1", size(1, 2048, 10, false))
			asked := 0
			f.Frozen = func(context.Context, pgtype.UUID, string) (string, error) {
				if asked++; asked > after {
					return "stop all", nil
				}
				return "", nil
			}
			if _, err := p.Next(ctx); err != nil {
				t.Fatal(err)
			}
			if status, reason := f.statusOf(t, id); status != "error" || reason != "Iglu is frozen: stop all" {
				t.Errorf("status %s (%s)", status, reason)
			}
			guests, err := f.fake.Resources(ctx, "vm")
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range guests {
				if g.VMID != 9000 && g.Status == "running" {
					t.Errorf("container %d runs", g.VMID)
				}
			}
		})
	}
}

package live

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestAReachLeavesOutBarredOwners(t *testing.T) {
	s := NewSampler(Sources{})
	s.snapshot = Snapshot{SampledAt: time.Now(), Igloos: []Igloo{{ID: "1", OwnerID: "pete"}, {ID: "2", OwnerID: "dave"}}}
	got, err := s.For(t.Context(), Reach{Everywhere: true, Barred: map[string]bool{"pete": true}})
	if err != nil || len(got.Igloos) != 1 || got.Igloos[0].OwnerID != "dave" {
		t.Errorf("igloos = %+v, %v", got.Igloos, err)
	}
}

func TestAFailedSampleIsNotAskedForAgainByEveryConsole(t *testing.T) {
	f := &fakeSources{now: time.Unix(1060, 0), failNext: true}
	s := NewSampler(f.sources())
	for range 3 {
		if _, err := s.Fresh(context.Background()); err == nil {
			t.Fatal("no error")
		}
	}
	if f.calls["vm"] != 1 {
		t.Fatalf("Proxmox was asked %d times", f.calls["vm"])
	}
	f.now, f.failNext = f.now.Add(Every), false
	if _, err := s.Fresh(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAnIdleSpellStartsTheHistoryAgain(t *testing.T) {
	id := uuid.New()
	f := &fakeSources{now: time.Unix(1060, 0), rows: []store.LiveIgloosRow{row(id, 101, "running")},
		guests: []proxmox.Resource{{VMID: 101, Node: "pve1", Status: "running", CPU: 0.25, NetIn: 1000}}}
	s := NewSampler(f.sources())
	if _, err := s.Fresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.now, f.denies, f.guests[0].NetIn = f.now.Add(time.Hour), 600, 5000
	snap, err := s.Fresh(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(snap.History[id.String()].CPU); n != 1 || snap.Header.EgressDeniesPerMinute != 0 || snap.Igloos[0].NetIn != nil {
		t.Fatalf("history %d, denies %v, in %v", n, snap.Header.EgressDeniesPerMinute, snap.Igloos[0].NetIn)
	}
}

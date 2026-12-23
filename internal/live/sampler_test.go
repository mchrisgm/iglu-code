package live

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/alerts"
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

func TestAlertsAreForThoseWhoReadThem(t *testing.T) {
	a, b := row(uuid.New(), 1, "running"), row(uuid.New(), 2, "running")
	src := (&fakeSources{now: time.Unix(100, 0), rows: []store.LiveIgloosRow{a, b}}).sources()
	src.Alerts = func(_ context.Context, v alerts.Viewer) (alerts.Unresolved, error) {
		return alerts.Unresolved{All: alerts.Counts{Low: 1, High: 2}, Igloos: map[string]alerts.Counts{b.ID.String(): {Low: 1, High: 1}}}, nil
	}
	s := NewSampler(src)
	ctx := context.Background()
	seen, err := s.For(ctx, Reach{Everywhere: true, Alerts: &alerts.Viewer{Everywhere: true}})
	if err != nil {
		t.Fatal(err)
	}
	if h := seen.Header.Alerts; h == nil || h.High != 2 || h.Low != 1 {
		t.Errorf("header = %+v", h)
	}
	if ig := seen.Igloos[1]; ig.Alerts != 2 || ig.AlertSeverity != "high" || seen.Igloos[0].Alerts != 0 {
		t.Errorf("igloos = %+v", seen.Igloos)
	}
	// The snapshot is everyone's: a console without alerts.read has none.
	if plain, err := s.For(ctx, Reach{Everywhere: true}); err != nil || plain.Header.Alerts != nil || plain.Igloos[1].Alerts != 0 {
		t.Errorf("without alerts.read = %+v, %v", plain, err)
	}
}

func TestAnIgloosGPUIsAskedForOnlyWhereThereIsOne(t *testing.T) {
	with, without := uuid.New(), uuid.New()
	f := &fakeSources{now: time.Unix(1060, 0), rows: []store.LiveIgloosRow{row(without, 0, "running")}}
	src, asked, busy := f.sources(), 0, 0.4
	src.GPUs = func(context.Context) (map[string]agentapi.GPU, error) {
		asked++
		return map[string]agentapi.GPU{with.String(): {Cards: 1, Use: &busy, Memory: 1, MemoryMax: 4}}, nil
	}
	s := NewSampler(src)
	if _, err := s.Sample(t.Context()); err != nil || asked != 0 {
		t.Fatalf("asked %d times without a GPU, %v", asked, err)
	}
	f.rows = append(f.rows, row(with, 0, "running"))
	f.rows[1].Gpus = 1
	snap, err := s.Sample(t.Context())
	if err != nil || snap.Igloos[0].GPU != nil || snap.Igloos[1].GPU == nil || *snap.Igloos[1].GPU != 0.4 || *snap.Igloos[1].GPUMemory != 0.25 {
		t.Errorf("igloos = %+v, %v", snap.Igloos, err)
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

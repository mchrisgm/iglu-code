package igloos

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// countingPVE counts the statistics reads that reach Proxmox.
type countingPVE struct {
	*proxmox.Fake
	reads int
}

func (c *countingPVE) RRDData(ctx context.Context, node string, vmid int, timeframe string) ([]proxmox.RRDPoint, error) {
	c.reads++
	return c.Fake.RRDData(ctx, node, vmid, timeframe)
}

func TestGraphsAreReadOnceAMinuteAndSavedIgloosShowStorageOnly(t *testing.T) {
	ctx := context.Background()
	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := fake.Wait(ctx, upid); err != nil {
		t.Fatal(err)
	}
	if err := fake.Configure(ctx, proxmox.FakeNode, 20001, url.Values{"cores": {"2"}, "memory": {"2048"}}); err != nil {
		t.Fatal(err)
	}
	pve := &countingPVE{Fake: fake}
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s := &Service{pve: pve, Now: func() time.Time { return now }}
	ig := Igloo{Status: "running", Node: proxmox.FakeNode, Vmid: pgtype.Int4{Int32: 20001, Valid: true}}

	for range 3 {
		g, err := s.Graphs(ctx, ig, "hour")
		if err != nil || g.StorageOnly || len(g.Points) != 60 || g.Points[0].MaxMem == nil {
			t.Fatalf("graphs = %+v, %v", g, err)
		}
	}
	if pve.reads != 1 {
		t.Errorf("%d reads within a minute, want 1", pve.reads)
	}
	if _, err := s.Graphs(ctx, ig, "day"); err != nil || pve.reads != 2 {
		t.Errorf("another timeframe is another read: %d reads, %v", pve.reads, err)
	}
	now = now.Add(time.Minute)
	if _, err := s.Graphs(ctx, ig, "hour"); err != nil || pve.reads != 3 {
		t.Errorf("after a minute the hour is read again: %d reads, %v", pve.reads, err)
	}

	ig.Status = "saved"
	g, err := s.Graphs(ctx, ig, "hour")
	if err != nil || !g.StorageOnly {
		t.Fatalf("saved = %+v, %v", g, err)
	}
	if p := g.Points[len(g.Points)-1]; p.Disk == nil || p.MaxDisk == nil || p.CPU != nil || p.Mem != nil || p.NetIn != nil {
		t.Errorf("a saved igloo shows more than storage: %+v", p)
	}

	for _, status := range []string{"queued", "creating", "archived"} {
		ig.Status = status
		if g, err := s.Graphs(ctx, ig, "hour"); err != nil || len(g.Points) != 0 || g.Points == nil {
			t.Errorf("%s: %+v, %v; want an empty list", status, g, err)
		}
	}
}

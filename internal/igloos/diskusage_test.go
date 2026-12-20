package igloos

import (
	"context"
	"testing"
	"time"
)

func TestDiskUsageIsMeasuredAtMostEveryTenMinutes(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	f.Now = func() time.Time { return now }
	ig, err := f.Get(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}

	usage, at, checked := f.DiskUsage(ctx, ig)
	if !checked || !at.Equal(now) || len(usage.Folders) != 1 || usage.Folders[0].Name != "notes" {
		t.Fatalf("usage = %+v at %v, checked %v", usage, at, checked)
	}
	d.down = true // a cached answer does not ask the agent
	now = now.Add(9 * time.Minute)
	if _, at, checked := f.DiskUsage(ctx, ig); !checked || !at.Equal(now.Add(-9*time.Minute)) {
		t.Errorf("within ten minutes: checked %v, measured %v", checked, at)
	}
	now = now.Add(time.Minute)
	if _, _, checked := f.DiskUsage(ctx, ig); checked {
		t.Error("after ten minutes the agent is asked again, and it is down")
	}

	ig.Status = "stopped"
	if _, _, checked := f.DiskUsage(ctx, ig); checked {
		t.Error("a stopped igloo was measured")
	}
}

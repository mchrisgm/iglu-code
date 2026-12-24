package capacity

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestTheSamplerRecordsNodesAndCommitmentAndFoldsOldMinutes(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Ann') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json) VALUES
		($1, 'busy-one', 'running', 'base', '1', '{"igloos.cores": 4, "igloos.memory_mb": 8192, "igloos.disk_gb": 20}'),
		($1, 'idle-one', 'stopped', 'base', '1', '{"igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 30}')`, owner); err != nil {
		t.Fatal(err)
	}
	// Two old minutes in one hour fold into one hourly sample with the highest values.
	old := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	for i, n := range []int{3, 5} {
		if _, err := pool.Exec(ctx, `INSERT INTO capacity_samples (at, cores, cores_committed, cores_used, memory_mb, memory_committed_mb,
			memory_used_mb, disk_gb, disk_committed_gb, disk_used_gb, running_igloos) VALUES ($1, 32, $2, 1, 1, 1, 1, 1, 1, 1, 1)`,
			old.Add(time.Duration(i)*time.Minute), n); err != nil {
			t.Fatal(err)
		}
	}

	now := old.Add(10 * 24 * time.Hour)
	if err := New(pool).Sample(ctx, proxmox.NewFake().Resources, "local-zfs", now); err != nil {
		t.Fatal(err)
	}
	nodes, err := store.New(pool).CapacityNodes(ctx)
	if err != nil || len(nodes) != 1 || nodes[0].Cores != 32 || nodes[0].MemoryMb != 128<<10 || nodes[0].StorageGb != 2048 || nodes[0].StorageUsedGb != 300 {
		t.Fatalf("nodes = %+v (%v)", nodes, err)
	}
	var committed, disk, running int
	if err := pool.QueryRow(ctx, `SELECT cores_committed, disk_committed_gb, running_igloos FROM capacity_samples WHERE NOT hourly AND at = $1`, now).
		Scan(&committed, &disk, &running); err != nil || committed != 4 || disk != 50 || running != 1 {
		t.Errorf("sample = %d cores, %d GB, %d running (%v); want 4, 50, 1", committed, disk, running, err)
	}
	var hours, folded int
	if err := pool.QueryRow(ctx, `SELECT count(*), max(cores_committed) FROM capacity_samples WHERE hourly`).Scan(&hours, &folded); err != nil || hours != 1 || folded != 5 {
		t.Errorf("hourly = %d rows, highest %d (%v); want 1, 5", hours, folded, err)
	}
	if err := New(pool).Sample(ctx, proxmox.NewFake().Resources, "local-zfs", old.Add(91*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM capacity_samples WHERE at < $1`, old.Add(time.Hour)).Scan(&hours); err != nil || hours != 0 {
		t.Errorf("samples older than 90 days = %d (%v)", hours, err)
	}
}

func TestAForecastWarnsWhenTheTrendReachesTheLimitWithinTwoWeeks(t *testing.T) {
	now := time.Date(2026, 6, 8, 0, 0, 0, 0, time.UTC)
	l := Limits{CPUOvercommit: 1, MemOvercommit: 1, DiskCeilingPct: 100}
	var points []Point
	// Cores go from 30% to 65% of the limit over a week, one point a day, so the
	// limit is 7 days away. Memory stays flat and disk falls.
	for d := 0; d <= 7; d++ {
		at := now.Add(time.Duration(d-7) * 24 * time.Hour)
		points = append(points, Point{At: pgtype.Timestamptz{Time: at, Valid: true}, Cores: 100, CoresCommitted: int32(30 + 5*d),
			MemoryMb: 100, MemoryCommittedMb: 50, DiskGb: 100, DiskCommittedGb: int64(60 - d)})
	}
	got := forecast(points, l, now)
	if len(got) != 1 || got[0].Resource != "cpu" || got[0].Days != 7 {
		t.Errorf("forecasts = %+v, want cpu in 7 days", got)
	}
	if got := forecast(points[:3], l, now); got != nil {
		t.Errorf("three points make a trend: %+v", got)
	}
}

// Somebody who creates or starts an igloo locks the nodes by name. Proxmox
// lists them in any order, and the sampler must not take them in that one.
func TestTheSamplerTakesTheNodesInTheOrderAdmissionDoes(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	read := func(_ context.Context, kind string) ([]proxmox.Resource, error) {
		if kind != "node" {
			return nil, nil
		}
		return []proxmox.Resource{{Node: "pve2", Status: "online"}, {Node: "pve1", Status: "online"}}, nil
	}
	now := time.Now()
	if err := New(pool).Sample(ctx, read, "local-zfs", now); err != nil {
		t.Fatal(err)
	}
	admission, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admission.Rollback(ctx) }()
	lock := func(node string) error {
		_, err := admission.Exec(ctx, "SELECT FROM capacity_nodes WHERE node = $1 FOR UPDATE", node)
		return err
	}
	if err := lock("pve1"); err != nil {
		t.Fatal(err)
	}
	sampled := make(chan error, 1)
	go func() { sampled <- New(pool).Sample(ctx, read, "local-zfs", now.Add(time.Minute)) }()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := lock("pve2"); err != nil {
		t.Errorf("admission, while the sampler waits for it: %v", err)
	}
	_ = admission.Rollback(ctx)
	if err := <-sampled; err != nil {
		t.Errorf("the sampler: %v", err)
	}
}

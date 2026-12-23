package quotas

import (
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestRatiosLeaveOutResourcesWithNoLimit(t *testing.T) {
	cores, none := 8, 0
	got := Ratios(Limits{RunningCores: &cores, GPUs: &none}, Usage{RunningCores: 6, RunningMemoryMB: 4096, GPUs: 1})
	if len(got) != 2 || got["running_cores"] != 0.75 || got["gpus"] != 1 {
		t.Errorf("ratios = %v", got)
	}
}

func TestAPoolKeptNinetyPercentFullForAnHourIsHot(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var group, owner string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	for stmt, args := range map[string][]any{
		`INSERT INTO group_quotas (group_id, running_cores, total_disk_gb) VALUES ($1, 10, 1000)`:                                                                     {group},
		`INSERT INTO igloos (owner_id, name, status, billing_group_id, settings_json) VALUES ($1, 'big', 'running', $2, '{"igloos.cores": 9, "igloos.disk_gb": 20}')`: {owner, group},
	} {
		if _, err := pool.Exec(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := New(pool)
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	hot := func(after time.Duration) []HotPool {
		t.Helper()
		if err := s.Sample(ctx, start.Add(after)); err != nil {
			t.Fatal(err)
		}
		got, err := s.Hot(ctx, start.Add(after), time.Hour, 0.9)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// Fifty minutes at 90% is not yet an hour.
	for m := 0; m <= 50; m += 5 {
		if got := hot(time.Duration(m) * time.Minute); len(got) != 0 {
			t.Fatalf("hot after %d minutes: %+v", m, got)
		}
	}
	got := hot(time.Hour)
	if len(got) != 1 || got[0].Group != group || got[0].GroupName != "Technology" || got[0].Resource != "running_cores" || got[0].Words != "cores" || got[0].Used != 0.9 || len(got[0].Shares) < 11 {
		t.Errorf("hot = %+v, want cores alone (disk is at 2%%)", got)
	}
	if got, err := s.Hot(ctx, start.Add(time.Hour), time.Hour, 0.95); err != nil || len(got) != 0 {
		t.Errorf("hot at 95%% = %+v, %v", got, err)
	}

	history, err := s.History(ctx, group, start)
	if err != nil || len(history) != 2 || history[0].RunningCores != 9 || history[0].TotalDiskGB != 20 {
		t.Errorf("history = %+v, %v", history, err)
	}
	// Samples older than 30 days go.
	if err := s.Sample(ctx, start.Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if history, err := s.History(ctx, group, start); err != nil || len(history) != 1 {
		t.Errorf("after 31 days, history = %+v, %v", history, err)
	}
}

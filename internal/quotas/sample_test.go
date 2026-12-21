package quotas

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/notify"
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

type told struct{ keys, users []string }

func (t *told) SendOnce(_ context.Context, key string, users []string, _ notify.Notice) (bool, error) {
	t.keys, t.users = append(t.keys, key), append(t.users, users...)
	return true, nil
}

func TestAPoolKeptNinetyPercentFullForAnHourTellsTheOwners(t *testing.T) {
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
		`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`:                                                                                                {group, owner},
		`INSERT INTO group_quotas (group_id, running_cores, total_disk_gb) VALUES ($1, 10, 1000)`:                                                                     {group},
		`INSERT INTO igloos (owner_id, name, status, billing_group_id, settings_json) VALUES ($1, 'big', 'running', $2, '{"igloos.cores": 9, "igloos.disk_gb": 20}')`: {owner, group},
	} {
		if _, err := pool.Exec(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := New(pool)
	start := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	n := &told{}
	// Fifty minutes at 90% is not yet an hour.
	for m := 0; m <= 50; m += 5 {
		if err := s.Sample(ctx, start.Add(time.Duration(m)*time.Minute), n); err != nil {
			t.Fatal(err)
		}
	}
	if len(n.keys) != 0 {
		t.Fatalf("told before an hour: %v", n.keys)
	}
	if err := s.Sample(ctx, start.Add(time.Hour), n); err != nil {
		t.Fatal(err)
	}
	if len(n.keys) != 1 || !strings.Contains(n.keys[0], "/running_cores:2026-12-21") || n.users[0] != owner {
		t.Errorf("told %v %v, want the owner once about cores (disk is at 2%%)", n.keys, n.users)
	}

	history, err := s.History(ctx, group, start)
	if err != nil || len(history) != 2 || history[0].RunningCores != 9 || history[0].TotalDiskGB != 20 {
		t.Errorf("history = %+v, %v", history, err)
	}
	// Samples older than 30 days go.
	if err := s.Sample(ctx, start.Add(31*24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	if history, err := s.History(ctx, group, start); err != nil || len(history) != 1 {
		t.Errorf("after 31 days, history = %+v, %v", history, err)
	}
}

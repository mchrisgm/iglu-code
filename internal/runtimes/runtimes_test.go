package runtimes

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestCompareOrdersVersionsByTheirNumbers(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"3.12.8", "3.12.10", -1},
		{"3.13", "3.12.10", 1},
		{"22", "22.0", -1},
		{"1.21.0", "1.21.0", 0},
		{"8.0.100-rc.1", "8.0.100", 1},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestPublishingAndBlockingAVersion(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var admin string
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Ada Admin') RETURNING id::text").Scan(&admin); err != nil {
		t.Fatal(err)
	}
	q := store.New(pool)
	for _, r := range []store.UpsertRuntimeParams{{Lang: "node", Version: "22.11.0"}, {Lang: "python", Version: "3.12.10"}, {Lang: "python", Version: "3.12.8"}, {Lang: "ruff", Version: "0.8.0"}} {
		if err := q.UpsertRuntime(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	s := New(pool)
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, r := range all {
		order = append(order, r.Lang+" "+r.Version)
	}
	if want := []string{"python 3.12.10", "python 3.12.8", "node 22.11.0", "ruff 0.8.0"}; !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}

	if c, err := s.SetStatus(ctx, "python", "3.12.10", "current", admin); err != nil || c.Was != "supported" || !c.Published || c.Rollout {
		t.Errorf("publish = %+v, %v", c, err)
	}
	if c, err := s.SetStatus(ctx, "python", "3.12.10", "supported", admin); err != nil || c.Published {
		t.Errorf("a published version is not published again: %+v, %v", c, err)
	}
	if c, err := s.SetStatus(ctx, "python", "3.12.8", "blocked", admin); err != nil || c.Published {
		t.Errorf("block = %+v, %v", c, err)
	}
	all, _ = s.List(ctx)
	if !all[0].PublishedAt.Valid || all[0].PublishedBy.String() != admin || !all[1].BlockedAt.Valid || all[1].PublishedAt.Valid {
		t.Errorf("after: %+v %+v", all[0], all[1])
	}
	var no *Refusal
	if _, err := s.SetStatus(ctx, "python", "2.7", "current", admin); !errors.As(err, &no) || no.Code != "not_found" {
		t.Errorf("a missing version: %v", err)
	}
	if _, err := s.SetStatus(ctx, "python", "3.12.8", "retired", admin); !errors.As(err, &no) || no.Code != "invalid" {
		t.Errorf("a bad status: %v", err)
	}

	// A newer patch of a line with a published patch starts a rollout, and ends the older one.
	for _, v := range []string{"3.12.11", "3.12.12"} {
		if err := q.UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "python", Version: v}); err != nil {
			t.Fatal(err)
		}
		if c, err := s.SetStatus(ctx, "python", v, "current", admin); err != nil || !c.Rollout {
			t.Errorf("publish %s = %+v, %v", v, c, err)
		}
	}
	var active []string
	rows, _ := pool.Query(ctx, "SELECT version FROM runtime_rollouts WHERE completed_at IS NULL")
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		active = append(active, v)
	}
	if !slices.Equal(active, []string{"3.12.12"}) {
		t.Errorf("active rollouts %v", active)
	}
	if Kind("python") != "language" || Kind("uv") != "tool" {
		t.Error("Kind")
	}
}

// Change approval tries a change in a transaction and rolls it back, so
// SetStatus must follow the transaction in the context.
func TestSetStatusFollowsACallersTransaction(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := store.New(pool).UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "python", Version: "3.12.8"}); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	was, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetStatus(store.WithTx(ctx, tx), "python", "3.12.8", "blocked", ""); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	now, err := s.List(ctx)
	if err != nil || now[0].Status != was[0].Status {
		t.Errorf("status after a rolled-back change: %q, was %q (%v)", now[0].Status, was[0].Status, err)
	}
}

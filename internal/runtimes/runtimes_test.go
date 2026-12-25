package runtimes

import (
	"context"
	"errors"
	"slices"
	"strings"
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

// A Windows build comes beside the Linux one, and is approved by itself.
func TestAWindowsBuildIsPublishedByItself(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	q, s := store.New(pool), New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	sum := func(c string) string { return strings.Repeat(c, 64) }
	windows := func(version, c string) int64 {
		t.Helper()
		n, err := q.ImportWindowsRuntime(ctx, store.ImportWindowsRuntimeParams{Lang: "python", Version: version, Sha256: sum(c)})
		must(err)
		return n
	}
	offered := func(windows bool) (out string) {
		t.Helper()
		all, err := s.Installable(ctx, windows)
		must(err)
		for _, r := range all {
			out += r.Version + ":" + r.Sha256[:1] + " "
		}
		return out
	}
	publish := func(version string) Change {
		t.Helper()
		c, err := s.SetStatus(ctx, "python", version, "current", "")
		must(err)
		return c
	}
	must(q.UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "python", Version: "3.12.7", ArtifactRef: sum("a"), Sha256: sum("a"), Notes: "from Linux"}))
	must(q.UpsertRuntime(ctx, store.UpsertRuntimeParams{Lang: "python", Version: "3.12.8", ArtifactRef: sum("b"), Sha256: sum("b")}))
	publish("3.12.7")
	if c := publish("3.12.8"); !c.Published || !c.Rollout {
		t.Errorf("the patch: %+v", c)
	}
	windows("3.12.8", "c")
	windows("3.13.1", "d")
	if l, w := offered(false), offered(true); l != "3.12.7:a 3.12.8:b " || w != "" {
		t.Errorf("before its approval, Linux igloos get %q and Windows igloos %q", l, w)
	}
	if at, _ := s.Artifact(ctx, "/store", sum("c")); at != "" {
		t.Error("a build is served before its approval")
	}

	_, err = pool.Exec(ctx, "UPDATE runtime_rollouts SET stage = 100, completed_at = now()")
	must(err)
	if c := publish("3.12.8"); !c.Published || !c.Rollout || c.Was != "current" {
		t.Errorf("the build for Windows: %+v", c)
	}
	var stage int
	must(pool.QueryRow(ctx, "SELECT stage FROM runtime_rollouts WHERE completed_at IS NULL").Scan(&stage))
	if stage != 5 {
		t.Errorf("Windows igloos get the patch at %d%%", stage)
	}
	if c := publish("3.12.8"); c.Published {
		t.Errorf("published once more: %+v", c)
	}
	publish("3.13.1") // for Windows igloos only
	if l, w := offered(false), offered(true); l != "3.12.7:a 3.12.8:b " || w != "3.12.8:c 3.13.1:d " {
		t.Errorf("Linux igloos get %q and Windows igloos %q", l, w)
	}
	for _, c := range []string{"b", "c", "d"} {
		if at, err := s.Artifact(ctx, "/store", sum(c)); err != nil || at != "/store/"+sum(c) {
			t.Errorf("%s is served as %q, %v", c, at, err)
		}
	}
	if windows("3.12.8", "e") != 0 {
		t.Error("a published build was replaced")
	}
	all, err := s.List(ctx)
	must(err)
	if r := all[len(all)-1]; r.Version != "3.12.7" || r.Notes != "from Linux" || windows("3.12.7", "f") != 1 {
		t.Errorf("%+v", r)
	}
	if all, _ = s.List(ctx); all[len(all)-1].Notes != "from Linux" {
		t.Error("the import for Windows took the version's notes")
	}
}

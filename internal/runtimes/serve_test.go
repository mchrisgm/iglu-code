package runtimes

import (
	"context"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestOnlyPublishedUnblockedArtifactsAreServed(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	sum := func(c string) string { return strings.Repeat(c, 64) }
	if _, err := pool.Exec(ctx, `INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, published_at) VALUES
		('python', '3.12.8', 'current', $1, $1, now()), ('python', '3.12.7', 'blocked', $2, $2, now()),
		('python', '3.14.0', 'supported', $3, $3, NULL), ('node', '1', 'current', '../x', $4, now())`, sum("a"), sum("b"), sum("c"), sum("d")); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	for sha, want := range map[string]string{sum("a"): "/store/" + sum("a"), sum("b"): "", sum("c"): "", sum("d"): "", "../etc": "", sum("e"): ""} {
		if got, err := s.Artifact(ctx, "/store", sha); err != nil || got != want {
			t.Errorf("%s: %q, %v, want %q", sha, got, err, want)
		}
	}
	if got, _ := s.Artifact(ctx, "", sum("a")); got != "" {
		t.Errorf("no store folder: %q", got)
	}
}

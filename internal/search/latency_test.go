package search_test

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/search"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// Spec §29.2: under 150 ms at the 95th percentile for 100,000 indexed
// objects. Opt-in, as timings on a busy CI runner say little:
//
//	IGLU_SEARCH_PERF=1 go test ./internal/search -run Latency -v
func TestSearchLatencyAt100000Objects(t *testing.T) {
	if os.Getenv("IGLU_SEARCH_PERF") == "" {
		t.Skip("set IGLU_SEARCH_PERF=1 to time search on 100,000 objects")
	}
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	const me = "00000000-0000-4000-8000-000000000001"
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, display_name) VALUES ($1, 'Load Test')`, me); err != nil {
		t.Fatal(err)
	}
	// A tenth are the caller's own, so filtering and ranking both work.
	if _, err := pool.Exec(ctx, `SELECT search_put(
			(ARRAY['igloo', 'project', 'site', 'data_source', 'person', 'group', 'policy'])[1 + n % 7], gen_random_uuid()::text,
			CASE WHEN n % 10 = 0 THEN $1::uuid END, NULL, NULL,
			(ARRAY['risk', 'pricing', 'margin', 'trade', 'curve'])[1 + n % 5] || ' model ' || n, 'synthetic', 'load test')
		FROM generate_series(1, 100000) n`, me); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ANALYZE search_index`); err != nil {
		t.Fatal(err)
	}
	s := search.New(pool)
	admin := search.Access{UserID: me, Reach: map[string]search.Reach{search.Group: {All: true}, search.Policy: {All: true}, search.Person: {All: true}}}
	// Common words, a narrow one, and a misspelling that takes the trigram path.
	queries := []string{"r", "risk", "pricing model", "margin 4242", "tradr modle"}
	var took []time.Duration
	for i := range 100 {
		for _, a := range []search.Access{{UserID: me}, admin} {
			start := time.Now()
			if _, err := s.Find(ctx, a, queries[i%len(queries)], "", 5); err != nil {
				t.Fatal(err)
			}
			took = append(took, time.Since(start))
		}
	}
	slices.Sort(took)
	p95 := took[len(took)*95/100]
	t.Logf("p50 %s, p95 %s, max %s", took[len(took)/2], p95, took[len(took)-1])
	if p95 > 150*time.Millisecond {
		t.Errorf("p95 = %s, over 150 ms", p95)
	}
}

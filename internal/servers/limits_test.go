package servers

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestALimitIsCountedByAllServersTogether(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 40 { // each as from another server: none keeps a count
		wg.Go(func() {
			ok, _, err := Allow(ctx, pool, "login:198.51.100.9", 20)
			if err != nil {
				t.Error(err)
			}
			if ok {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if n := allowed.Load(); n != 20 {
		t.Errorf("%d of a burst of 40 were let through, want 20", n)
	}
	if ok, retry, _ := Allow(ctx, pool, "login:198.51.100.9", 20); ok || retry <= 0 || retry > 3*time.Second {
		t.Errorf("the next = %v, retry in %v; want refused for up to 3 s", ok, retry)
	}
	if ok, _, _ := Allow(ctx, pool, "login:198.51.100.10", 20); !ok {
		t.Error("another client was limited by the first one's requests")
	}

	// It refills evenly, to a whole burst at most.
	for _, c := range []struct {
		wait string
		want int
	}{{"6 seconds", 2}, {"1 hour", 20}} {
		if _, err := pool.Exec(ctx, "UPDATE rate_limits SET at = at - $1::interval, tokens = 0 WHERE key LIKE '%.9'", c.wait); err != nil {
			t.Fatal(err)
		}
		n := 0
		for ok := true; ok && n < 50; {
			if ok, _, _ = Allow(ctx, pool, "login:198.51.100.9", 20); ok {
				n++
			}
		}
		if n != c.want {
			t.Errorf("%d let through after %s, want %d", n, c.wait, c.want)
		}
	}

	if _, err := pool.Exec(ctx, "UPDATE rate_limits SET at = now() - interval '2 minutes' WHERE key LIKE '%.9'"); err != nil {
		t.Fatal(err)
	}
	if err := New(pool, "1").ForgetLimits(ctx); err != nil {
		t.Fatal(err)
	}
	var left string
	if err := pool.QueryRow(ctx, "SELECT string_agg(key, ' ') FROM rate_limits").Scan(&left); err != nil || left != "login:198.51.100.10" {
		t.Errorf("keys kept = %q, %v", left, err)
	}
}

package main

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// Spec §15.3, §24.4: a change is acted on at once on every server.
func TestWhatChangesWakesWhatActsOnIt(t *testing.T) {
	for what, want := range map[string]string{
		"sites": "reconciler", "site_names": "reconciler", "sessions": "reconciler access", "": "reconciler access",
		"worker:setup": "setup", "live_relay": "",
	} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			monitor := workers.New()
			ran := make(chan string, 10)
			for _, name := range []string{"reconciler", "setup"} {
				go monitor.Every(ctx, name, time.Hour, nil, func(context.Context) error { ran <- name; return nil })
			}
			_, _ = <-ran, <-ran // the first pass is its own
			var access workers.Bell
			heard := access.Heard()
			onChange(monitor, live.NewRelay(nil, nil), hosting.New(nil, nil), &access)(what)
			synctest.Wait()
			got := ""
			if len(ran) > 0 {
				got = <-ran
			}
			select {
			case <-heard:
				got += " access"
			default:
			}
			if got != want {
				t.Errorf("%q: %q acted, want %q", what, got, want)
			}
		})
	}
}

func TestABurstOfChangesIsCheckedOnceAndNoneIsMissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var bell workers.Bell
		var checks atomic.Int32
		go onSettled(ctx, &bell, func() {
			if checks.Add(1) == 1 {
				bell.Ring() // a change while it looks
			}
		})
		synctest.Wait()
		for range 100 {
			bell.Ring()
			time.Sleep(time.Millisecond)
		}
		time.Sleep(settle)
		synctest.Wait()
		if checks.Load() != 1 {
			t.Errorf("a burst was checked %d times", checks.Load())
		}
		time.Sleep(settle)
		synctest.Wait()
		if checks.Load() != 2 {
			t.Errorf("a change during the check was missed: %d checks", checks.Load())
		}
	})
}

// Spec §15.3, §24.6: a site's page shows its requests whichever server they
// went through.
func TestASitesRequestsComeFromEveryServer(t *testing.T) {
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	many := true
	here, there := platformlog.New(10), platformlog.New(10)
	for _, r := range []*platformlog.Ring{here, there} {
		r.Share(pool, "edge", func() bool { return many })
	}
	site := store.Site{ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, Name: "myapp"}
	other := store.Site{ID: pgtype.UUID{Bytes: uuid.New(), Valid: true}, Name: "other"}
	want := hosting.Request{Method: "GET", Path: "/a?", Status: 200, Ms: 12, Viewer: "bob", Bytes: 345}
	log := hosting.RequestLog(api.NewLogger(there), 100)
	log(site, want)
	log(other, hosting.Request{Method: "GET", Path: "/b", Status: 200})
	if err := there.ShareLines(t.Context()); err != nil {
		t.Fatal(err)
	}
	read := siteRequests(here, func() bool { return many })
	got, everyones, err := read(t.Context(), site.ID, 5)
	if err != nil || !everyones || len(got) != 1 || got[0].At.IsZero() {
		t.Fatalf("requests = %+v, %v, %v", got, everyones, err)
	}
	if got[0].At = (time.Time{}); got[0] != want {
		t.Errorf("request = %+v, want %+v", got[0], want)
	}
	many = false
	if _, everyones, _ = read(t.Context(), site.ID, 5); everyones {
		t.Error("alone, a server has its requests in memory")
	}
}

package servers

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// join starts a server on pool and returns it with what stops it.
func join(t *testing.T, pool *pgxpool.Pool, host string, lease time.Duration) (*Server, func()) {
	t.Helper()
	s := New(pool, "1.0.0")
	s.Host, s.every, s.lease = host, 20*time.Millisecond, lease
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return s, stop
}

func leads(s *Server) bool { term, _ := s.Term(); return term != nil }

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

func TestOneServerLeadsAndAnotherTakesOver(t *testing.T) {
	pool := newPool(t)
	a, stopA := join(t, pool, "a", Lease)
	eventually(t, "a leads", func() bool { return leads(a) })
	term, changed := a.Term()
	b, _ := join(t, pool, "b", Lease)
	eventually(t, "both know each other", func() bool { return len(a.Known()) == 2 && len(b.Known()) == 2 })
	if leads(b) {
		t.Fatal("two servers lead")
	}
	list, err := b.List(t.Context())
	if err != nil || len(list) != 2 || list[0].Host != "a" || !list[0].Leads || list[0].Here || list[1].Leads || !list[1].Here || list[1].Version != "1.0.0" {
		t.Fatalf("b lists %+v, %v", list, err)
	}

	stopA()
	if term.Err() == nil {
		t.Error("a's work goes on after it stopped leading")
	}
	select {
	case <-changed:
	default:
		t.Error("nobody heard that a no longer leads")
	}
	eventually(t, "b leads", func() bool { return leads(b) })
	eventually(t, "a is off the list", func() bool { return len(b.Known()) == 1 })
}

// A leader whose session ends, as when the database fails over, stops at once.
func TestALeaderWithoutItsSessionStops(t *testing.T) {
	pool := newPool(t)
	a, _ := join(t, pool, "a", Lease)
	eventually(t, "a leads", func() bool { return leads(a) })
	term, _ := a.Term()
	var ended int
	if err := pool.QueryRow(t.Context(), `SELECT count(pg_terminate_backend(pid)) FROM pg_locks
		WHERE locktype = 'advisory' AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&ended); err != nil || ended != 1 {
		t.Fatalf("ended %d sessions: %v", ended, err)
	}
	eventually(t, "a's term ends", func() bool { return term.Err() != nil })
	eventually(t, "a leads again", func() bool { return leads(a) })
}

// Postgres takes the lead from a server that hangs, once its lease is over.
func TestASilentLeaderLosesItsLease(t *testing.T) {
	pool := newPool(t)
	hung := New(pool, "1.0.0")
	hung.lease = 200 * time.Millisecond
	if got, err := hung.hold(t.Context()); !got || err != nil {
		t.Fatalf("hold = %v, %v", got, err)
	}
	hung.lead(t.Context(), true)
	b, _ := join(t, pool, "b", Lease)
	time.Sleep(50 * time.Millisecond)
	if leads(b) {
		t.Fatal("b leads within the other's lease")
	}
	eventually(t, "b leads", func() bool { return leads(b) })
	if got, err := hung.hold(t.Context()); got || err == nil {
		t.Errorf("the hung server still holds the lead: %v, %v", got, err)
	}
}

func TestAReportReachesTheOthers(t *testing.T) {
	pool := newPool(t)
	a := New(pool, "1.0.0")
	a.Report = func() Report {
		return Report{Workers: []workers.Worker{{Name: "drain", Error: "no room"}, {Name: "egress", Error: "its own"}}, OpenData: map[string]map[string]int{"igloo-1": {"prices": 2}, "igloo-2": {"news": 5}}, Denied: 7}
	}
	if err := a.beat(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	b := New(pool, "1.0.0")
	if err := b.beat(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if known := b.Known(); len(known) != 2 || known[0].Report.Workers[0].Error != "no room" {
		t.Errorf("b knows %+v", known)
	}
	// What the leader does is as the leader says, the rest as b does.
	own := b.Workers([]workers.Worker{{Name: "drain", Standby: true}, {Name: "egress"}, {Name: "only-here", Standby: true}})
	if own[0].Error != "no room" || own[0].Standby || own[1].Error != "" || !own[2].Standby {
		t.Errorf("b's workers are %+v", own)
	}
	if open := b.OpenData(map[string]map[string]int{"igloo-1": {"prices": 1, "news": 1}}, "igloo-1"); len(open) != 2 || open["prices"] != 3 || open["news"] != 1 {
		t.Errorf("open connections are %v", open)
	}
	if o := b.Others(); len(o) != 1 || o[0].Denied != 7 {
		t.Errorf("the others report %+v", o)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE server_instances SET seen_at = now() - interval '20 seconds' WHERE host = $1 AND leads`, a.Host); err != nil {
		t.Fatal(err)
	}
	if err := b.beat(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if known := b.Known(); len(known) != 1 {
		t.Errorf("a silent server still counts: %+v", known)
	}
	if list, _ := b.List(t.Context()); len(list) != 2 || !list[0].Lost || list[0].Leads {
		t.Errorf("the lost server is listed as %+v", list)
	}
}

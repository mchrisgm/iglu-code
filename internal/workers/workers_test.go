package workers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAWorkerIsAliveWhileItBeatsAndKeepsItsLastGoodRun(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	m := New()
	m.Now = func() time.Time { return now }
	m.Register("reminders")
	if err := m.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "reminders") {
		t.Fatalf("never beat = %v", err)
	}
	m.Beat("reminders", nil)
	now = now.Add(time.Minute)
	m.Beat("reminders", errors.New("database gone"))
	if err := m.Check(context.Background()); err != nil {
		t.Fatalf("beating = %v", err)
	}
	got := m.List()
	if len(got) != 1 || !got[0].OkAt.Equal(now.Add(-time.Minute)) || !got[0].BeatAt.Equal(now) || got[0].Error != "database gone" {
		t.Fatalf("list = %+v", got)
	}
	now = now.Add(Silence + time.Second)
	if err := m.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "reminders") {
		t.Fatalf("silent = %v", err)
	}

	// A listener is alive while it is up, however long it waits.
	m.Up("entitlements", true)
	now = now.Add(time.Hour)
	m.Beat("reminders", nil)
	if err := m.Check(context.Background()); err != nil {
		t.Fatalf("listening = %v", err)
	}
	m.Up("entitlements", false)
	if err := m.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "entitlements") {
		t.Fatalf("listener down = %v", err)
	}
}

func TestEveryRunsThePassAndBeatsWhileItWaits(t *testing.T) {
	m := New()
	ctx, cancel := context.WithCancel(context.Background())
	passes := make(chan struct{}, 10)
	wake := make(chan struct{}, 1)
	done := make(chan struct{})
	m.tick = time.Millisecond
	go func() {
		defer close(done)
		m.Every(ctx, "reconciler", time.Hour, wake, func(context.Context) error { passes <- struct{}{}; return nil })
	}()
	<-passes // the first pass runs at once
	wake <- struct{}{}
	<-passes // and again when woken
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
	// It beat while waiting after its last pass.
	if w := m.List(); len(w) != 1 || w[0].OkAt.IsZero() || !w[0].BeatAt.After(w[0].OkAt) {
		t.Errorf("list = %+v", w)
	}
}

func TestWorkerState(t *testing.T) {
	now := time.Unix(1000, 0)
	for _, c := range []struct {
		w    Worker
		want string
	}{
		{Worker{BeatAt: now}, "ok"},
		{Worker{BeatAt: now, Error: "boom"}, "failing"},
		{Worker{BeatAt: now.Add(-Silence - time.Second)}, "silent"},
		{Worker{Listening: true, Connected: true, Error: "boom"}, "failing"},
		{Worker{Listening: true}, "silent"},
	} {
		if got := c.w.State(now); got != c.want {
			t.Errorf("%+v: state %q, want %q", c.w, got, c.want)
		}
	}
}

// A pass is slow when what it asks is: the worker is alive, until the pass
// has taken so long that it must be stuck.
func TestAWorkerBeatsDuringALongPassButNotForEver(t *testing.T) {
	m := New()
	m.tick, m.passLimit = time.Millisecond, 200*time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		m.Every(ctx, "reconciler", time.Hour, nil, func(ctx context.Context) error { close(started); <-ctx.Done(); return nil })
	}()
	<-started
	time.Sleep(50 * time.Millisecond)
	if w := m.List(); w[0].BeatAt.IsZero() {
		t.Error("no beat during the pass")
	}
	time.Sleep(300 * time.Millisecond)
	last := m.List()[0].BeatAt
	time.Sleep(50 * time.Millisecond)
	if !m.List()[0].BeatAt.Equal(last) {
		t.Error("a stuck pass still beats")
	}
	cancel()
	<-done
}

type fakeLeader struct {
	mu      sync.Mutex
	term    context.Context
	end     context.CancelFunc
	changed chan struct{}
	woken   chan string
}

func (f *fakeLeader) Wake(_ context.Context, name string) { f.woken <- name }

func (f *fakeLeader) Term() (context.Context, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.term, f.changed
}

func (f *fakeLeader) lead(ctx context.Context, leads bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if leads {
		f.term, f.end = context.WithCancel(ctx)
	} else {
		f.term = nil
		f.end()
	}
	close(f.changed)
	f.changed = make(chan struct{})
}

// Work that is done once waits until its server leads, starts at once then,
// and stops in the middle when it no longer does.
func TestWorkOnTheLeaderFollowsTheLead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	leader := &fakeLeader{changed: make(chan struct{})}
	m := New()
	m.Leader = leader
	started, ended, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		m.OnLeader(ctx, "drain", time.Hour, nil, func(ctx context.Context) error {
			started <- struct{}{}
			<-ctx.Done()
			ended <- struct{}{}
			return ctx.Err()
		})
	}()
	state := func(want string) {
		t.Helper()
		for until := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			if w := m.List(); len(w) == 1 && w[0].State(time.Now()) == want && w[0].Error == "" {
				return
			} else if time.Now().After(until) {
				t.Fatalf("the worker is %+v, want %s", w, want)
			}
		}
	}
	state("standby")
	if err := m.Check(ctx); err != nil {
		t.Errorf("a server that stands by is not ready: %v", err)
	}
	for range 2 {
		leader.lead(ctx, true)
		<-started
		state("ok")
		leader.lead(ctx, false)
		<-ended
		state("standby")
	}
	cancel()
	<-done
}

// A change made on a server that stands by wakes the work where it is done.
func TestAWakeReachesTheServerThatLeads(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	leader := &fakeLeader{changed: make(chan struct{}), woken: make(chan string, 1)}
	m := New()
	m.Leader = leader
	ran, wake, done := make(chan struct{}, 10), make(chan struct{}, 1), make(chan struct{})
	go func() {
		defer close(done)
		m.OnLeader(ctx, "drain", time.Hour, wake, func(context.Context) error { ran <- struct{}{}; return nil })
	}()
	wake <- struct{}{}
	if name := <-leader.woken; name != "drain" {
		t.Errorf("the leader was asked to run %q", name)
	}
	if len(ran) != 0 {
		t.Error("the work was done on the server that stands by")
	}
	leader.lead(ctx, true)
	<-ran           // at once
	m.Wake("drain") // as another server's wake arrives here
	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Error("another server's wake did not run the pass")
	}
	cancel()
	<-done
}

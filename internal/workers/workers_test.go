package workers

import (
	"context"
	"errors"
	"strings"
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

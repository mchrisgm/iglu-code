// Package workers keeps the heartbeats of Iglu's background workers, for
// /readyz and the System status page (spec §19.1).
package workers

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// Silence is how long a worker may go without a beat before /readyz fails
// (spec §19.1: a heartbeat within 2 minutes).
const Silence = 2 * time.Minute

// Worker is what is known of one background worker in this process.
type Worker struct {
	Name string
	// BeatAt is when it last showed it was alive; OkAt when a pass last
	// succeeded. Zero when never.
	BeatAt, OkAt time.Time
	// Error is the last pass's failure, empty after a success.
	Error string
	// Listening is set for a worker that waits on a connection rather than
	// a clock: it is alive while Connected.
	Listening, Connected bool
	// Standby is set while another Iglu server does this one's work.
	Standby bool
}

// Leader says whether this server does the work that is done once (spec
// §15.3): Term returns a context that lasts while it does, or nil, and a
// channel that closes when that changes.
type Leader interface {
	Term() (term context.Context, changed <-chan struct{})
	// Wake has the server that leads run the worker called name now.
	Wake(ctx context.Context, name string)
}

// Monitor holds the heartbeats of this process's workers. A nil Monitor
// records nothing.
type Monitor struct {
	Now func() time.Time
	// Leader decides where OnLeader's passes run; nil runs them all here.
	Leader Leader

	tick time.Duration // how often a worker beats while it waits or works
	// passLimit is how long a pass may take before Every stops beating for it.
	passLimit time.Duration

	mu      sync.Mutex
	workers map[string]*Worker
	woken   map[string]chan struct{}
}

// New returns a monitor with no workers.
func New() *Monitor {
	return &Monitor{Now: time.Now, tick: time.Minute, passLimit: 15 * time.Minute, workers: map[string]*Worker{}, woken: map[string]chan struct{}{}}
}

// Register names a worker before it first beats, so a worker that never
// starts fails the check.
func (m *Monitor) Register(name string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.worker(name)
}

func (m *Monitor) worker(name string) *Worker {
	w := m.workers[name]
	if w == nil {
		w = &Worker{Name: name}
		m.workers[name] = w
	}
	return w
}

// Beat records that the worker is alive and how its last pass went.
func (m *Monitor) Beat(name string, err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w, now := m.worker(name), m.Now()
	w.BeatAt = now
	if err != nil {
		w.Error = err.Error()
		return
	}
	w.OkAt, w.Error = now, ""
}

// alive records a beat without a pass.
func (m *Monitor) alive(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.worker(name).BeatAt = m.Now()
}

// Up records whether a listening worker is connected; while it is, it is
// alive without beating.
func (m *Monitor) Up(name string, up bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w, now := m.worker(name), m.Now()
	w.Listening, w.Connected, w.BeatAt = true, up, now
	if up {
		w.OkAt, w.Error = now, ""
	} else {
		w.Error = "not connected"
	}
}

// Check fails naming every worker that has not beaten within Silence, or
// whose listener is down. It is a readiness check (spec §19.1).
func (m *Monitor) Check(context.Context) error {
	var silent []string
	now := m.Now()
	for _, w := range m.List() {
		if w.State(now) == "silent" {
			silent = append(silent, w.Name)
		}
	}
	if len(silent) > 0 {
		return fmt.Errorf("no heartbeat from %s", strings.Join(silent, ", "))
	}
	return nil
}

// State is the worker's health dot (spec §19.5): silent when it has not
// beaten within Silence or its listener is down, standby while another server
// does its work, failing when its last pass failed, otherwise ok.
func (w Worker) State(now time.Time) string {
	switch {
	case w.Listening && !w.Connected || !w.Listening && now.Sub(w.BeatAt) > Silence:
		return "silent"
	case w.Standby:
		return "standby"
	case w.Error != "":
		return "failing"
	}
	return "ok"
}

// List returns the workers by name.
func (m *Monitor) List() []Worker {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Worker, 0, len(m.workers))
	for _, w := range m.workers {
		out = append(out, *w)
	}
	slices.SortFunc(out, func(a, b Worker) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Wake has the worker called name run its pass now, on this server.
func (m *Monitor) Wake(name string) {
	select {
	case m.wokenBy(name) <- struct{}{}:
	default: // it is about to anyway
	}
}

func (m *Monitor) wokenBy(name string) chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.woken[name] == nil {
		m.woken[name] = make(chan struct{}, 1)
	}
	return m.woken[name]
}

// Every runs pass at once, then every interval or when woken, until ctx
// ends, beating at least every minute. A failed pass is logged and tried
// again at the next turn.
func (m *Monitor) Every(ctx context.Context, name string, interval time.Duration, wake <-chan struct{}, pass func(context.Context) error) {
	m.Register(name)
	for {
		err := m.run(ctx, name, pass)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "a background worker's pass failed; it will try again", "event", "worker.pass_failed", "worker", name, "error", err.Error())
		}
		m.Beat(name, err)
		if !m.wait(ctx, name, interval, wake) {
			return
		}
	}
}

// OnLeader is Every for work that must be done once, however many servers
// share the database: pass runs only while this one leads, at once when that
// begins, and its context ends with it. Until then the worker stands by, and
// what would wake it here wakes it there.
func (m *Monitor) OnLeader(ctx context.Context, name string, interval time.Duration, wake <-chan struct{}, pass func(context.Context) error) {
	if m.Leader == nil {
		m.Every(ctx, name, interval, wake, pass)
		return
	}
	for ctx.Err() == nil {
		term, changed := m.Leader.Term()
		m.stand(name, term == nil)
		if term != nil {
			m.Every(term, name, interval, wake, pass)
			continue
		}
		select {
		case <-ctx.Done():
		case <-changed:
		case <-wake:
			m.Leader.Wake(ctx, name)
		case <-time.After(m.tick):
		}
	}
}

// stand records a beat of a worker that stands by, or no longer does.
func (m *Monitor) stand(name string, by bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.worker(name)
	w.BeatAt, w.Standby = m.Now(), by
	if by {
		w.Error = "" // what failed here is the leader's to do now
	}
}

// run is one pass, beating while it takes its time: some passes wait for
// moves, backups or slow igloos, and that must not fail /readyz. A pass past
// passLimit is stuck, so its beats end.
func (m *Monitor) run(ctx context.Context, name string, pass func(context.Context) error) error {
	busy, done := context.WithTimeout(ctx, m.passLimit)
	defer done()
	go func() {
		tick := time.NewTicker(m.tick)
		defer tick.Stop()
		for {
			select {
			case <-busy.Done():
				return
			case <-tick.C:
				m.alive(name)
			}
		}
	}()
	return pass(ctx)
}

// wait sleeps for interval, beating every tick, and reports whether to go on.
func (m *Monitor) wait(ctx context.Context, name string, interval time.Duration, wake <-chan struct{}) bool {
	next, woken := time.After(interval), m.wokenBy(name)
	tick := time.NewTicker(m.tick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-wake:
			return true
		case <-woken:
			return true
		case <-next:
			return true
		case <-tick.C:
			m.alive(name)
		}
	}
}

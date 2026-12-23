package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/workers"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

type sent struct {
	kind string
	data any
}

type recorder struct{ got chan sent }

func (r *recorder) send(_ context.Context, kind string, data any) error {
	r.got <- sent{kind, data}
	return nil
}

func (r *recorder) wait(t *testing.T, kind string) sent {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case m := <-r.got:
			if m.kind == kind {
				return m
			}
		case <-timeout:
			t.Fatalf("no %s message", kind)
		}
	}
}

func TestConsoleSendsSnapshotDeltasAndEvents(t *testing.T) {
	id := uuid.New()
	var mu sync.Mutex
	f := &fakeSources{now: time.Unix(1000, 0), rows: []store.LiveIgloosRow{row(id, 7, "running")},
		guests: []proxmox.Resource{{VMID: 7, Status: "running", CPU: 0.1}}}
	src := f.sources()
	src.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return f.now }
	src.Igloos = func(context.Context) ([]store.LiveIgloosRow, error) { mu.Lock(); defer mu.Unlock(); return f.rows, nil }
	src.Resources = func(_ context.Context, kind string) ([]proxmox.Resource, error) {
		mu.Lock()
		defer mu.Unlock()
		if kind == "node" {
			return nil, nil
		}
		return f.guests, nil
	}
	rec := &recorder{got: make(chan sent, 100)}
	done := make(chan struct{})
	control := make(chan Control)
	c := Console{Sampler: NewSampler(src), Send: rec.send, Every: 5 * time.Millisecond, Done: done,
		Reach: func(context.Context) (Reach, error) { return Reach{Everywhere: true}, nil },
		Feed: func(_ context.Context, _ Reach, after int64) ([]Event, int64, error) {
			if after != 10 { // the start, and every tick after the one with news
				return nil, max(after, 10), nil
			}
			return []Event{{Kind: "action", Action: "ops.freeze"}}, 11, nil
		}}
	result := make(chan error, 1)
	go func() { result <- c.Run(context.Background(), control) }()

	if snap := rec.wait(t, "snapshot").data.(Snapshot); len(snap.Igloos) != 1 {
		t.Fatalf("snapshot = %+v", snap)
	}
	mu.Lock()
	f.now = f.now.Add(Every)
	f.guests[0].CPU = 0.5
	f.rows[0].Status = "stopping"
	mu.Unlock()
	d := rec.wait(t, "delta").data.(Delta)
	if len(d.Igloos[id.String()]) == 0 {
		t.Fatalf("delta = %+v", d)
	}
	// The audited action and the change of status, in either order.
	kinds := map[string]Event{}
	for range 2 {
		e := rec.wait(t, "event").data.(Event)
		kinds[e.Kind] = e
	}
	if e := kinds["status"]; e.From != "running" || e.To != "stopping" {
		t.Fatalf("event = %+v", e)
	}
	if kinds["action"].Action != "ops.freeze" {
		t.Fatalf("events = %+v", kinds)
	}

	// Without the host topic, a header change is not sent.
	control <- Control{Topics: []string{"igloos"}}
	mu.Lock()
	f.now = f.now.Add(Every)
	f.denies = 0
	mu.Unlock()
	close(done)
	if err := <-result; err != nil {
		t.Fatalf("Run = %v", err)
	}
}

func TestConsoleEndsWhenTheViewerIsLost(t *testing.T) {
	f := &fakeSources{now: time.Unix(1000, 0)}
	rec := &recorder{got: make(chan sent, 10)}
	asked := 0
	c := Console{Sampler: NewSampler(f.sources()), Send: rec.send, Recheck: time.Millisecond, Every: time.Hour,
		Reach: func(context.Context) (Reach, error) {
			if asked++; asked > 2 {
				return Reach{}, ErrLost // signed out after the second check
			}
			return Reach{Everywhere: true}, nil
		}}
	if err := c.Run(context.Background(), nil); !errors.Is(err, ErrLost) || asked != 3 {
		t.Fatalf("Run = %v after %d checks, want ErrLost after 3", err, asked)
	}
}

func TestConsoleAsksAgainAtOnceWhenAccessChanges(t *testing.T) {
	f := &fakeSources{now: time.Unix(1000, 0)}
	rec := &recorder{got: make(chan sent, 10)}
	var bell workers.Bell
	lost := false
	c := Console{Sampler: NewSampler(f.sources()), Send: rec.send, Recheck: time.Hour, Every: time.Hour, Changed: bell.Heard,
		Reach: func(context.Context) (Reach, error) {
			if lost {
				return Reach{}, ErrLost
			}
			return Reach{Everywhere: true}, nil
		}}
	ended := make(chan error, 1)
	go func() { ended <- c.Run(context.Background(), nil) }()
	rec.wait(t, "snapshot")
	lost = true
	bell.Ring()
	select {
	case err := <-ended:
		if !errors.Is(err, ErrLost) {
			t.Errorf("Run = %v, want ErrLost", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("the console stayed open")
	}
}

func TestConsoleFilterAndTopics(t *testing.T) {
	d := Delta{Igloos: map[string]map[string]any{"1": {"cpu": 1}}, Removed: []string{"2"}, Header: map[string]json.RawMessage{"queue": json.RawMessage("1")}}
	if got := (Console{Topics: []string{"host"}}).filter(d); len(got.Igloos) > 0 || got.Removed != nil || len(got.Header) == 0 {
		t.Errorf("host only = %+v", got)
	}
	if got := (Console{Topics: []string{"igloos"}}).filter(d); len(got.Header) > 0 || len(got.Igloos) == 0 {
		t.Errorf("igloos only = %+v", got)
	}
	d = Delta{Igloos: map[string]map[string]any{"1": {"cpu": 1, "alerts": 2}, "2": {"cpu": 1}}, Header: map[string]json.RawMessage{"queue": json.RawMessage("1"), "alerts": json.RawMessage("null")}}
	if got := (Console{Topics: []string{"igloos", "host"}}).filter(d); len(got.Igloos["1"]) != 1 || len(got.Igloos["2"]) != 1 || len(got.Header) != 1 || got.Header["queue"] == nil {
		t.Errorf("without alerts = %+v", got)
	}
	if got := (Console{Topics: []string{"alerts"}}).filter(d); len(got.Igloos) != 1 || got.Igloos["1"]["alerts"] != 2 || len(got.Igloos["1"]) != 1 || len(got.Header) != 1 || got.Header["alerts"] == nil {
		t.Errorf("alerts only = %+v", got)
	}
	if len(d.Igloos["1"]) != 2 {
		t.Error("filter changed the delta it was given")
	}
	if got, err := ParseTopics([]string{"igloos", "igloos", "events", "alerts"}); err != nil || len(got) != 3 {
		t.Errorf("ParseTopics = %v %v", got, err)
	}
	const id = "0c7a1f0e-3c5e-4a53-9c55-6f0f6f5f0a11"
	if got, err := ParseTopics([]string{"logs:data", "logs:edge", "logs:egress:" + id}); err != nil || len(got) != 3 {
		t.Errorf("log topics = %v %v", got, err)
	}
	for _, bad := range []string{"logs:jobs", "", "logs:egress:", "logs:egress:quant", "logs:egress:" + strings.ToUpper(id), "logs:jobs:" + id, "igloos:" + id, "logs:egress:" + id + ":x"} {
		if _, err := ParseTopics([]string{bad}); err == nil {
			t.Errorf("topic %q accepted", bad)
		}
	}
	if _, err := ParseTopicsIn(OwnerTopics, []string{"logs:egress:" + id}); err == nil {
		t.Error("an owner's view follows logs")
	}
	if _, err := ParseTopicsIn(OwnerTopics, []string{"alerts"}); err == nil {
		t.Error("an owner's view follows alerts")
	}
}

func TestSeatsCapConsoles(t *testing.T) {
	open := prometheus.NewGauge(prometheus.GaugeOpts{Name: "open"})
	s := Seats{PerUser: 2, Total: 3, Open: open}
	a1, _ := s.Take("a")
	if _, err := s.Take("a"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take("a"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("third for a = %v", err)
	}
	if _, err := s.Take("b"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take("c"); !errors.Is(err, ErrTooMany) {
		t.Fatalf("fourth in all = %v", err)
	}
	a1()
	a1() // leaving twice frees one seat
	if _, err := s.Take("c"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take("c"); !errors.Is(err, ErrTooMany) {
		t.Fatal("a seat was freed twice")
	}
	if got := metrics.Sum(open); got != 3 {
		t.Errorf("the open gauge says %v, want 3", got)
	}
}

func TestConsoleTailsLogsFromWhereTheyWereSubscribed(t *testing.T) {
	ring := platformlog.New(1000)
	_, _ = ring.Write([]byte(`{"level":"INFO","msg":"before"}` + "\n"))
	rec := &recorder{got: make(chan sent, 100)}
	control := make(chan Control)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := Console{Sampler: NewSampler((&fakeSources{now: time.Unix(1000, 0)}).sources()), Send: rec.send, Every: 5 * time.Millisecond,
		Topics: []string{"logs:platform", "logs:audit"},
		Reach:  func(context.Context) (Reach, error) { return Reach{Everywhere: true}, nil },
		Logs: func(_ context.Context, topic string) (LogSource, error) {
			if topic != "logs:platform" {
				return nil, nil
			}
			return platformlog.Source{Ring: ring}, nil
		}}
	go func() { _ = c.Run(ctx, control) }()

	// The audit source is not the viewer's: refused once, by name.
	if e := rec.wait(t, "error").data.(map[string]string); e["topic"] != "logs:audit" || e["error"] != "forbidden" {
		t.Fatalf("error = %v", e)
	}
	time.Sleep(20 * time.Millisecond) // the tail starts after the first tick
	var burst []byte
	for i := range MaxLogLines + 5 {
		burst = fmt.Appendf(burst, `{"level":"INFO","msg":"line %d"}`+"\n", i)
	}
	_, _ = ring.Write(burst) // in one write, so one tick sees them all
	b := rec.wait(t, "log").data.(LogBatch)
	if b.Topic != "logs:platform" || len(b.Lines) != MaxLogLines || b.Skipped != 5 || b.Lines[0].Msg != "line 5" {
		t.Fatalf("batch: %s, %d lines from %q, skipped %d", b.Topic, len(b.Lines), b.Lines[0].Msg, b.Skipped)
	}
}

// Spec §29.3: the activity topic sends the viewer's own actions from the
// cursor the console started at, never earlier ones.
func TestConsoleSendsTheViewersActivity(t *testing.T) {
	f := &fakeSources{now: time.Unix(1000, 0)}
	var mu sync.Mutex
	var asked []int64
	rec := &recorder{got: make(chan sent, 100)}
	done := make(chan struct{})
	c := Console{Sampler: NewSampler(f.sources()), Send: rec.send, Every: 5 * time.Millisecond, Done: done, Topics: OwnerTopics,
		Reach: func(context.Context) (Reach, error) { return Reach{Owner: "me"}, nil },
		Activity: func(_ context.Context, after int64) ([]any, int64, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, after)
			if after == -1 {
				return nil, 41, nil
			}
			if after == 41 {
				return []any{"igloo.saved"}, 42, nil
			}
			return nil, after, nil
		}}
	go func() { _ = c.Run(context.Background(), nil) }()
	if got := rec.wait(t, "activity").data; got != "igloo.saved" {
		t.Fatalf("activity = %v", got)
	}
	close(done)
	mu.Lock()
	defer mu.Unlock()
	if asked[0] != -1 || asked[1] != 41 {
		t.Errorf("asked after %v", asked)
	}
}

func TestEventsNameSitesThatChangedState(t *testing.T) {
	with := func(states ...string) Snapshot {
		ig := Igloo{ID: "1", Status: "running"}
		for i, state := range states {
			ig.Sites = append(ig.Sites, Site{ID: fmt.Sprint(i), Name: fmt.Sprintf("site%d", i), State: state})
		}
		return Snapshot{Igloos: []Igloo{ig}}
	}
	got := Events(with("live", "live"), with("live", "down", "starting"))
	if len(got) != 1 || got[0].Kind != "site" || got[0].Name != "site1" || got[0].Igloo != "1" || got[0].From != "live" || got[0].To != "down" {
		t.Errorf("events = %+v, want site1 going down", got)
	}
}

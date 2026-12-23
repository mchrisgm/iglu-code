package live

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

type fakeSources struct {
	now      time.Time
	guests   []proxmox.Resource
	rows     []store.LiveIgloosRow
	calls    map[string]int
	denies   float64
	failNext bool
	sessions map[string][]Session
}

func (f *fakeSources) sources() Sources {
	f.calls = map[string]int{}
	return Sources{
		Resources: func(_ context.Context, kind string) ([]proxmox.Resource, error) {
			f.calls[kind]++
			if f.failNext {
				return nil, errors.New("down")
			}
			if kind == "node" {
				return []proxmox.Resource{{Node: "pve2", Status: "online"}, {Node: "pve1", Status: "online", MaxCPU: 32}}, nil
			}
			return f.guests, nil
		},
		Igloos:      func(context.Context) ([]store.LiveIgloosRow, error) { return f.rows, nil },
		LoginsSince: func(context.Context, time.Time) (int, error) { f.calls["logins"]++; return 7, nil },
		Workers:     func() []Worker { return []Worker{{Name: "provision", State: "ok"}} },
		EgressDenies: func() float64 {
			return f.denies
		},
		Platform: func(context.Context) (Platform, error) {
			return Platform{Nodes: map[string]NodeState{"pve1": {State: "draining", ToMove: 2}}, Running: 9, RunningCap: 10,
				Halts: []Halt{{Kind: "freeze", Scope: "all", Message: "Upgrading."}}}, nil
		},
		Sessions: func() map[string][]Session { return f.sessions },
		Now:      func() time.Time { return f.now },
	}
}

func row(id uuid.UUID, vmid int32, status string) store.LiveIgloosRow {
	return store.LiveIgloosRow{ID: pgtype.UUID{Bytes: id, Valid: true}, Name: "a", Status: status, Node: "pve1", Vmid: vmid, OwnerID: pgtype.UUID{Bytes: uuid.New(), Valid: true},
		LastActiveAt: pgtype.Timestamptz{Time: time.Unix(1000, 0), Valid: true}}
}

func TestSamplerRatesHistoryAndHeader(t *testing.T) {
	id, queued := uuid.New(), uuid.New()
	f := &fakeSources{now: time.Unix(1060, 0),
		rows:   []store.LiveIgloosRow{row(id, 101, "running"), row(queued, 0, "queued")},
		guests: []proxmox.Resource{{VMID: 101, Node: "pve1", Status: "running", CPU: 0.25, Mem: 100, MaxMem: 400, Disk: 1, MaxDisk: 4, NetIn: 1000, NetOut: 500, Uptime: 30}}}
	f.rows[0].Sites = []byte(`[{"id":"1","name":"up","state":"live"},{"id":"2","name":"broken","state":"down"},{"id":"3","name":"resting","state":"asleep"}]`)
	f.sessions = map[string][]Session{id.String(): {{Kind: "browser", App: "code"}, {Kind: "browser", App: "code"}}}
	f.rows[0].Guests = []byte(`[{"kind":"collaboration","id":"c1","app":"pair","since":"2026-12-22T09:00:00Z","userId":"u8","user":"Gus Guest"}]`)
	f.rows[0].Tunnels = []byte(`[{"kind":"tunnel","id":"t1","app":"port 8501","since":"2026-12-22T09:00:00Z"},{"kind":"ssh","id":"t2","app":"SSH","since":"2026-12-22T09:00:00Z"},{"kind":"desktop","id":"t3","app":"desktop","since":"2026-12-22T09:00:00Z","userId":"u9","user":"Sam Support"}]`)
	s := NewSampler(f.sources())
	ctx := context.Background()

	first, err := s.Sample(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ig := first.Igloos[0]
	if *ig.CPU != 0.25 || *ig.Disk != 0.25 || ig.NetIn != nil || ig.Idle != 60 || ig.Uptime != 30 {
		t.Fatalf("first sample = %+v", ig)
	}
	if n := len(ig.Sessions); n != 6 || ig.Sessions[5].UserID != "u8" || ig.Sessions[5].App != "pair" || first.Igloos[1].Sessions == nil || ig.Sessions[2].ID != "t1" || ig.Sessions[2].App != "port 8501" || ig.Sessions[2].UserID != ig.OwnerID || ig.Sessions[4].Kind != "desktop" || ig.Sessions[4].UserID != "u9" || ig.Sessions[4].User != "Sam Support" {
		t.Errorf("sessions = %+v", ig.Sessions)
	}
	if first.Igloos[1].CPU != nil {
		t.Fatal("a queued igloo has no usage")
	}
	h := first.Header
	if h.Queue != 1 || h.LoginsLastHour != 7 || len(h.Nodes) != 2 || h.Nodes[0].Name != "pve1" || h.Nodes[0].Running != 1 || len(h.Workers) != 1 {
		t.Fatalf("header = %+v", h)
	}

	if n := h.Nodes[0]; n.State != "draining" || n.ToMove != 2 || h.Nodes[1].State != "" {
		t.Errorf("node states = %+v", h.Nodes)
	}
	if h.Running != 9 || h.RunningCap != 10 || h.BrowserSessions != 3 || h.Tunnels != 1 || h.SSHSessions != 1 || h.SitesUp != 1 || h.SitesDown != 1 || len(h.Halts) != 1 {
		t.Errorf("header = %+v", h)
	}
	if own := first.Own(ig.OwnerID).Header; own.Running+own.RunningCap+own.BrowserSessions+own.Tunnels+own.SSHSessions+own.SitesUp+own.SitesDown+len(own.Halts) != 0 || own.Halts == nil {
		t.Errorf("an owner sees the operators' header: %+v", own)
	}

	f.now = f.now.Add(Every)
	f.guests[0].NetIn, f.guests[0].NetOut = 6000, 1500
	f.denies = 10
	second, err := s.Sample(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ig = second.Igloos[0]
	if ig.NetIn == nil || *ig.NetIn != 1000 || *ig.NetOut != 200 {
		t.Fatalf("rates = %v %v", ig.NetIn, ig.NetOut)
	}
	if got := second.History[id.String()].CPU; len(got) != 2 {
		t.Fatalf("history = %v", got)
	}
	if second.Header.EgressDeniesPerMinute != 120 {
		t.Fatalf("denies/min = %v", second.Header.EgressDeniesPerMinute)
	}
	if f.calls["vm"] != 2 || f.calls["node"] != 1 || f.calls["logins"] != 1 {
		t.Fatalf("calls = %v; nodes and sign-ins are read once a minute", f.calls)
	}

	// A counter that went backwards (the container restarted) gives no rate.
	f.now = f.now.Add(Every)
	f.guests[0].NetIn = 10
	third, _ := s.Sample(ctx)
	if third.Igloos[0].NetIn != nil {
		t.Fatal("a reset counter must not give a rate")
	}
}

func TestSamplerHistoryIsBounded(t *testing.T) {
	id := uuid.New()
	f := &fakeSources{now: time.Unix(0, 0), rows: []store.LiveIgloosRow{row(id, 1, "running")},
		guests: []proxmox.Resource{{VMID: 1, Status: "running"}}}
	s := NewSampler(f.sources())
	for range historyLength + 5 {
		f.now = f.now.Add(Every)
		if _, err := s.Sample(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(s.history[id.String()].CPU); got != historyLength {
		t.Fatalf("history length = %d", got)
	}
	f.rows = nil
	if _, err := s.Sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(s.history) != 0 || len(s.last) != 0 {
		t.Fatal("a gone igloo must be forgotten")
	}
}

func TestFreshSamplesOncePerTick(t *testing.T) {
	f := &fakeSources{now: time.Unix(100, 0)}
	s := NewSampler(f.sources())
	ctx := context.Background()
	for range 3 {
		if _, err := s.Fresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	f.now = f.now.Add(Every)
	if _, err := s.Fresh(ctx); err != nil {
		t.Fatal(err)
	}
	if f.calls["vm"] != 2 {
		t.Fatalf("vm calls = %d, want 2", f.calls["vm"])
	}
	f.now = f.now.Add(Every)
	f.failNext = true
	if _, err := s.Fresh(ctx); err == nil {
		t.Fatal("a Proxmox failure must reach the caller")
	}
}

// Support access may be a security investigation, which its owner is not told
// of (spec §20).
func TestAnOwnerIsNotShownWhoElseIsInTheirIgloo(t *testing.T) {
	ctx := context.Background()
	r := row(uuid.New(), 101, "running")
	f := &fakeSources{now: time.Unix(1060, 0), rows: []store.LiveIgloosRow{r}, sessions: map[string][]Session{
		r.ID.String(): {{Kind: "browser", App: "code"}, {Kind: "browser", UserID: "harry", User: "Harry Hill", App: "code"}}}}
	s := NewSampler(f.sources())
	owner := r.OwnerID.String()
	for want, reaches := range map[int][]Reach{1: {{Owner: owner}, {Everywhere: true, Viewer: owner}}, 2: {{Everywhere: true, Viewer: "carol"}}} {
		for _, reach := range reaches {
			if got, err := s.For(ctx, reach); err != nil || len(got.Igloos) != 1 || len(got.Igloos[0].Sessions) != want {
				t.Errorf("%+v sees %+v, %v, want %d sessions", reach, got.Igloos, err, want)
			}
		}
	}
}

func TestOnlyKeepsOwnersInReach(t *testing.T) {
	snap := Snapshot{Igloos: []Igloo{{ID: "1", OwnerID: "a"}, {ID: "2", OwnerID: "b"}},
		History: map[string]History{"1": {}, "2": {}}, Header: Header{Queue: 3}}
	got := snap.Only(func(owner string) bool { return owner == "b" })
	if len(got.Igloos) != 1 || got.Igloos[0].ID != "2" || len(got.History) != 1 || got.Header.Queue != 3 {
		t.Fatalf("Only = %+v", got)
	}
	if len(snap.Igloos) != 2 {
		t.Fatal("Only must not change the snapshot it was called on")
	}
}

func TestDiffSendsOnlyChanges(t *testing.T) {
	cpu1, cpu2 := 0.1, 0.2
	prev := Snapshot{Igloos: []Igloo{{ID: "1", Name: "a", CPU: &cpu1}, {ID: "2"}}, Header: Header{Queue: 1}}
	next := Snapshot{Igloos: []Igloo{{ID: "1", Name: "a", CPU: &cpu2}, {ID: "3"}}, Header: Header{Queue: 1, LoginsLastHour: 2}}
	d := Diff(prev, next)
	if len(d.Igloos) != 1 || len(d.Igloos["1"]) != 1 || string(d.Igloos["1"]["cpu"].(json.RawMessage)) != "0.2" {
		t.Fatalf("changed = %v", d.Igloos)
	}
	if len(d.Added) != 1 || d.Added[0].ID != "3" || len(d.Removed) != 1 || d.Removed[0] != "2" {
		t.Fatalf("added %v removed %v", d.Added, d.Removed)
	}
	if len(d.Header) != 1 || string(d.Header["loginsLastHour"]) != "2" {
		t.Fatalf("header = %v", d.Header)
	}
	if !Diff(next, next).Empty() {
		t.Fatal("no change must give an empty delta")
	}
}

func TestForLimitsToReach(t *testing.T) {
	a, b := row(uuid.New(), 1, "running"), row(uuid.New(), 2, "running")
	f := &fakeSources{now: time.Unix(100, 0), rows: []store.LiveIgloosRow{a, b}}
	src := f.sources()
	var asked Reach
	src.Owners = func(_ context.Context, r Reach) ([]string, error) {
		asked = r
		return []string{b.OwnerID.String()}, nil
	}
	s := NewSampler(src)
	ctx := context.Background()
	all, _ := s.For(ctx, Reach{Everywhere: true})
	some, _ := s.For(ctx, Reach{CostCentres: []string{"cc1"}})
	none, _ := s.For(ctx, Reach{})
	if len(all.Igloos) != 2 || len(some.Igloos) != 1 || some.Igloos[0].ID != b.ID.String() || len(none.Igloos) != 0 {
		t.Fatalf("all %d some %d none %d", len(all.Igloos), len(some.Igloos), len(none.Igloos))
	}
	if asked.CostCentres[0] != "cc1" || f.calls["vm"] != 1 {
		t.Fatalf("asked %+v, vm calls %d", asked, f.calls["vm"])
	}
}

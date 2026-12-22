package status

import (
	"context"
	"errors"
	"testing"
	"time"
)

func states(s Status) map[string]State {
	out := map[string]State{}
	for _, c := range s.Components {
		out[c.ID] = c.State
	}
	return out
}

func TestEverythingIsOperationalWhenAllIsWell(t *testing.T) {
	p := New(Sources{
		Checks:  func(context.Context) map[string]error { return map[string]error{"database": nil, "proxmox": nil} },
		Workers: func() []Worker { return []Worker{{"provisioner", "ok"}} },
		Nodes:   func(context.Context) ([]Node, error) { return []Node{{"pve-b", true}, {"pve-a", true}}, nil },
	})
	s, err := p.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.State != Operational || len(s.Components) != len(components)+2 {
		t.Fatalf("status = %+v", s)
	}
	last := s.Components[len(s.Components)-1]
	if last.ID != "node-2" || last.Name != "Compute node 2" {
		t.Fatalf("nodes are numbered, never named: %+v", last)
	}
}

func TestFailingChecksWorkersAndNodesSetStates(t *testing.T) {
	checks := map[string]error{"database": nil, "proxmox": nil, "entra": errors.New("down")}
	p := New(Sources{
		Checks:  func(context.Context) map[string]error { return checks },
		Workers: func() []Worker { return []Worker{{"token-refresh", "failing"}, {"egress", "silent"}} },
		Nodes:   func(context.Context) ([]Node, error) { return []Node{{"a", true}, {"b", false}}, nil },
	})
	got := states(must(p.Current(context.Background())))
	want := map[string]State{
		"sign-in": Outage, "workspaces": Degraded, "hosting": Degraded, "data-access": Operational,
		"git-access": Degraded, "packages": Outage, "egress": Outage, "backups": Operational,
		"node-1": Operational, "node-2": Outage,
	}
	for id, st := range want {
		if got[id] != st {
			t.Errorf("%s = %s, want %s", id, got[id], st)
		}
	}
}

func TestTheDatabaseDownTakesEverythingDown(t *testing.T) {
	p := New(Sources{
		Checks:    func(context.Context) map[string]error { return map[string]error{"database": errors.New("x")} },
		Overrides: func(context.Context) ([]Override, error) { return nil, errors.New("no database") },
	})
	s := must(p.Current(context.Background()))
	for _, c := range s.Components {
		if c.State != Outage {
			t.Fatalf("%s = %s", c.ID, c.State)
		}
	}
}

func TestOverridesWinUntilTheyExpire(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	p := New(Sources{
		Now: func() time.Time { return now },
		Overrides: func(context.Context) ([]Override, error) {
			return []Override{
				{Component: "egress", State: Maintenance, Message: "Firewall work"},
				{Component: "backups", State: Outage, ExpiresAt: now.Add(-time.Minute)},
			}, nil
		},
	})
	s := must(p.Current(context.Background()))
	got := states(s)
	if got["egress"] != Maintenance || got["backups"] != Operational || s.State != Maintenance {
		t.Fatalf("status = %+v", s)
	}
	if s.Components[6].Message != "Firewall work" {
		t.Fatalf("message = %q", s.Components[6].Message)
	}
}

func TestAHighErrorRateDegradesAndTheCacheHolds(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	errs, reqs := map[string]float64{"github": 0}, map[string]float64{"github": 10}
	p := New(Sources{
		Now:      func() time.Time { return now },
		External: func() (map[string]float64, map[string]float64) { return clone(errs), clone(reqs) },
	})
	if states(must(p.Current(context.Background())))["git-access"] != Operational {
		t.Fatal("no baseline yet")
	}
	errs["github"], reqs["github"] = 5, 20
	now = now.Add(5 * time.Second)
	if states(must(p.Current(context.Background())))["git-access"] != Operational {
		t.Fatal("within 15 s the last page is served")
	}
	now = now.Add(time.Minute)
	if states(must(p.Current(context.Background())))["git-access"] != Degraded {
		t.Fatal("5 of 10 requests failing degrades git access")
	}
}

func must(s Status, err error) Status {
	if err != nil {
		panic(err)
	}
	return s
}

func clone(m map[string]float64) map[string]float64 {
	out := map[string]float64{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestPostsSetStatesWhileInForce(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	p := New(Sources{
		Now: func() time.Time { return now },
		Incidents: func(context.Context, time.Time) ([]Incident, error) {
			return []Incident{
				{ID: "a", Kind: KindIncident, Components: []string{"git-access"}, Impact: Outage, StartsAt: earlier},
				{ID: "b", Kind: KindMaintenance, Components: []string{"backups"}, Impact: Maintenance, StartsAt: earlier, EndsAt: &later},
				{ID: "c", Kind: KindMaintenance, Components: []string{"egress"}, Impact: Maintenance, StartsAt: later},
				{ID: "d", Kind: KindIncident, Components: []string{"egress"}, Impact: Outage, StartsAt: earlier.Add(-time.Hour), ResolvedAt: &earlier},
			}, nil
		},
	})
	s := must(p.Current(context.Background()))
	got := states(s)
	if got["git-access"] != Outage || got["backups"] != Maintenance || got["egress"] != Operational {
		t.Fatalf("states = %v", got)
	}
	if len(s.Active) != 2 || len(s.Upcoming) != 1 || s.Upcoming[0].ID != "c" || len(s.Past) != 1 || s.Past[0].ID != "d" {
		t.Fatalf("active %d upcoming %v past %v", len(s.Active), s.Upcoming, s.Past)
	}
}

func TestHistoryCountsUnmeasuredMinutesAgainstUptime(t *testing.T) {
	now := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC) // 360 minutes into today
	day := func(n int) time.Time { return time.Date(2026, 12, 20-n, 0, 0, 0, 0, time.UTC) }
	measured := []Minutes{
		{Day: day(3), Minutes: 600},               // first day: starts when measuring did
		{Day: day(2), Minutes: 1440, Outage: 144}, // 10% out
		{Day: day(0), Minutes: 300, Degraded: 10}, // an hour unmeasured today
	} // day(1) unmeasured: Iglu was down
	first := now.Truncate(24 * time.Hour).Add(-History + 24*time.Hour)
	days, uptime := history(measured, first, now)
	if len(days) != 90 || days[89].State != Degraded || days[88].State != "" || days[87].State != Outage || days[86].State != Operational {
		t.Fatalf("days = %v", days[85:])
	}
	want := 100 * float64(600+1296+0+300) / float64(600+1440+1440+360)
	if uptime == nil || *uptime != want {
		t.Fatalf("uptime = %v, want %v", uptime, want)
	}
	if _, none := history(nil, first, now); none != nil {
		t.Fatal("no uptime before anything was measured")
	}
}

// The page is kept for everyone, so one reader who leaves must not decide it.
func TestAReaderWhoLeavesDoesNotChangeThePage(t *testing.T) {
	p := New(Sources{Checks: func(ctx context.Context) map[string]error { return map[string]error{"database": ctx.Err()} }})
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if got := must(p.Current(gone)); got.State != Operational {
		t.Fatalf("state = %s", got.State)
	}
}

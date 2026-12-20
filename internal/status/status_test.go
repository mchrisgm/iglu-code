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

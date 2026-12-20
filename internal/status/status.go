// Package status works out what the status page shows (spec §19.6): the state
// of each component Iglu offers, from the readiness checks, the background
// workers' heartbeats, recent error rates of external systems, the compute
// nodes and admins' overrides. It never holds a person, an igloo or an
// address: component names are fixed and nodes are numbered.
package status

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"
)

// State is a component's state.
type State string

// The states of spec §19.6, from best to worst.
const (
	Operational State = "operational"
	Maintenance State = "maintenance"
	Degraded    State = "degraded"
	Outage      State = "outage"
)

// Valid reports whether s is one of the four states.
func (s State) Valid() bool { return rank(s) >= 0 }

func rank(s State) int { return slices.Index([]State{Operational, Maintenance, Degraded, Outage}, s) }

func worse(a, b State) State {
	if rank(b) > rank(a) {
		return b
	}
	return a
}

// Component is one line of the page.
type Component struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State State  `json:"state"`
	// Message is an admin's note set with an override; empty otherwise.
	Message string `json:"message,omitempty"`
}

// Status is the whole page.
type Status struct {
	State      State       `json:"status"`
	UpdatedAt  time.Time   `json:"updated_at"`
	Components []Component `json:"components"`
}

// Override is an admin's state for a component (permission status.manage).
type Override struct {
	Component string
	State     State
	Message   string
	// ExpiresAt ends the override by itself; zero means it stays until cleared.
	ExpiresAt time.Time
}

// Node is a compute node as the cluster reports it. Its name never leaves
// this package.
type Node struct {
	Name   string
	Online bool
}

// Worker is a background worker's health: "ok", "failing" or "silent".
type Worker struct {
	Name, State string
}

// Sources are where the page reads from. A nil source contributes nothing.
type Sources struct {
	Checks    func(context.Context) map[string]error
	Workers   func() []Worker
	Nodes     func(context.Context) ([]Node, error)
	Overrides func(context.Context) ([]Override, error)
	// External returns, per external system, the errors and the requests
	// counted since the process started.
	External func() (errors, requests map[string]float64)
	Now      func() time.Time
}

// rule says what makes one component degraded or out.
type rule struct {
	id, name string
	// outage are readiness checks the component cannot work without.
	outage []string
	// degraded are workers that, silent or failing, slow or break part of it.
	degraded []string
	// systems are external systems whose error rate degrades it.
	systems []string
	// nodes: the component runs on the compute nodes.
	nodes bool
}

// components is the fixed list of spec §19.6, in page order. Every one needs
// the database. Data access and backups have no worker of their own yet;
// their workers join here when those features land.
var components = []rule{
	{id: "sign-in", name: "Sign-in", outage: []string{"entra"}, degraded: []string{"sessions", "entitlements"}, systems: []string{"entra", "graph"}},
	{id: "workspaces", name: "Workspaces", outage: []string{"proxmox"}, degraded: []string{"provisioner", "reconciler"}, systems: []string{"proxmox"}, nodes: true},
	{id: "hosting", name: "Hosting", outage: []string{"proxmox"}, degraded: []string{"reconciler"}, systems: []string{"proxmox"}, nodes: true},
	{id: "data-access", name: "Data access"},
	{id: "git-access", name: "Git access", degraded: []string{"token-refresh"}, systems: []string{"github", "ado"}},
	{id: "packages", name: "Package downloads", degraded: []string{"egress-recheck"}},
	{id: "egress", name: "Egress", degraded: []string{"egress-recheck", "egress-usage"}},
	{id: "backups", name: "Backups", degraded: []string{"backups"}},
}

// workerOutage are workers whose silence takes components down, not just
// slows them: the egress proxy is a listener, and package downloads go
// through it (spec §7, §9).
var workerOutage = map[string][]string{"egress": {"egress", "packages"}}

// Error rates are measured over this window; a system degrades its
// components when at least errorFloor requests failed and errorShare of them.
const (
	window     = 5 * time.Minute
	errorFloor = 3
	errorShare = 0.25
	// fresh is how long a worked-out page is served before it is worked out
	// again, so the unauthenticated page cannot make Iglu run its checks on
	// every request.
	fresh = 15 * time.Second
)

// Page works out the status and keeps the last one for a short while.
type Page struct {
	src Sources

	mu      sync.Mutex
	last    Status
	samples []sample // external counters at each working-out, oldest first
}

type sample struct {
	at               time.Time
	errors, requests map[string]float64
}

// New returns a page over src.
func New(src Sources) *Page {
	if src.Now == nil {
		src.Now = time.Now
	}
	return &Page{src: src}
}

// Current returns the status, worked out again when the last one is older
// than a few seconds.
func (p *Page) Current(ctx context.Context) (Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.src.Now()
	if !p.last.UpdatedAt.IsZero() && now.Sub(p.last.UpdatedAt) < fresh {
		return p.last, nil
	}
	s, err := p.compute(ctx, now)
	if err != nil {
		return Status{}, err
	}
	p.last = s
	return s, nil
}

func (p *Page) compute(ctx context.Context, now time.Time) (Status, error) {
	checks := map[string]error{}
	if p.src.Checks != nil {
		checks = p.src.Checks(ctx)
	}
	failing := map[string]bool{}
	for name, err := range checks {
		failing[name] = err != nil
	}
	workerState := map[string]string{}
	if p.src.Workers != nil {
		for _, w := range p.src.Workers() {
			workerState[w.Name] = w.State
		}
	}
	erring := p.erring(now)

	var nodes []Node
	if p.src.Nodes != nil && !failing["proxmox"] {
		var err error
		if nodes, err = p.src.Nodes(ctx); err != nil {
			failing["proxmox"] = true // the cluster did not answer
			nodes = nil
		}
		slices.SortFunc(nodes, func(a, b Node) int { return cmp.Compare(a.Name, b.Name) })
	}
	offline := 0
	for _, n := range nodes {
		if !n.Online {
			offline++
		}
	}

	out := Status{State: Operational, UpdatedAt: now}
	for _, r := range components {
		st := Operational
		if failing["database"] {
			st = Outage
		}
		for _, c := range r.outage {
			if failing[c] {
				st = worse(st, Outage)
			}
		}
		for _, w := range r.degraded {
			if s := workerState[w]; s == "failing" || s == "silent" {
				st = worse(st, Degraded)
			}
		}
		for w, ids := range workerOutage {
			if workerState[w] == "silent" && slices.Contains(ids, r.id) {
				st = worse(st, Outage)
			}
		}
		for _, sys := range r.systems {
			if erring[sys] {
				st = worse(st, Degraded)
			}
		}
		switch {
		case r.nodes && offline > 0 && offline == len(nodes):
			st = worse(st, Outage)
		case r.nodes && offline > 0:
			st = worse(st, Degraded)
		}
		out.Components = append(out.Components, Component{ID: r.id, Name: r.name, State: st})
	}
	for i, n := range nodes {
		st := Operational
		if !n.Online {
			st = Outage
		}
		out.Components = append(out.Components, Component{ID: fmt.Sprintf("node-%d", i+1), Name: fmt.Sprintf("Compute node %d", i+1), State: st})
	}

	if p.src.Overrides != nil {
		overrides, err := p.src.Overrides(ctx)
		if err != nil && !failing["database"] {
			return Status{}, err
		}
		for _, o := range overrides {
			if !o.ExpiresAt.IsZero() && !now.Before(o.ExpiresAt) {
				continue
			}
			for i := range out.Components {
				if out.Components[i].ID == o.Component {
					out.Components[i].State, out.Components[i].Message = o.State, o.Message
				}
			}
		}
	}
	for _, c := range out.Components {
		out.State = worse(out.State, c.State)
	}
	return out, nil
}

// erring records this working-out's external counters and returns the
// systems whose error rate over the window is high.
func (p *Page) erring(now time.Time) map[string]bool {
	if p.src.External == nil {
		return nil
	}
	errs, reqs := p.src.External()
	cur := sample{at: now, errors: errs, requests: reqs}
	// Keep the newest sample at least a window old as the baseline.
	keep := 0
	for i, s := range p.samples {
		if now.Sub(s.at) >= window {
			keep = i
		}
	}
	p.samples = append(p.samples[keep:], cur)
	base := p.samples[0]
	if base.at.Equal(now) || now.Sub(base.at) > 2*window {
		return nil // no baseline yet, or too old to say anything recent
	}
	out := map[string]bool{}
	for sys, e := range errs {
		de, dr := e-base.errors[sys], reqs[sys]-base.requests[sys]
		if de >= errorFloor && dr > 0 && de/dr >= errorShare {
			out[sys] = true
		}
	}
	return out
}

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
	// Uptime is the share of the last 90 days it was not out, in percent;
	// nil before it was first measured. Days are those 90 days, oldest first.
	Uptime *float64 `json:"uptime,omitempty"`
	Days   []Day    `json:"history,omitempty"`
}

// Status is the whole page.
type Status struct {
	State      State       `json:"status"`
	UpdatedAt  time.Time   `json:"updated_at"`
	Components []Component `json:"components"`
	// Active posts are in force; Upcoming is maintenance not yet started;
	// Past ended within the last 90 days. Each is newest first.
	Active, Upcoming, Past []Incident `json:"-"` // under "incidents"; see json.go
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

// Worker is a background worker's health: "ok", "failing", "silent" or, for
// the seconds between two leading servers, "standby".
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
	// Incidents returns posts open, upcoming or ended after since; Days the
	// measured days since since, by component.
	Incidents func(ctx context.Context, since time.Time) ([]Incident, error)
	Days      func(ctx context.Context, since time.Time) (map[string][]Minutes, error)
	Now       func() time.Time
	// BaseURL is Iglu's address, for the feed's links.
	BaseURL string
	// Freezes returns the messages of freezes in force (spec §15.1).
	Freezes func(ctx context.Context) ([]string, error)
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
// the database. Workers are named as cmd/iglu-server registers them, which a
// test there checks: a name nobody registers would never degrade anything.
var components = []rule{
	{id: "sign-in", name: "Sign-in", outage: []string{"entra", "oidc"}, degraded: []string{"sessions", "entitlements"}, systems: []string{"entra", "graph", "oidc"}},
	{id: "workspaces", name: "Workspaces", outage: []string{"proxmox"}, degraded: []string{"provisioner", "reconciler"}, systems: []string{"proxmox"}, nodes: true},
	{id: "hosting", name: "Hosting", outage: []string{"proxmox"}, degraded: []string{"reconciler", "site-lifecycle", "site-health"}, systems: []string{"proxmox"}, nodes: true},
	// The reconciler checks and delivers each igloo's data sources.
	{id: "data-access", name: "Data access", degraded: []string{"reconciler"}, systems: []string{"keyvault", "vault"}},
	{id: "git-access", name: "Git access", degraded: []string{"token-refresh"}, systems: []string{"github", "ado"}},
	{id: "packages", name: "Package downloads", degraded: []string{"egress-recheck"}},
	{id: "egress", name: "Egress", degraded: []string{"egress-recheck", "egress-usage"}},
	{id: "backups", name: "Backups", degraded: []string{"backup-jobs"}, systems: []string{"proxmox"}},
}

// workerOutage are workers whose silence takes components down, not just
// slows them: the egress proxy is a listener, and package downloads go
// through it (spec §7, §9).
var workerOutage = map[string][]string{"egress": {"egress", "packages"}}

// WatchedWorkers names every worker whose health the page reads.
func WatchedWorkers() []string {
	var out []string
	for _, c := range components {
		out = append(out, c.degraded...)
	}
	for w := range workerOutage {
		out = append(out, w)
	}
	return out
}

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

// BaseURL is Iglu's address as Sources gave it.
func (p *Page) BaseURL() string { return p.src.BaseURL }

// computeTimeout bounds working the page out.
const computeTimeout = 15 * time.Second

// Current returns the status, worked out again when the last one is older
// than a few seconds. The page is kept for everyone, so a reader who leaves
// does not stop it halfway.
func (p *Page) Current(ctx context.Context) (Status, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.src.Now()
	if !p.last.UpdatedAt.IsZero() && now.Sub(p.last.UpdatedAt) < fresh {
		return p.last, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), computeTimeout)
	defer cancel()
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

	if p.src.Freezes != nil {
		frozen, err := p.src.Freezes(ctx)
		if err != nil && !failing["database"] {
			return Status{}, err
		}
		// Creating and starting igloos is paused: planned work, as maintenance.
		for i := range out.Components {
			if c := &out.Components[i]; c.ID == "workspaces" && len(frozen) > 0 && rank(c.State) < rank(Maintenance) {
				c.State, c.Message = Maintenance, frozen[0]
			}
		}
	}
	var posts []Incident
	if p.src.Incidents != nil {
		var err error
		if posts, err = p.src.Incidents(ctx, now.Add(-History)); err != nil && !failing["database"] {
			return Status{}, err
		}
	}
	for _, inc := range posts {
		out.add(inc, now)
	}
	if p.src.Days != nil {
		first := now.UTC().Truncate(24 * time.Hour).Add(-History + 24*time.Hour)
		days, err := p.src.Days(ctx, first)
		if err != nil && !failing["database"] {
			return Status{}, err
		}
		for i := range out.Components {
			out.Components[i].Days, out.Components[i].Uptime = history(days[out.Components[i].ID], first, now)
		}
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

// add files a post under Active, Upcoming or Past, and lets one in force set
// its components' states. The overall state is left to the caller.
func (s *Status) add(inc Incident, now time.Time) {
	switch {
	case inc.InForce(now):
		s.Active = append(s.Active, inc)
		for i := range s.Components {
			c := &s.Components[i]
			if !slices.Contains(inc.Components, c.ID) {
				continue
			}
			if inc.Kind == KindMaintenance {
				c.State = Maintenance // expected work, whatever the checks say
			} else {
				c.State = worse(c.State, inc.Impact)
			}
		}
	case inc.Upcoming(now):
		s.Upcoming = append(s.Upcoming, inc)
	default:
		s.Past = append(s.Past, inc)
	}
}

// Post adds an admin's post to a status read back from a static copy, for
// iglu-admin status post while Iglu is down.
func (s *Status) Post(inc Incident, now time.Time) {
	s.add(inc, now)
	s.State = Operational
	for _, c := range s.Components {
		s.State = worse(s.State, c.State)
	}
}

// history lays measured days over the 90 days from first, and works out the
// uptime: minutes not out over the minutes since the component was first
// measured. A minute Iglu did not measure counts against it (Iglu was down),
// except on the first day, which starts when measuring did.
func history(measured []Minutes, first, now time.Time) ([]Day, *float64) {
	today := now.UTC().Truncate(24 * time.Hour)
	byDay := map[time.Time]Minutes{}
	for _, m := range measured {
		byDay[m.Day.UTC().Truncate(24*time.Hour)] = m
	}
	var days []Day
	var expected, up float64
	started := false
	for d := first; !d.After(today); d = d.Add(24 * time.Hour) {
		m, ok := byDay[d]
		day := Day{Date: d}
		if ok {
			switch {
			case m.Outage > 0:
				day.State = Outage
			case m.Degraded > 0:
				day.State = Degraded
			case m.Maintenance > 0:
				day.State = Maintenance
			default:
				day.State = Operational
			}
		}
		days = append(days, day)
		switch {
		case !started && !ok:
			continue
		case !started:
			started = true
			expected += float64(m.Minutes)
		case d.Equal(today):
			expected += max(now.Sub(today).Minutes(), float64(m.Minutes))
		default:
			expected += 24 * 60
		}
		up += float64(m.Minutes - m.Outage)
	}
	if expected == 0 {
		return days, nil
	}
	pct := min(100, 100*up/expected)
	return days, &pct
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

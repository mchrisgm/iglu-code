package live

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// Every is how often the fast sampler asks Proxmox (spec §19.5).
	Every = 5 * time.Second
	// slowEvery is how often the node gauges and sign-in count are read,
	// the 60-second metering sampler's share of the header.
	slowEvery = time.Minute
	// historyLength is ten minutes of samples, for the sparklines.
	historyLength = int(10 * time.Minute / Every)
)

// Sources are where the sampler reads from. Main wires them to Proxmox, the
// database, the worker monitor and the egress counters; tests to fakes.
type Sources struct {
	// Resources is Proxmox GET /cluster/resources: one call per tick for
	// every container ("vm"), never one per igloo; "node" once a minute.
	Resources func(ctx context.Context, kind string) ([]proxmox.Resource, error)
	Igloos    func(ctx context.Context) ([]store.LiveIgloosRow, error)
	// LoginsSince counts successful sign-ins since a time.
	LoginsSince func(ctx context.Context, since time.Time) (int, error)
	// Owners are the ids of igloo owners inside a limited reach.
	Owners  func(ctx context.Context, reach Reach) ([]string, error)
	Workers func() []Worker
	// EgressDenies is the egress proxy's running count of refusals.
	EgressDenies func() float64
	// Platform is Iglu's own share of the header; nil leaves it out.
	Platform func(ctx context.Context) (Platform, error)
	// SiteAddress is a site's address by name; nil leaves addresses empty.
	SiteAddress func(ctx context.Context, name string) string
	// Sessions are the open workspace sessions by igloo id; nil means none.
	Sessions func() map[string][]Session
	// GPUs says how busy the GPUs of igloos are, by igloo id; nil has none.
	GPUs func(ctx context.Context) (map[string]agentapi.GPU, error)
	// Alerts counts the open alerts a viewer may see; nil has none.
	Alerts func(ctx context.Context, v alerts.Viewer) (alerts.Unresolved, error)
	// Feed reads the events feed's actions; nil has none.
	Feed func(ctx context.Context, reach Reach, after int64) ([]Event, int64, error)
	// Detail reads an igloo's attachments and sites with this hour's counts.
	Detail func(ctx context.Context, igloo pgtype.UUID, since time.Time) (Detail, error)
	// Relay carries samples between servers; nil for a server that is alone.
	Relay *Relay
	Now   func() time.Time
}

// Reach is whose igloos a console may see: everyone, or the people in some
// cost centres or groups (group ids, descendants already included), or only
// one owner's own (spec §19.5, the owners' live view).
type Reach struct {
	Everywhere  bool
	CostCentres []string
	Groups      []string
	Owner       string
	// Viewer watches as an operator, and is not shown who else is in their own igloos.
	Viewer string
	// Barred are owners an information barrier keeps the viewer from, whose
	// igloos are left out whatever else reaches them.
	Barred map[string]bool
	// Alerts is what the viewer sees of the alerts, by its own permission,
	// alerts.read; nil without it.
	Alerts *alerts.Viewer
}

type counters struct {
	at            time.Time
	netIn, netOut int64
}

type denials struct {
	at    time.Time
	total float64
}

// Sampler builds snapshots. It remembers the last sample's byte counters to
// turn them into rates, and each igloo's recent CPU and memory. Use Fresh
// from many goroutines; Sample is for one caller at a time.
type Sampler struct {
	mu       sync.Mutex
	src      Sources
	last     map[int]counters // by vmid
	history  map[string]History
	nodes    []proxmox.Resource
	logins   int
	slowAt   time.Time
	denied   []denials
	snapshot Snapshot
	// failed is why the last sample failed, at failedAt; nil after a good one.
	failed   error
	failedAt time.Time
	// relayed is the sample that Relay had last, and relayedAt when it was read.
	relayed   int64
	relayedAt time.Time
}

// stale is how old the last sample may be for the next to carry on from it.
const stale = time.Minute

// sampleTimeout bounds one sample.
const sampleTimeout = 15 * time.Second

// NewSampler returns a sampler reading from src.
func NewSampler(src Sources) *Sampler {
	if src.Now == nil {
		src.Now = time.Now
	}
	return &Sampler{src: src, last: map[int]counters{}, history: map[string]History{}}
}

// Sample asks Proxmox once for every container and returns the snapshot.
func (s *Sampler) Sample(ctx context.Context) (Snapshot, error) {
	now := s.src.Now()
	if now.Sub(s.snapshot.SampledAt) > stale { // nobody watched: old samples say nothing about now
		s.last, s.history, s.denied = map[int]counters{}, map[string]History{}, nil
	}
	guests, err := s.src.Resources(ctx, "vm")
	if err != nil {
		return Snapshot{}, fmt.Errorf("live: containers: %w", err)
	}
	rows, err := s.src.Igloos(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("live: igloos: %w", err)
	}
	if now.Sub(s.slowAt) >= slowEvery {
		if s.nodes, err = s.src.Resources(ctx, "node"); err != nil {
			return Snapshot{}, fmt.Errorf("live: nodes: %w", err)
		}
		if s.logins, err = s.src.LoginsSince(ctx, now.Add(-time.Hour)); err != nil {
			return Snapshot{}, fmt.Errorf("live: sign-ins: %w", err)
		}
		s.slowAt = now
	}

	var iglu Platform
	if s.src.Platform != nil {
		if iglu, err = s.src.Platform(ctx); err != nil {
			return Snapshot{}, fmt.Errorf("live: platform: %w", err)
		}
	}
	var sessions map[string][]Session
	if s.src.Sessions != nil {
		sessions = s.src.Sessions()
	}
	var gpus map[string]agentapi.GPU
	if s.src.GPUs != nil && slices.ContainsFunc(rows, func(r store.LiveIgloosRow) bool { return r.Gpus > 0 }) {
		if gpus, err = s.src.GPUs(ctx); err != nil {
			return Snapshot{}, fmt.Errorf("live: gpus: %w", err)
		}
	}
	byVMID := make(map[int]proxmox.Resource, len(guests))
	for _, g := range guests {
		byVMID[g.VMID] = g
	}
	snap := Snapshot{SampledAt: now, Igloos: make([]Igloo, 0, len(rows)), History: make(map[string]History, len(rows))}
	running := map[string]int{}
	seen := map[int]bool{}
	for _, r := range rows {
		ig := Igloo{
			ID: r.ID.String(), Name: r.Name, Status: r.Status, Kind: r.WorkspaceKind, Owner: r.OwnerName, OwnerID: r.OwnerID.String(),
			Template: r.TemplateID, Version: r.TemplateVersion, Node: r.Node, IP: r.Ip,
			Quarantined: r.Quarantined, LegalHold: r.LegalHold, Practice: r.Practice, Groups: make([]Group, len(r.GroupIds)),
			GPUs: int(r.Gpus), UpdateAvailable: r.UpdateAvailable, TemplateBlocked: r.TemplateBlocked, SetupFailed: r.SetupFailed,
			Apps: []string{}, DataSources: []DataSource{}, Sites: []Site{}, Jobs: []JobRun{}, Sessions: sessions[r.ID.String()],
		}
		// The query builds these arrays itself, so they always parse.
		_ = json.Unmarshal(r.AppsJson, &ig.Apps)
		_ = json.Unmarshal(r.DataSources, &ig.DataSources)
		_ = json.Unmarshal(r.Sites, &ig.Sites)
		if g, ok := gpus[ig.ID]; ok {
			ig.GPU = g.Use
			if g.MemoryMax > 0 {
				memory := float64(g.Memory) / float64(g.MemoryMax)
				ig.GPUMemory = &memory
			}
		}
		snap.Header.BrowserSessions += len(ig.Sessions)
		_ = json.Unmarshal(r.Jobs, &ig.Jobs)
		var tunnels []Session
		_ = json.Unmarshal(r.Tunnels, &tunnels)
		for _, t := range tunnels {
			switch t.Kind {
			case "ssh":
				snap.Header.SSHSessions++
			case "desktop": // in a browser, as the other apps
				snap.Header.BrowserSessions++
			default:
				snap.Header.Tunnels++
			}
		}
		var guests []Session
		_ = json.Unmarshal(r.Guests, &guests)
		// Never null, which the console cannot read.
		ig.Sessions = append([]Session{}, slices.Concat(ig.Sessions, tunnels, guests)...)
		for i := range ig.Sessions { // the owner's, but for support staff in the workspace
			if ig.Sessions[i].UserID == "" {
				ig.Sessions[i].UserID, ig.Sessions[i].User = ig.OwnerID, ig.Owner
			}
		}
		for i := range ig.Sites {
			switch ig.Sites[i].State {
			case "live":
				snap.Header.SitesUp++
			case "down":
				snap.Header.SitesDown++
			}
			if s.src.SiteAddress != nil {
				ig.Sites[i].Address = s.src.SiteAddress(ctx, ig.Sites[i].Name)
			}
		}
		for i, id := range r.GroupIds {
			ig.Groups[i] = Group{ID: id.String(), Name: r.GroupNames[i]}
		}
		if r.LastActiveAt.Valid {
			ig.Idle = max(0, int64(now.Sub(r.LastActiveAt.Time).Seconds()))
		}
		g, ok := byVMID[int(r.Vmid)]
		if ok && g.Status == "running" {
			seen[g.VMID] = true
			running[g.Node]++
			s.usage(&ig, g, now)
		}
		h := s.history[ig.ID]
		if ig.CPU != nil {
			h.CPU = appendLast(h.CPU, *ig.CPU)
			h.Memory = appendLast(h.Memory, *ig.Memory)
		}
		snap.Igloos = append(snap.Igloos, ig)
		snap.History[ig.ID] = h
		if r.Status == "queued" {
			snap.Header.Queue++
		}
	}
	// Forget what is gone, so the maps do not grow for ever.
	s.history = snap.History
	for vmid := range s.last {
		if !seen[vmid] {
			delete(s.last, vmid)
		}
	}

	for _, n := range s.nodes {
		snap.Header.Nodes = append(snap.Header.Nodes, Node{Name: n.Node, Status: n.Status, CPU: n.CPU, Cores: n.MaxCPU,
			Memory: n.Mem, MemoryMax: n.MaxMem, Disk: n.Disk, DiskMax: n.MaxDisk, Running: running[n.Node], NodeState: iglu.Nodes[n.Node]})
	}
	slices.SortFunc(snap.Header.Nodes, func(a, b Node) int { return strings.Compare(a.Name, b.Name) })
	snap.Header.Workers = s.src.Workers()
	snap.Header.Running, snap.Header.RunningCap = iglu.Running, iglu.RunningCap
	if snap.Header.Halts = iglu.Halts; snap.Header.Halts == nil {
		snap.Header.Halts = []Halt{}
	}
	snap.Header.LoginsLastHour = s.logins
	snap.Header.EgressDeniesPerMinute = s.deniesPerMinute(now)
	s.snapshot = snap
	return snap, nil
}

// usage fills in a running container's live values. Byte counters become
// rates against the previous sample; the first sample has none.
func (s *Sampler) usage(ig *Igloo, g proxmox.Resource, now time.Time) {
	ig.Uptime = g.Uptime
	cpu, mem, maxMem := g.CPU, g.Mem, g.MaxMem
	ig.CPU, ig.Memory, ig.MemoryMax = &cpu, &mem, &maxMem
	if g.MaxDisk > 0 {
		disk := float64(g.Disk) / float64(g.MaxDisk)
		ig.Disk = &disk
	}
	c := counters{at: now, netIn: g.NetIn, netOut: g.NetOut}
	if prev, ok := s.last[g.VMID]; ok && now.After(prev.at) && g.NetIn >= prev.netIn && g.NetOut >= prev.netOut {
		secs := now.Sub(prev.at).Seconds()
		in, out := float64(g.NetIn-prev.netIn)/secs, float64(g.NetOut-prev.netOut)/secs
		ig.NetIn, ig.NetOut = &in, &out
	}
	s.last[g.VMID] = c
}

// deniesPerMinute is the egress refusals over the last minute, from the
// proxy's running count.
func (s *Sampler) deniesPerMinute(now time.Time) float64 {
	if s.src.EgressDenies == nil {
		return 0
	}
	s.denied = append(s.denied, denials{now, s.src.EgressDenies()})
	for len(s.denied) > 1 && now.Sub(s.denied[1].at) >= time.Minute {
		s.denied = s.denied[1:]
	}
	first, last := s.denied[0], s.denied[len(s.denied)-1]
	span := last.at.Sub(first.at).Minutes()
	if span <= 0 {
		return 0
	}
	return max(0, (last.total-first.total)/span) // a server that left takes its count along
}

func appendLast[T any](values []T, v T) []T {
	values = append(values, v)
	if len(values) > historyLength {
		values = slices.Clone(values[len(values)-historyLength:])
	}
	return values
}

// Fresh returns a snapshot no older than Every, sampling only when the last
// one is older, so many open consoles cost one Proxmox call per tick. A
// failure is kept as long: with Proxmox hanging, each console would otherwise
// wait for the calls of all before it.
func (s *Sampler) Fresh(ctx context.Context) (Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.src.Relay != nil && !s.src.Relay.Leads() {
		return s.fromLeader(ctx)
	}
	if !s.snapshot.SampledAt.IsZero() && s.src.Now().Sub(s.snapshot.SampledAt) < Every {
		return s.snapshot, nil
	}
	if s.failed != nil && s.src.Now().Sub(s.failedAt) < Every {
		return Snapshot{}, s.failed
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sampleTimeout) // the answer is everyone's
	defer cancel()
	snap, err := s.Sample(ctx)
	s.failed, s.failedAt = err, s.src.Now()
	return snap, err
}

// For is Fresh limited to the igloos of the people reach covers.
func (s *Sampler) For(ctx context.Context, reach Reach) (Snapshot, error) {
	snap, err := s.reached(ctx, reach)
	if err != nil {
		return snap, err
	}
	if reach.Viewer != "" {
		snap = snap.alone(reach.Viewer)
	}
	if len(reach.Barred) > 0 {
		snap = snap.Only(func(id string) bool { return !reach.Barred[id] })
	}
	if reach.Alerts == nil || s.src.Alerts == nil {
		return snap, nil
	}
	open, err := s.src.Alerts(ctx, *reach.Alerts)
	if err != nil {
		return Snapshot{}, fmt.Errorf("live: %w", err)
	}
	return snap.withAlerts(open), nil
}

func (s *Sampler) reached(ctx context.Context, reach Reach) (Snapshot, error) {
	snap, err := s.Fresh(ctx)
	if err != nil || reach.Everywhere {
		return snap, err
	}
	if reach.Owner != "" {
		return snap.Own(reach.Owner), nil
	}
	if len(reach.CostCentres)+len(reach.Groups) == 0 {
		return snap.Only(func(string) bool { return false }), nil
	}
	owners, err := s.src.Owners(ctx, reach)
	if err != nil {
		return Snapshot{}, fmt.Errorf("live: owners in reach: %w", err)
	}
	in := make(map[string]bool, len(owners))
	for _, id := range owners {
		in[id] = true
	}
	return snap.Only(func(id string) bool { return in[id] }), nil
}

// WithDatabase fills in the sources the database answers: igloos, sign-ins,
// the owners inside a reach, alerts and the events feed.
func (src Sources) WithDatabase(q *store.Queries) Sources {
	src.Igloos = q.LiveIgloos
	src.Feed = feedOf(q)
	src.Alerts = func(ctx context.Context, v alerts.Viewer) (alerts.Unresolved, error) { return alerts.Open(ctx, q, v) }
	src.Detail = func(ctx context.Context, igloo pgtype.UUID, since time.Time) (Detail, error) {
		at := pgtype.Timestamptz{Time: since, Valid: true}
		data, err := q.LiveIglooData(ctx, store.LiveIglooDataParams{Since: at, IglooID: igloo})
		if err != nil {
			return Detail{}, err
		}
		sites, err := q.LiveIglooSites(ctx, store.LiveIglooSitesParams{Since: at, IglooID: igloo})
		d := Detail{Data: make([]DataUse, len(data)), Sites: make([]SiteUse, len(sites))}
		for i, r := range data {
			d.Data[i] = DataUse{DataSource: DataSource{Slug: r.Slug, Name: r.Name, Prod: r.Prod}, Mode: r.Mode, Connections: r.Connections}
		}
		for i, r := range sites {
			d.Sites[i] = SiteUse{Site: Site{ID: r.ID.String(), Name: r.Name, Exposure: r.Exposure, State: r.State}, SiteID: r.ID, Requests: r.Requests, Errors: r.Errors}
		}
		return d, err
	}
	src.LoginsSince = func(ctx context.Context, since time.Time) (int, error) {
		n, err := q.LoginsSince(ctx, pgtype.Timestamptz{Time: since, Valid: true})
		return int(n), err
	}
	src.Owners = func(ctx context.Context, reach Reach) ([]string, error) {
		groups, err := uuids(reach.Groups)
		if err != nil {
			return nil, err
		}
		ids, err := q.OwnersInReach(ctx, store.OwnersInReachParams{Everywhere: reach.Everywhere, CostCentres: reach.CostCentres, Groups: groups})
		out := make([]string, len(ids))
		for i, id := range ids {
			out[i] = id.String()
		}
		return out, err
	}
	return src
}

// Detail is what the drawer shows of an igloo's data attachments and sites
// beyond the snapshot: this hour's connections, requests and errors.
type Detail struct {
	Data  []DataUse
	Sites []SiteUse
}

// DataUse is an attached data source and the connections counted this hour.
type DataUse struct {
	DataSource
	Mode        string
	Connections int64
}

// SiteUse is a live site and its requests and errors this hour.
type SiteUse struct {
	Site
	SiteID           pgtype.UUID
	Requests, Errors int64
}

// Detail reads one igloo's drawer detail, with this hour's counts.
func (s *Sampler) Detail(ctx context.Context, igloo pgtype.UUID) (Detail, error) {
	d, err := s.src.Detail(ctx, igloo, s.src.Now().UTC().Truncate(time.Hour))
	for i := range d.Sites {
		if s.src.SiteAddress != nil {
			d.Sites[i].Address = s.src.SiteAddress(ctx, d.Sites[i].Name)
		}
	}
	return d, err
}

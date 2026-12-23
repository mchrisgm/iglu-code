// Package live is the data behind the live operations console (spec §19.5):
// a fast sampler that runs only while a console is open, the snapshot it
// produces, and the deltas sent to each console.
package live

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/alerts"
)

// Igloo is one row of the console's igloos table. The usage fields are nil
// when the container is not running or Proxmox did not say.
type Igloo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Kind    string `json:"kind"`
	Owner   string `json:"owner"`
	OwnerID string `json:"ownerId"`
	// Groups are the owner's groups, primary first (D-311).
	Groups   []Group `json:"groups"`
	Template string  `json:"template"`
	Version  string  `json:"version"`
	Node     string  `json:"node"`
	IP       string  `json:"ip"`
	// Uptime is seconds since the container started; Idle seconds since its
	// owner last used a workspace app.
	Uptime int64 `json:"uptime"`
	Idle   int64 `json:"idle"`
	// CPU is the share of its cores in use; Disk the share of its disk.
	CPU       *float64 `json:"cpu"`
	Memory    *int64   `json:"memory"`
	MemoryMax *int64   `json:"memoryMax"`
	NetIn     *float64 `json:"netIn"`
	NetOut    *float64 `json:"netOut"`
	Disk      *float64 `json:"disk"`
	// Apps are the workspace apps it runs.
	Apps []string `json:"apps"`
	// GPUs is how many it holds, GPU the share of the time they work and
	// GPUMemory the share of their memory in use; nil where its agent cannot say.
	GPUs      int      `json:"gpus"`
	GPU       *float64 `json:"gpu"`
	GPUMemory *float64 `json:"gpuMemory"`
	// DataSources are the data sources attached to it.
	DataSources []DataSource `json:"dataSources"`
	// Sites are the sites it hosts that have not ended.
	Sites []Site `json:"sites"`
	// Jobs are the runs of jobs going on in it now.
	Jobs []JobRun `json:"jobs"`
	// Sessions are the people using it now.
	Sessions []Session `json:"sessions"`
	// Flags.
	Quarantined     bool `json:"quarantined"`
	LegalHold       bool `json:"legalHold"`
	UpdateAvailable bool `json:"updateAvailable"`
	TemplateBlocked bool `json:"templateBlocked"`
	SetupFailed     bool `json:"setupFailed"`
	// Alerts counts its open and acknowledged alerts that the viewer may
	// see, AlertSeverity the worst of them (spec §17); set per viewer by For.
	Alerts        int    `json:"alerts"`
	AlertSeverity string `json:"alertSeverity"`
	// Practice marks a tutorial's short-lived igloo (spec §29.3).
	Practice bool `json:"practice"`
}

// DataSource is a data source attached to an igloo; Prod ones show red.
type DataSource struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	Prod bool   `json:"prod"`
}

// Site is a site an igloo hosts, for its chip: exposure icon, state dot and
// name, opening Address (spec §19.5, §24).
type Site struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Exposure string `json:"exposure"`
	State    string `json:"state"`
	Address  string `json:"address"`
}

// JobRun is a job running in an igloo now: Run names its unit, iglu-job-Run
// (spec §19.5, §23).
type JobRun struct {
	Run   string    `json:"run"`
	Name  string    `json:"name"`
	Since time.Time `json:"since"`
}

// Session is someone using an igloo now. Kind is browser, with App the
// workspace app and Since when the oldest of their connections opened,
// tunnel, with App the port or site the iglu command reaches, ssh, desktop, or
// collaboration, with App what a guest of the owner may do.
type Session struct {
	// ID names a tunnel, an SSH connection, a desktop or a collaboration
	// session, for ending it; a browser session has none.
	ID     string    `json:"id,omitempty"`
	Kind   string    `json:"kind"`
	UserID string    `json:"userId"`
	User   string    `json:"user"`
	App    string    `json:"app"`
	Since  time.Time `json:"since"`
}

// Group is one of an igloo owner's groups.
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Node is one Proxmox node of the header strip.
type Node struct {
	Name      string  `json:"name"`
	Status    string  `json:"status"`
	CPU       float64 `json:"cpu"`
	Cores     float64 `json:"cores"`
	Memory    int64   `json:"memory"`
	MemoryMax int64   `json:"memoryMax"`
	Disk      int64   `json:"disk"`
	DiskMax   int64   `json:"diskMax"`
	// Running counts the igloos running on it.
	Running int `json:"running"`
	NodeState
}

// NodeState is what Iglu does with a node (spec §15.3): active, draining,
// maintenance or offline, empty for a node it has not sampled yet; ToMove is
// how many igloos a draining one still has.
type NodeState struct {
	State  string `json:"state"`
	ToMove int    `json:"toMove"`
}

// Halt is a freeze in force or an emergency stop still running (spec §15.1).
type Halt struct {
	Kind  string `json:"kind"` // freeze or emergency_stop
	Scope string `json:"scope"`
	// Targets counts the groups, templates, users or tags it covers.
	Targets int `json:"targets"`
	// Message is a freeze's text, empty for one on named people: it was
	// written for them.
	Message string `json:"message"`
	// Finished and Total are an emergency stop's igloos so far and in all.
	Finished int `json:"finished"`
	Total    int `json:"total"`
}

// Platform is Iglu's own share of the header strip: its nodes by name, the
// igloos that count against the running limit (0 is no limit), and what is
// halted.
type Platform struct {
	Nodes               map[string]NodeState
	Running, RunningCap int
	Halts               []Halt
}

// Worker is one background worker's health dot: ok, failing (its last pass
// failed), silent (no heartbeat) or standby (no server leads just now).
type Worker struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// History is an igloo's last ten minutes of CPU and memory, oldest first, for
// the sparklines. A console appends each later sample itself.
type History struct {
	CPU    []float64 `json:"cpu"`
	Memory []int64   `json:"memory"`
}

// Header is the console's header strip.
type Header struct {
	Nodes                 []Node   `json:"nodes"`
	Queue                 int      `json:"queue"`
	Workers               []Worker `json:"workers"`
	EgressDeniesPerMinute float64  `json:"egressDeniesPerMinute"`
	LoginsLastHour        int      `json:"loginsLastHour"`
	// Running is held against RunningCap, 0 when there is no limit.
	Running         int    `json:"running"`
	RunningCap      int    `json:"runningCap"`
	BrowserSessions int    `json:"browserSessions"`
	Tunnels         int    `json:"tunnels"`
	SSHSessions     int    `json:"sshSessions"`
	SitesUp         int    `json:"sitesUp"`
	SitesDown       int    `json:"sitesDown"`
	Halts           []Halt `json:"halts"`
	// Alerts counts the open and acknowledged alerts the viewer may see; nil
	// for one who may not read alerts. Set per viewer by For.
	Alerts *alerts.Counts `json:"alerts"`
}

// Snapshot is everything a console shows at one moment.
type Snapshot struct {
	// SampledAt is when Proxmox was last asked.
	SampledAt time.Time          `json:"sampledAt"`
	Header    Header             `json:"header"`
	Igloos    []Igloo            `json:"igloos"`
	History   map[string]History `json:"history"`
}

// Only keeps the igloos whose owner may be seen: a role limited to some cost
// centres or groups sees only theirs (spec §19.5). The header has no people
// in it and stays whole.
func (s Snapshot) Only(owner func(id string) bool) Snapshot {
	out := s
	out.Igloos = make([]Igloo, 0, len(s.Igloos))
	out.History = make(map[string]History, len(s.History))
	for _, ig := range s.Igloos {
		if owner(ig.OwnerID) {
			out.Igloos = append(out.Igloos, ig)
			out.History[ig.ID] = s.History[ig.ID]
		}
	}
	return out
}

// withAlerts is the snapshot with a viewer's alerts on it.
func (s Snapshot) withAlerts(open alerts.Unresolved) Snapshot {
	s.Header.Alerts = &open.All
	s.Igloos = slices.Clone(s.Igloos)
	for i := range s.Igloos {
		c := open.Igloos[s.Igloos[i].ID]
		s.Igloos[i].Alerts, s.Igloos[i].AlertSeverity = c.Total(), c.Worst()
	}
	return s
}

// Own is the owners' live view of the snapshot: only their igloos, without
// the host header, nodes or addresses, which are the operators' (spec §19.5).
func (s Snapshot) Own(owner string) Snapshot {
	out := s.Only(func(id string) bool { return id == owner })
	out.Header = Header{Nodes: []Node{}, Workers: []Worker{}, Halts: []Halt{}}
	for i := range out.Igloos {
		out.Igloos[i].Node, out.Igloos[i].IP = "", ""
	}
	return out.alone(owner)
}

// alone leaves other people's sessions out of owner's igloos: support access
// that is a security investigation is kept from them (spec §20).
func (s Snapshot) alone(owner string) Snapshot {
	s.Igloos = slices.Clone(s.Igloos)
	for i, ig := range s.Igloos {
		if ig.OwnerID == owner {
			s.Igloos[i].Sessions = slices.DeleteFunc(slices.Clone(ig.Sessions), func(p Session) bool { return p.UserID != owner })
		}
	}
	return s
}

// Delta is what changed between two snapshots a console saw: only the
// changed fields of each igloo, new and gone igloos, and the header fields
// that changed (spec §19.5).
type Delta struct {
	SampledAt time.Time                  `json:"sampledAt"`
	Igloos    map[string]map[string]any  `json:"igloos,omitempty"`
	Added     []Igloo                    `json:"added,omitempty"`
	Removed   []string                   `json:"removed,omitempty"`
	Header    map[string]json.RawMessage `json:"header,omitempty"`
}

// Empty reports whether nothing changed.
func (d Delta) Empty() bool {
	return len(d.Igloos) == 0 && len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Header) == 0
}

// Diff returns what changed from prev to next.
func Diff(prev, next Snapshot) Delta {
	d := Delta{SampledAt: next.SampledAt}
	before := make(map[string]Igloo, len(prev.Igloos))
	for _, ig := range prev.Igloos {
		before[ig.ID] = ig
	}
	seen := make(map[string]bool, len(next.Igloos))
	for _, ig := range next.Igloos {
		seen[ig.ID] = true
		old, ok := before[ig.ID]
		if !ok {
			d.Added = append(d.Added, ig)
			continue
		}
		if changed := changedFields(old, ig); len(changed) > 0 {
			if d.Igloos == nil {
				d.Igloos = map[string]map[string]any{}
			}
			d.Igloos[ig.ID] = changed
		}
	}
	for _, ig := range prev.Igloos {
		if !seen[ig.ID] {
			d.Removed = append(d.Removed, ig.ID)
		}
	}
	slices.Sort(d.Removed)
	was := fields(prev.Header)
	for key, v := range fields(next.Header) {
		if !bytes.Equal(was[key], v) {
			if d.Header == nil {
				d.Header = map[string]json.RawMessage{}
			}
			d.Header[key] = v
		}
	}
	return d
}

func changedFields(a, b Igloo) map[string]any {
	was, now := fields(a), fields(b)
	out := map[string]any{}
	for key, v := range now {
		if !bytes.Equal(was[key], v) {
			out[key] = v
		}
	}
	return out
}

// fields is v's JSON fields by name, so any field added to a type is diffed
// without code here.
func fields(v any) map[string]json.RawMessage {
	raw, _ := json.Marshal(v) // plain structs of strings and numbers: never fails
	var out map[string]json.RawMessage
	_ = json.Unmarshal(raw, &out)
	return out
}

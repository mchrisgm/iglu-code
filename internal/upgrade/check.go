// Package upgrade moves Iglu itself to another release and back (spec §15.4).
// `iglu-admin upgrade` of the new release does the work, on each server's
// host; Admin → Upgrades shows what it found and did.
//
// Everything here runs before the release's own migrations have: it may use
// only the tables and columns that the release before has too.
package upgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/releasenotes"
)

// Report is what a release means for this Iglu.
type Report struct {
	Version   string    `json:"version"`
	CheckedAt time.Time `json:"checked_at"`
	Servers   []Server  `json:"servers"`
	// Notes are those of the releases since the oldest server's.
	Notes []Note `json:"notes"`
	// Steps are what an admin has to do by hand, since then too.
	Steps []Step `json:"steps"`
	// Migrations are those the database does not have yet.
	Migrations []store.Migration `json:"migrations"`
	Agents     []Agent           `json:"agents"`
	Templates  []Template        `json:"templates"`
	Nodes      []Node            `json:"nodes"`
	// Problems keep the release from being installed.
	Problems []string `json:"problems"`
}

// Server is a running Iglu server.
type Server struct {
	Host    string `json:"host"`
	Version string `json:"version"`
}

// Note is a release note.
type Note struct {
	Version string `json:"version"`
	Title   string `json:"title"`
	Body    string `json:"body"`
}

// Step is something to do by hand when upgrading to a release.
type Step struct {
	Version string `json:"version" yaml:"version"`
	Step    string `json:"step" yaml:"step"`
}

// Agent is an agent that igloos run. One that is not supported works only for
// what the release still knows of it (docs/compatibility.md).
type Agent struct {
	Version   string `json:"version"`
	Protocol  int    `json:"protocol"`
	Supported bool   `json:"supported"`
	Igloos    int    `json:"igloos"`
}

// Template is a template version that igloos can be made from.
type Template struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	// Agent is the one it was built with, "" when the build did not say.
	Agent string `json:"agent"`
	// Supported is what igloos with the same agent say; unknown without any.
	Supported *bool `json:"supported,omitempty"`
}

// Node is a Proxmox node that runs iglu-hostd.
type Node struct {
	Node  string `json:"node"`
	Hostd string `json:"hostd"`
}

// Check finds out what version means for the Iglu that uses the database. It
// changes nothing.
func Check(ctx context.Context, pool *pgxpool.Pool, version string) (Report, error) {
	r := Report{Version: version, CheckedAt: time.Now().UTC(), Servers: []Server{}, Notes: []Note{}, Steps: []Step{}, Migrations: []store.Migration{},
		Agents: []Agent{}, Templates: []Template{}, Nodes: []Node{}, Problems: []string{}}
	if err := r.running(ctx, pool); err != nil {
		return r, err
	}
	if err := r.components(ctx, store.New(pool)); err != nil {
		return r, err
	}
	all, err := store.Migrations(ctx, pool)
	if err != nil {
		return r, err
	}
	auto, err := store.AutoMigrate(ctx, pool)
	if err != nil {
		return r, err
	}
	r.judge(all, auto)
	notes, err := learning.Notes()
	if err != nil {
		return r, err
	}
	steps, err := parseSteps(releasenotes.Steps)
	r.since(notes, steps)
	return r, err
}

// running finds the servers that run now.
func (r *Report) running(ctx context.Context, pool *pgxpool.Pool) error {
	all, err := servers.New(pool, "").List(ctx)
	if err != nil {
		return err
	}
	for _, s := range all {
		if !s.Lost {
			r.Servers = append(r.Servers, Server{s.Host, s.Version})
		}
	}
	return nil
}

// components are the parts of Iglu that are upgraded later than the servers.
func (r *Report) components(ctx context.Context, q *store.Queries) error {
	agents, err := q.AgentVersions(ctx)
	if err != nil {
		return err
	}
	for _, a := range agents {
		r.Agents = append(r.Agents, Agent{a.AgentVersion, int(a.AgentProtocol), agentapi.Supported(int(a.AgentProtocol)), int(a.Igloos)})
	}
	templates, err := q.UpgradeTemplates(ctx)
	if err != nil {
		return err
	}
	for _, t := range templates {
		out := Template{ID: t.ID, Version: t.Version, Agent: t.AgentVersion}
		if t.Protocol >= 0 {
			ok := agentapi.Supported(int(t.Protocol))
			out.Supported = &ok
		}
		r.Templates = append(r.Templates, out)
	}
	nodes, err := q.UpgradeNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		r.Nodes = append(r.Nodes, Node{n.Node, n.HostdVersion})
	}
	return nil
}

// judge finds what is pending, and what would break a server that runs now:
// the others go on with the new schema, and this one may have to go back.
func (r *Report) judge(all []store.Migration, auto bool) {
	for _, m := range all {
		if !m.Applied {
			r.Migrations = append(r.Migrations, m)
		}
	}
	for _, s := range r.Servers {
		r.Problems = append(r.Problems, r.breaks(s)...)
	}
	if len(r.Migrations) > 0 && !auto {
		r.Problems = append(r.Problems, "The setting system.auto_migrate is off, so the new server would not start. Turn it on, or apply the migrations yourself.")
	}
	if !release.Newer(r.Version, "") {
		r.Problems = append(r.Problems, fmt.Sprintf("This iglu-admin says it is %q and not which release it came with, so it cannot be compared with what runs. Build it as docs/admin/upgrading.md says.", r.Version))
		return
	}
	for _, s := range r.Servers {
		if release.Newer(s.Version, r.Version) {
			r.Problems = append(r.Problems, fmt.Sprintf("%s already runs %s, which is newer. Use iglu-admin upgrade rollback to go back.", s.Host, s.Version))
		}
	}
}

// breaks says which pending migrations take away what a server still uses.
func (r *Report) breaks(s Server) (out []string) {
	for _, m := range r.Migrations {
		if m.Needs != "" && release.Newer(m.Needs, s.Version) {
			out = append(out, fmt.Sprintf("The migration %s takes away what %s still uses, and %s runs that. Upgrade every server to %s or a later release before this one first.", m.Name, s.Version, s.Host, m.Needs))
		}
	}
	return out
}

// since keeps the notes and steps of the releases the oldest server lacks.
func (r *Report) since(notes []learning.Note, steps []Step) {
	oldest := r.Version
	for _, s := range r.Servers {
		if release.Newer(oldest, s.Version) {
			oldest = s.Version
		}
	}
	missing := func(v string) bool { return release.Newer("v"+v, oldest) }
	for _, n := range notes {
		if missing(n.Version) {
			r.Notes = append(r.Notes, Note{n.Version, n.Title, n.Body})
		}
	}
	for _, s := range steps {
		if missing(s.Version) {
			r.Steps = append(r.Steps, s)
		}
	}
}

func parseSteps(src []byte) ([]Step, error) {
	var out []Step
	d := yaml.NewDecoder(bytes.NewReader(src))
	d.KnownFields(true)
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("upgrade steps: %w", err)
	}
	for i, s := range out {
		if !release.Newer("v"+s.Version, "") || s.Step == "" {
			return nil, fmt.Errorf("upgrade step %d: a version such as 1.3.0 and a step are required", i)
		}
	}
	return out, nil
}

// Save keeps the report for Admin → Upgrades.
func (r Report) Save(ctx context.Context, pool *pgxpool.Pool) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return store.New(pool).SaveUpgradeCheck(ctx, store.SaveUpgradeCheckParams{Version: r.Version, ReportJson: raw})
}

// Saved is the report that was saved last, or nil without one.
func Saved(ctx context.Context, pool *pgxpool.Pool) (*Report, error) {
	raw, err := store.New(pool).LatestUpgradeCheck(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Alone says whether no other server than the one at host serves people.
func (r Report) Alone(host string) bool {
	return !slices.ContainsFunc(r.Servers, func(s Server) bool { return s.Host != host })
}

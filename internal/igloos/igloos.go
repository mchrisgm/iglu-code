// Package igloos keeps igloo records in step with their containers on
// Proxmox (spec §12): container ids, and the recovery pass at startup.
package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// vmidKey names the advisory lock that serialises container id allocation:
// "iglvmid" in ASCII.
const vmidKey int64 = 0x69676c766d6964

// StuckAfter is how long an igloo may sit in a transitional state before
// recovery gives up on it (spec §12.1).
const StuckAfter = 15 * time.Minute

// ErrNoVMID means every container id in cluster.pve_vmid_range is taken.
var ErrNoVMID = errors.New("no free container id is left in cluster.pve_vmid_range")

// Service manages igloo records against Proxmox.
type Service struct {
	pool  *pgxpool.Pool
	pve   proxmox.API
	audit *audit.Log
	keys  *keyring.Keyring
	// First and Last bound the container ids igloos may use.
	First, Last int
	// oldestBackup is a time.Time: what MeasureBackups last found.
	oldestBackup atomic.Value
	Now          func() time.Time
	// Queued, if set, is called after an igloo is queued, so a provisioner
	// takes it at once.
	Queued func()
	// Enrolled, if set, is called after an igloo enrols, so its first
	// configure starts at once.
	Enrolled func()
	// EndSites, if set, ends an igloo's hosted sites before it is deleted or
	// once it was handed over, so their names go on cooldown (spec §24.6).
	// Their owner is told why.
	EndSites func(ctx context.Context, igloo pgtype.UUID, why string) error
	// Dial reaches an igloo's agent (DialAgent outside tests and mock mode).
	Dial Dialer
	// Exposed, if set, says whether a started igloo's firewall lets through
	// what it must not.
	Exposed func(ctx context.Context, igloo netip.Addr) bool
	// BaseURL is Iglu's own address, for the deep links editors open
	// (spec §12.20).
	BaseURL string
	// Internal is Iglu's address on the igloo network, where igloos reach the
	// egress proxy; unset, agents are given no proxy.
	Internal netip.Addr
	// Servers are the Iglu servers' own addresses there, when several share
	// Internal (spec §15.3).
	Servers []netip.Addr
	// Settings, if set, gives global settings; unset, their defaults apply.
	Settings interface {
		Decode(key string, into any) error
	}
	// Entitlements, if set, gives owners' entitlements for the agent
	// configuration; unset, their defaults apply.
	Entitlements Entitlements
	// Repos, if set, says which repositories an owner may clone and how.
	Repos RepoSource
	// ProgressEvery is how often a running clone's progress is read; unset,
	// every two seconds.
	ProgressEvery time.Duration
	// Secrets, if set, reads the catalogue secrets igloos get (spec §12.10);
	// unset, igloos get none.
	Secrets *secrets.Delivery
	// Data, if set, is the data broker igloos' helpers call (spec §8.6).
	Data *datasources.Broker
	// Drives, if set, mounts igloos' network drives on their node before
	// each start and releases their own mounts after each stop (spec §8.5).
	Drives *datasources.Drives
	// Personal, if set with Secrets, reads owners' personal secrets.
	Personal *secrets.Personal
	// Starters, if set, are the initial commits projects owe their new
	// repositories, made in the first running igloo of the project (spec
	// §10.1).
	Starters Starters
	// Notices, if set, tells owners about igloos that are ready or broke,
	// and clones that failed.
	Notices interface {
		Send(ctx context.Context, users []string, n notify.Notice) (int, error)
		SendOnce(ctx context.Context, key string, users []string, n notify.Notice) (bool, error)
	}
	// Admins, if set, lists who is told of platform trouble, such as a full
	// igloo subnet (spec §7.1).
	Admins func(ctx context.Context) ([]string, error)
	// Frozen, if set, returns the message of a freeze in force that covers an
	// owner's igloo made from a template, or "" (spec §15.1).
	Frozen func(ctx context.Context, owner pgtype.UUID, template string) (string, error)
	// Budget, if set, returns why a used-up budget blocks an owner's new
	// starts billed to group, or "" (spec §14.4).
	Budget func(ctx context.Context, owner, group pgtype.UUID) (string, error)
	// Encrypted, if set, says whether encrypted storage is required, and which
	// nodes' storage of this name was found so in the last 7 days (spec §18).
	Encrypted func(ctx context.Context, q *store.Queries, storage string) (required bool, nodes []string, err error)
	// KeptAwake, if set, says whether a hosted site keeps an igloo from its
	// idle stop (spec §24.5); unset, a shared one set to does.
	KeptAwake func(ctx context.Context, igloo pgtype.UUID) (bool, error)
	// agentWait is how long Iglu waits for an agent that has just started to
	// answer, asking every retry.
	agentWait, retry time.Duration
	// firewallWait is how long Proxmox may take until it applies a new igloo's
	// firewall rules: it does so every 10 seconds, later on a busy node.
	firewallWait time.Duration
	// setupWake says that a repository's setup can go on, and setupBegan when
	// this server began to look after them.
	setupWake  chan struct{}
	setupBegan time.Time
	// Updates are the agent and iglu-hostd that came with this Iglu (spec
	// §15.4); unset, there is nothing to roll out.
	Updates Updates
	// drillWake says that someone asked for a restore drill, and publishWake
	// that there is work on a team template.
	drillWake, publishWake chan struct{}
	// Groups are the groups people are in, and Barriers, if set, what keeps
	// them apart, for team templates (spec §12.16).
	Groups   *groups.Service
	Barriers *barriers.Service
	// TemplateKey makes the key that igloos of a team template enrol with.
	TemplateKey func() string
	// gpuWake says that an admin chose another use for a graphics card.
	gpuWake chan struct{}
	// graphs keeps containers' statistics for a minute, disk the work
	// folders' usage for ten (spec §19.3).
	graphs expiring[graphKey, []proxmox.RRDPoint]
	disk   expiring[pgtype.UUID, agentapi.DiskUsage]
	// actions counts igloo actions still working in the background.
	actions sync.WaitGroup
}

// New returns a Service for the given container id range. keys seal the
// tokens Iglu presents to agents.
func New(pool *pgxpool.Pool, pve proxmox.API, log *audit.Log, keys *keyring.Keyring, first, last int) *Service {
	return &Service{
		pool: pool, pve: pve, audit: log, keys: keys, First: first, Last: last, Now: time.Now,
		Dial: DialAgent, agentWait: time.Minute, retry: 2 * time.Second, firewallWait: 30 * time.Second, setupWake: make(chan struct{}, 1), drillWake: make(chan struct{}, 1), publishWake: make(chan struct{}, 1), gpuWake: make(chan struct{}, 1), TemplateKey: randomToken,
	}
}

// AllocateVMID gives an igloo the lowest container id in the range that no
// igloo holds and no guest on the cluster uses. One allocation runs at a time
// across every Iglu instance, and the cluster is asked inside that lock, so
// two igloos never get the same id (spec §12.1).
func (s *Service) AllocateVMID(ctx context.Context, iglooID pgtype.UUID) (int, error) {
	return s.holdVMID(ctx, func(q *store.Queries, vmid int32) error {
		n, err := q.SetIglooVMID(ctx, store.SetIglooVMIDParams{ID: iglooID, Vmid: vmid})
		if err == nil && n == 0 {
			err = fmt.Errorf("igloo %s already has a container id, or does not exist", iglooID.String())
		}
		return err
	})
}

// holdVMID finds the lowest free container id and has record keep it.
func (s *Service) holdVMID(ctx context.Context, record func(q *store.Queries, vmid int32) error) (int, error) {
	var vmid int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", vmidKey); err != nil {
			return err
		}
		q := store.New(tx)
		held, err := q.UsedVMIDs(ctx, store.UsedVMIDsParams{First: int32(s.First), Last: int32(s.Last)}) //nolint:gosec // the range is checked to fit Proxmox ids
		if err != nil {
			return err
		}
		guests, err := s.pve.Resources(ctx, "vm")
		if err != nil {
			return err
		}
		taken := make(map[int]bool, len(held)+len(guests))
		for _, id := range held {
			taken[int(id)] = true
		}
		for _, g := range guests {
			taken[g.VMID] = true
		}
		for id := s.First; id <= s.Last; id++ {
			if !taken[id] {
				vmid = id
				break
			}
		}
		if vmid == 0 {
			return ErrNoVMID
		}
		return record(q, int32(vmid)) //nolint:gosec // within the range above
	})
	if err != nil {
		return 0, err
	}
	return vmid, nil
}

// Report is what one recovery pass found.
type Report struct {
	// Orphans are containers tagged iglu that no igloo owns.
	Orphans []proxmox.Resource
	// Missing are igloos whose container is gone; Stuck sat in a transitional
	// state too long. Both are now in error.
	Missing, Stuck []string
}

// Recover compares the cluster with the igloo records once, at startup
// (spec §12.1): it records orphans, puts igloos whose container is missing
// in error, and does the same for igloos stuck in a transitional state for
// over 15 minutes, which the reconcile loop then keeps checking. It never
// deletes a container.
func (s *Service) Recover(ctx context.Context) (Report, error) {
	var r Report
	guests, err := s.pve.Resources(ctx, "vm")
	if err != nil {
		return r, err
	}
	q := store.New(s.pool)
	held, err := q.UsedVMIDs(ctx, store.UsedVMIDsParams{First: 100, Last: 999999999})
	if err != nil {
		return r, err
	}
	owned := map[int]bool{}
	for _, id := range held {
		owned[int(id)] = true
	}
	onCluster := map[int]bool{}
	var orphanIDs []int32
	for _, g := range guests {
		onCluster[g.VMID] = true
		if !tagged(g.Tags) || owned[g.VMID] {
			continue
		}
		r.Orphans = append(r.Orphans, g)
		orphanIDs = append(orphanIDs, int32(g.VMID))                                                                                                   //nolint:gosec // Proxmox ids fit
		if err := q.UpsertIglooOrphan(ctx, store.UpsertIglooOrphanParams{Vmid: int32(g.VMID), Node: g.Node, Name: g.Name, Tags: g.Tags}); err != nil { //nolint:gosec // Proxmox ids fit
			return r, err
		}
	}
	if err := q.DeleteIglooOrphansExcept(ctx, orphanIDs); err != nil {
		return r, err
	}
	for _, g := range r.Orphans {
		slog.Warn("a container tagged iglu belongs to no igloo; Iglu leaves it alone", "event", "igloo.orphan_container", "vmid", g.VMID, "node", g.Node, "name", g.Name)
	}

	live, err := q.IgloosWithContainers(ctx)
	if err != nil {
		return r, err
	}
	for _, ig := range live {
		if onCluster[int(ig.Vmid)] {
			continue
		}
		ok, err := s.fail(ctx, ig.ID, ig.Status, containerMissing, "container_missing")
		if err != nil {
			return r, err
		}
		if ok {
			r.Missing = append(r.Missing, ig.ID.String())
		}
	}

	r.Stuck, err = s.failStuck(ctx)
	return r, err
}

// stuckLimit is how long an igloo may sit in a transitional state with no
// progress before nothing can still be working on it: the longest single
// step, an action's StuckAfter or the agent installing languages during a
// build, and a minute for that work to record its own outcome first.
const stuckLimit = max(StuckAfter, agentapi.RuntimesTimeout) + time.Minute

// failStuck puts in error the igloos that sat in a transitional state for over
// stuckLimit.
func (s *Service) failStuck(ctx context.Context) ([]string, error) {
	stuck, err := store.New(s.pool).StuckIgloos(ctx, pgtype.Timestamptz{Time: s.Now().Add(-stuckLimit), Valid: true})
	if err != nil {
		return nil, err
	}
	var failed []string
	for _, ig := range stuck {
		ok, err := s.fail(ctx, ig.ID, ig.Status, fmt.Sprintf("stuck %s for over 15 minutes", ig.Status), "stuck")
		if err != nil {
			return failed, err
		}
		if ok {
			failed = append(failed, ig.ID.String())
		}
	}
	return failed, nil
}

// fail puts an igloo in error, or back where it is unharmed, with an event and
// an audit record in the same transaction. It does nothing if the igloo's status has moved on.
func (s *Service) fail(ctx context.Context, id pgtype.UUID, was, reason, code string) (bool, error) {
	now := ""
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		if now, err = markError(ctx, q, id, reason, was); err != nil || now == "" {
			return err
		}
		data, _ := json.Marshal(map[string]string{"from": was, "reason": code})
		if err := q.InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: id, Kind: "recovery.error", DataJson: data}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, audit.Event{
			Action: "igloo.recover", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
			Details: map[string]any{"from": was, "to": now, "reason": code},
		})
	})
	if err != nil {
		return false, err
	}
	if now != "" && now != "saved" { // an archiving cut short is nothing its owner asked for
		s.failed(ctx, id, now, reason)
	}
	return now != "", nil
}

// tagged reports whether a guest carries the iglu tag. Proxmox separates
// tags with semicolons; commas and spaces are accepted when setting them.
func tagged(tags string) bool {
	for _, t := range strings.FieldsFunc(tags, func(r rune) bool { return r == ';' || r == ',' || r == ' ' }) {
		if t == "iglu" {
			return true
		}
	}
	return false
}

// Orphan is a container tagged iglu that no igloo owns.
type Orphan struct {
	VMID                int
	Node, Name, Tags    string
	FirstSeen, LastSeen time.Time
}

// Orphans lists the containers the last recovery pass found unowned.
func (s *Service) Orphans(ctx context.Context) ([]Orphan, error) {
	rows, err := store.New(s.pool).IglooOrphans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Orphan, len(rows))
	for i, r := range rows {
		out[i] = Orphan{VMID: int(r.Vmid), Node: r.Node, Name: r.Name, Tags: r.Tags, FirstSeen: r.FirstSeen.Time, LastSeen: r.LastSeen.Time}
	}
	return out, nil
}

// Counts is how many igloos are in each status, made from each template
// version and running each agent version, for /metrics (spec §19.2).
func (s *Service) Counts(ctx context.Context) (metrics.State, error) {
	q := store.New(s.pool)
	out := metrics.State{Igloos: map[string]int{}, Agents: map[string]int{}}
	statuses, err := q.IglooStatusCounts(ctx)
	if err != nil {
		return out, err
	}
	for _, r := range statuses {
		out.Igloos[r.Status] = int(r.Igloos)
	}
	templates, err := q.IglooTemplateCounts(ctx)
	if err != nil {
		return out, err
	}
	for _, r := range templates {
		out.Templates = append(out.Templates, metrics.TemplateCount{Template: r.TemplateID, Version: r.TemplateVersion, Igloos: int(r.Igloos)})
	}
	agents, err := q.AgentVersions(ctx)
	if err != nil {
		return out, err
	}
	for _, r := range agents {
		out.Agents[r.AgentVersion] = int(r.Igloos)
	}
	return out, nil
}

// Versions says which agent versions igloos run, with how many run each, and
// each template's code-server version (spec §19.1, System status).
func (s *Service) Versions(ctx context.Context) ([]store.AgentVersionsRow, []store.TemplateCodeServersRow, error) {
	q := store.New(s.pool)
	agents, err := q.AgentVersions(ctx)
	if err != nil {
		return nil, nil, err
	}
	templates, err := q.TemplateCodeServers(ctx)
	return agents, templates, err
}

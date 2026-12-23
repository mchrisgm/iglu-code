// Package hosting hosts web apps and sites from igloos on the firm's LAN
// (spec §24): sites and their web names, what each may be shown to (always
// within its igloo's settings), and the edge router that serves them.
package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// Settings reads global settings.
type Settings interface {
	Decode(key string, into any) error
}

// GroupRef is a group a person counts as a member of.
type GroupRef struct{ ID, Name string }

// Notice is something to tell a site's owner.
type Notice struct {
	Kind, Title, Body, Link string
}

// Service keeps hosted sites.
type Service struct {
	pool     *pgxpool.Pool
	Settings Settings
	// Entitlements are a person's merged policy values, by key.
	Entitlements func(ctx context.Context, userID string) (map[string]json.RawMessage, error)
	// Groups are the groups a person counts as a member of, built-in ones
	// included.
	Groups func(ctx context.Context, userID string) ([]GroupRef, error)
	// Barred says whether an information barrier stands between a site's
	// owner and a viewer (spec §5.9); nil means there are no barriers.
	// A crossing to one of sites opens it.
	Barred func(ctx context.Context, owner, viewer string, sites ...string) (bool, error)
	// Blocked records an attempt a barrier stopped: actor tried to reach
	// other through a site (spec §5.9). Nil records nothing.
	Blocked func(ctx context.Context, actor, other, purpose string)
	// DataCap is the widest ig's sites may be shared under the rules of the
	// data sources attached to it, and the source that says so; "" is no cap
	// (spec §8.3). Nil means there is no data.
	DataCap func(ctx context.Context, ig store.Igloo) (exposure, source string, err error)
	// DLP is owner's warn-only scan of files being published (spec §24.2);
	// nil, or a nil scan, checks nothing.
	DLP func(ctx context.Context, owner string) (func(name string, body []byte) []downloads.Finding, error)
	// Ask sends files to be published to the download approvers, for an igloo
	// whose downloads need approval; nil refuses them.
	Ask func(ctx context.Context, ask downloads.Ask, stage downloads.Stage) (downloads.Request, error)
	// Passed lists the tutorials a person has passed, for
	// hosting.require_tutorials; nil passes none.
	Passed func(ctx context.Context, userID string) ([]string, error)
	// Budgeted says whether a budget pays for what is billed to group, which
	// an always-on igloo needs (spec §24.5); nil never does.
	Budgeted func(ctx context.Context, group pgtype.UUID) (bool, error)
	// Budget is why a used-up budget holds owner's igloos billed to group, or
	// "" (spec §14.4); nil never does.
	Budget func(ctx context.Context, owner, group pgtype.UUID) (string, error)
	Audit  *audit.Log
	// Notify tells users something; nil tells nobody.
	Notify  func(ctx context.Context, users []string, n Notice)
	Now     func() time.Time
	logs    accessLogs
	traffic traffic
	// generation moves on with every change, so the edge rebuilds its routes.
	generation atomic.Int64
	// Plain and Port shape site addresses for mock mode: http, and the
	// edge's own port. On the LAN sites are https on the default port.
	Plain bool
	Port  string
	// Keys seals published snapshots' files (spec §24.2).
	Keys  Sealer
	snaps snapshots
	// Health asks a live site's health path; nil uses HealthCheck.
	Health  func(ctx context.Context, site store.Site, ig store.Igloo) error
	checked time.Time
	touched workers.Bell
	// Everywhere reads a site's last n requests to any server, newest first
	// (spec §15.3); false while this one is alone and has them in memory. Nil
	// is alone for good.
	Everywhere func(ctx context.Context, site pgtype.UUID, n int) ([]Request, bool, error)
}

// New returns a Service over pool.
func New(pool *pgxpool.Pool, settings Settings) *Service {
	return &Service{pool: pool, Settings: settings, Now: time.Now}
}

// Errors the API maps to answers.
var (
	ErrNotFound = errors.New("hosting: no such site")
)

// Refusal is a change the rules do not allow, in words for the person.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

func refuse(code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Process is a managed site process (spec §24.2): argv, not a shell line.
type Process struct {
	Argv    []string          `json:"argv"`
	Workdir string            `json:"workdir,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// Audience names who may open an iglu_users site.
type Audience struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

// Draft is a site as its owner wants it.
type Draft struct {
	Name          string
	Type          string
	Port          int
	Folder        string
	Process       *Process
	Exposure      string
	Audience      Audience
	ExpiresAt     *time.Time
	KeepAwake     bool
	WakeOnRequest bool
	HealthPath    string
	PassIdentity  bool
	AllowEmbed    bool
	CSPSources    []string
	// IncludeCollaborators opens a private site to the igloo's project too.
	IncludeCollaborators bool
	// IndexFile and NoFallback are a static site's (spec §24.2); "" is index.html.
	IndexFile  string
	NoFallback bool
}

// Site is a hosted site with its address and its igloo's limits.
type Site struct {
	store.Site
	Address string
	// Exposure is the narrower of the site's own and what its igloo allows now.
	Effective string
	Audience  Audience
	Process   *Process
	CSP       []string
	// Warnings are the DLP matches of the publish that made this answer.
	Warnings []downloads.Finding
}

// sitesLock is the first key of the advisory lock taken per owner.
const sitesLock = 0x1961_0024

// workRoot is where a static folder must be (spec §24.2).
const workRoot = "/home/dev/work"

// Of lists the igloo's sites and what its settings allow them.
func (s *Service) Of(ctx context.Context, iglooID pgtype.UUID) ([]Site, Limits, error) {
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, iglooID)
	if err != nil {
		return nil, Limits{}, err
	}
	l, err := s.limits(ctx, q, ig)
	if err != nil {
		return nil, Limits{}, err
	}
	rows, err := q.SitesOfIgloo(ctx, iglooID)
	out := make([]Site, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.view(r, l.MaxExposure))
	}
	return out, l, err
}

// Get returns one site that has not ended.
func (s *Service) Get(ctx context.Context, id string) (Site, Limits, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Site{}, Limits{}, ErrNotFound
	}
	q := store.New(s.pool)
	row, err := q.SiteByID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.EndedAt.Valid {
		return Site{}, Limits{}, ErrNotFound
	}
	if err != nil {
		return Site{}, Limits{}, err
	}
	ig, err := q.IglooByID(ctx, row.IglooID)
	if err != nil {
		return Site{}, Limits{}, err
	}
	l, err := s.limits(ctx, q, ig)
	return s.view(row, l.MaxExposure), l, err
}

func (s *Service) view(r store.Site, max string) Site {
	v := Site{Site: r, Address: s.Address(r.Name), Effective: narrower(r.Exposure, max), Audience: Audience{Users: []string{}, Groups: []string{}}, CSP: []string{}}
	_ = json.Unmarshal(r.AudienceJson, &v.Audience) // written by this package
	_ = json.Unmarshal(r.CspSources, &v.CSP)
	if len(r.ProcessJson) > 0 {
		v.Process = &Process{}
		_ = json.Unmarshal(r.ProcessJson, v.Process)
	}
	return v
}

// Create hosts a new site from the owner's igloo (spec §24.6).
func (s *Service) Create(ctx context.Context, by audit.Actor, iglooID pgtype.UUID, d Draft) (Site, error) {
	var out Site
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		ig, err := q.IglooByID(ctx, iglooID)
		if err != nil {
			return err
		}
		// One owner's sites are counted one change at a time (hosting.max_sites).
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", sitesLock, ig.OwnerID.String()); err != nil {
			return err
		}
		l, err := s.limits(ctx, q, ig)
		if err != nil {
			return err
		}
		if l.MaxSites <= l.Sites {
			return refuse("max_sites", "You have %d of the %d sites your policies allow. End one to host another.", l.Sites, l.MaxSites)
		}
		if err := teamRoom(ctx, q, ig.BillingGroupID); err != nil {
			return err
		}
		row, err := s.check(ctx, q, ig, l, store.Site{}, d)
		if err != nil {
			return err
		}
		row.State = initialState(ig.Status, row.Type)
		created, err := q.InsertSite(ctx, store.InsertSiteParams{
			IglooID: ig.ID, OwnerID: ig.OwnerID, Name: row.Name, Type: row.Type, Port: row.Port, Folder: row.Folder, RelayPort: row.RelayPort,
			StaticPort: row.StaticPort, ProcessJson: row.ProcessJson, Exposure: row.Exposure, AudienceJson: row.AudienceJson, ExpiresAt: row.ExpiresAt,
			KeepAwake: row.KeepAwake, WakeOnRequest: row.WakeOnRequest, HealthPath: row.HealthPath, PassIdentity: row.PassIdentity,
			AllowEmbed: row.AllowEmbed, CspSources: row.CspSources, State: row.State, IncludeCollaborators: row.IncludeCollaborators, IndexFile: row.IndexFile, SpaFallback: row.SpaFallback,
		})
		if err != nil {
			return err
		}
		if err := q.DeleteSiteRedirect(ctx, created.Name); err != nil { // a redirect of this owner's that gave way
			return err
		}
		out = s.view(created, l.MaxExposure)
		return s.record(ctx, tx, by, "site.create", created, map[string]any{"name": created.Name, "type": created.Type, "igloo": ig.ID.String(),
			"port": created.Port.Int32, "folder": created.Folder.String, "exposure": created.Exposure, "expires_at": created.ExpiresAt})
	})
	if err == nil {
		s.Touch()
	}
	return out, err
}

// teamRoom refuses a new site when a pooled sites limit up the billing
// group's chain is full (spec §5.8). The quotas stay locked for the rest of
// q's transaction, so two sites cannot both take the last place.
func teamRoom(ctx context.Context, q *store.Queries, group pgtype.UUID) error {
	if !group.Valid {
		return nil
	}
	chain, err := q.QuotaChain(ctx, group)
	if err != nil {
		return err
	}
	for _, c := range chain {
		if !c.GroupQuota.Sites.Valid {
			continue
		}
		used, err := q.GroupQuotaUsage(ctx, c.GroupQuota.GroupID)
		if err != nil {
			return err
		}
		if used.Sites >= c.GroupQuota.Sites.Int32 {
			return refuse("team_sites", "%s is using %d of its %d pooled hosted sites. End one to host another.", c.GroupName, used.Sites, c.GroupQuota.Sites.Int32)
		}
	}
	return nil
}

// initialState is a new site's state: a snapshot waits for its first
// version, a live site for its igloo.
func initialState(igloo, typ string) string {
	switch {
	case typ == "static_snapshot":
		return "starting"
	case igloo == "running":
		return "starting"
	default:
		return "asleep"
	}
}

// Update changes a site: its owner's edit, or an admin's narrowing.
func (s *Service) Update(ctx context.Context, by audit.Actor, id string, d Draft) (Site, error) {
	var out Site
	err := s.locked(ctx, id, func(q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
		row, err := s.check(ctx, q, ig, l, old, d)
		if err != nil {
			return err
		}
		warned := old.WarnedAt
		if !row.ExpiresAt.Time.Equal(old.ExpiresAt.Time) {
			warned = pgtype.Timestamptz{} // a new end earns a new warning
		}
		updated, err := q.UpdateSite(ctx, store.UpdateSiteParams{
			ID: old.ID, Name: row.Name, Port: row.Port, Folder: row.Folder, RelayPort: row.RelayPort, StaticPort: row.StaticPort,
			ProcessJson: row.ProcessJson, Exposure: row.Exposure, AudienceJson: row.AudienceJson, ExpiresAt: row.ExpiresAt, KeepAwake: row.KeepAwake,
			WakeOnRequest: row.WakeOnRequest, HealthPath: row.HealthPath, PassIdentity: row.PassIdentity, AllowEmbed: row.AllowEmbed,
			CspSources: row.CspSources, WarnedAt: warned, IncludeCollaborators: row.IncludeCollaborators,
			IndexFile: row.IndexFile, SpaFallback: row.SpaFallback,
		})
		if err != nil {
			return err
		}
		action, details := "site.change", changes(old, updated)
		if old.Name != updated.Name {
			action = "site.rename"
			days := 30
			if err := q.PutSiteName(ctx, store.PutSiteNameParams{Name: old.Name, Kind: "redirect", SiteID: old.ID,
				Reason: "renamed to " + updated.Name, Until: at(s.Now().AddDate(0, 0, days))}); err != nil {
				return err
			}
			if err := q.DeleteSiteRedirect(ctx, updated.Name); err != nil {
				return err
			}
		}
		if len(details) == 0 {
			out = s.view(updated, l.MaxExposure)
			return nil
		}
		out = s.view(updated, l.MaxExposure)
		return s.record(ctx, tx, by, action, updated, details)
	})
	if err == nil {
		s.Touch()
	}
	return out, err
}

// Pause takes a site offline until its owner resumes it; Resume undoes it.
func (s *Service) Pause(ctx context.Context, by audit.Actor, id string, paused bool) (Site, error) {
	var out Site
	err := s.locked(ctx, id, func(q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
		if old.State == "suspended" {
			return refuse("suspended", "This site is suspended. %s", old.StateReason)
		}
		if paused == (old.State == "paused") {
			out = s.view(old, l.MaxExposure)
			return nil
		}
		state, reason, action := "paused", "Paused by its owner.", "site.pause"
		if !paused {
			state, reason, action = resumed(ig, old), "", "site.resume"
		}
		row, err := q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: state, StateReason: reason})
		if err != nil {
			return err
		}
		out = s.view(row, l.MaxExposure)
		return s.record(ctx, tx, by, action, row, nil)
	})
	if err == nil {
		s.Touch()
	}
	return out, err
}

// Revoke ends a site for good: its name is held on cooldown so old
// bookmarks cannot reach someone else's site (spec §24.4).
func (s *Service) Revoke(ctx context.Context, by audit.Actor, id, reason string) error {
	err := s.locked(ctx, id, func(q *store.Queries, tx pgx.Tx, old store.Site, _ store.Igloo, _ Limits) error {
		return s.end(ctx, q, tx, by, old, "revoked", reason, "site.revoke")
	})
	if err == nil {
		s.Touch()
	}
	return err
}

// end ends a site and holds its name.
func (s *Service) end(ctx context.Context, q *store.Queries, tx pgx.Tx, by audit.Actor, old store.Site, state, reason, action string) error {
	ended, err := q.EndSite(ctx, store.EndSiteParams{ID: old.ID, State: state, StateReason: reason})
	if err != nil {
		return err
	}
	if err := q.DeleteSiteHealthCheck(ctx, old.ID); err != nil {
		return err
	}
	// An ended site's published files go with it; its version list stays.
	if err := q.DeleteSiteBlobs(ctx, old.ID); err != nil {
		return err
	}
	days := 7
	if err := s.Settings.Decode("hosting.name_cooldown_days", &days); err != nil {
		return err
	}
	if days > 0 {
		// No site_id: the row must survive its igloo's deletion, which cascades to the site.
		until := at(s.Now().AddDate(0, 0, days))
		if err := q.PutSiteName(ctx, store.PutSiteNameParams{Name: old.Name, Kind: "cooldown", Reason: "the site ended", Until: until}); err != nil {
			return err
		}
		if err := q.CoolSiteRedirects(ctx, store.CoolSiteRedirectsParams{SiteID: old.ID, Until: until}); err != nil {
			return err
		}
	}
	return s.record(ctx, tx, by, action, ended, map[string]any{"name": old.Name, "reason": reason, "cooldown_days": days})
}

// locked runs fn on a site that has not ended, with the site row locked.
func (s *Service) locked(ctx context.Context, id string, fn func(q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error) error {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		old, err := q.SiteByIDForUpdate(ctx, uid)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && old.EndedAt.Valid {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		ig, err := q.IglooByID(ctx, old.IglooID)
		if err != nil {
			return err
		}
		l, err := s.limits(ctx, q, ig)
		if err != nil {
			return err
		}
		return fn(q, tx, old, ig, l)
	})
}

// check turns a draft into a row the rules allow, or says why not. old is
// the site being changed, or zero for a new one.
func (s *Service) check(ctx context.Context, q *store.Queries, ig store.Igloo, l Limits, old store.Site, d Draft) (store.Site, error) {
	if l.Zone == "" {
		return store.Site{}, refuse("no_zone", "Hosting has no web zone yet. An admin sets one in Settings → Hosting & web names.")
	}
	if ig.WorkspaceKind == entitlements.KindWindowsVM {
		return store.Site{}, refuse("windows", "Windows igloos cannot host sites. Use a Linux igloo for this one.")
	}
	if !l.Enabled {
		return store.Site{}, refuse("not_entitled", "Hosting sites is not part of your access.")
	}
	if ig.Status == "quarantined" || ig.Status == "deleting" || ig.Status == "deleted" {
		return store.Site{}, refuse("igloo_unavailable", "This igloo cannot host sites while it is %s.", ig.Status)
	}
	row := store.Site{Name: d.Name, Type: d.Type, Exposure: d.Exposure, KeepAwake: d.KeepAwake, WakeOnRequest: d.WakeOnRequest,
		HealthPath: d.HealthPath, PassIdentity: d.PassIdentity, AllowEmbed: d.AllowEmbed, IndexFile: "index.html", SpaFallback: true}
	if old.ID.Valid {
		row.Type = old.Type // the type is chosen once
	}
	if !slices.Contains(l.Types, row.Type) {
		return store.Site{}, refuse("type_not_allowed", "Your policies do not allow sites of this type.")
	}
	why, err := s.nameProblem(ctx, q, ig.OwnerID.String(), old.ID.String(), row.Name)
	if err != nil {
		return store.Site{}, err
	}
	if why == "" {
		why, err = practiceProblem(ctx, q, ig, row.Name)
		if err != nil {
			return store.Site{}, err
		}
	}
	if why != "" && (!old.ID.Valid || old.Name != row.Name) {
		return store.Site{}, refuse("name", "%s", why)
	}
	if row.HealthPath == "" {
		row.HealthPath = "/"
	}
	if !strings.HasPrefix(row.HealthPath, "/") || len(row.HealthPath) > 200 {
		return store.Site{}, refuse("health_path", "The health check path starts with / and is at most 200 characters.")
	}
	ports, err := q.SitePortsOfIgloo(ctx, ig.ID)
	if err != nil {
		return store.Site{}, err
	}
	switch row.Type {
	case "live_port":
		if !l.PortAllowed(d.Port) {
			return store.Site{}, refuse("port", "Port %d cannot be hosted. Your policies allow %s, never 22, 8080–8089, 8788 or 40000–41999.", d.Port, orNone(l.Ports))
		}
		row.Port = pgtype.Int4{Int32: int32(d.Port), Valid: true} //nolint:gosec // checked above
		row.RelayPort = old.RelayPort
		if !row.RelayPort.Valid {
			row.RelayPort = free(ports, 40000, func(p store.SitePortsOfIglooRow) pgtype.Int4 { return p.RelayPort })
		}
		if d.Process != nil {
			if !l.ManagedProcesses {
				return store.Site{}, refuse("process", "Your policies do not let Iglu keep a site's process running.")
			}
			if err := checkProcess(d.Process); err != nil {
				return store.Site{}, err
			}
			raw, _ := json.Marshal(d.Process)
			row.ProcessJson = raw
		}
	default:
		folder := path.Clean("/" + strings.TrimPrefix(d.Folder, "/"))
		if !strings.HasPrefix(d.Folder, "/") {
			folder = path.Join(workRoot, d.Folder)
		}
		if folder != workRoot && !strings.HasPrefix(folder, workRoot+"/") {
			return store.Site{}, refuse("folder", "Host a folder inside %s.", workRoot)
		}
		row.Folder = pgtype.Text{String: folder, Valid: true}
		if d.IndexFile != "" {
			if !agentapi.IndexName.MatchString(d.IndexFile) {
				return store.Site{}, refuse("index_file", "The index file is a file name such as index.html, not a path.")
			}
			row.IndexFile = d.IndexFile
		}
		row.SpaFallback = !d.NoFallback
		if row.Type == "static_live" {
			row.StaticPort = old.StaticPort
			if !row.StaticPort.Valid {
				row.StaticPort = free(ports, 41000, func(p store.SitePortsOfIglooRow) pgtype.Int4 { return p.StaticPort })
			}
		}
	}
	if !slices.Contains(levels, row.Exposure) {
		row.Exposure = l.DefaultExposure
	}
	if narrower(row.Exposure, l.MaxExposure) != row.Exposure {
		return store.Site{}, refuse("exposure", "This igloo's sites may be shown to %s at most. %s", exposureNames[l.MaxExposure], l.ExposureWhy)
	}
	aud, err := s.checkAudience(ctx, ig.OwnerID.String(), l, row.Exposure, d.Audience)
	if err != nil {
		return store.Site{}, err
	}
	if err := s.barredAdditions(ctx, ig.OwnerID.String(), old, aud); err != nil {
		return store.Site{}, err
	}
	row.AudienceJson, _ = json.Marshal(aud)
	row.IncludeCollaborators = d.IncludeCollaborators && row.Exposure == "private" && ig.ProjectID.Valid
	now := s.Now()
	latest := l.latestEnd(row.Exposure, now)
	switch {
	case d.ExpiresAt != nil && !d.ExpiresAt.After(now):
		return store.Site{}, refuse("expiry", "Choose an end in the future.")
	case d.ExpiresAt != nil && !latest.IsZero() && d.ExpiresAt.After(latest):
		return store.Site{}, refuse("expiry", "Shown to %s, a site lasts at most %d days, until %s.", exposureNames[row.Exposure], l.MaxDays[row.Exposure], latest.Format("2 Jan"))
	case d.ExpiresAt != nil:
		row.ExpiresAt = at(*d.ExpiresAt)
	case !latest.IsZero():
		row.ExpiresAt = at(latest)
	}
	if row.KeepAwake && (l.KeepAwake == "off" || row.Type == "static_snapshot") {
		return store.Site{}, refuse("keep_awake", "This igloo cannot be kept awake for its sites.")
	}
	if row.WakeOnRequest && (!l.WakeOnRequest || row.Type == "static_snapshot") {
		return store.Site{}, refuse("wake_on_request", "This igloo cannot be woken by a visit to its site.")
	}
	csp := d.CSPSources
	if csp == nil {
		csp = []string{}
	}
	for _, src := range csp {
		if !slices.Contains(l.CSPSources, src) {
			return store.Site{}, refuse("csp", "%s is not among the sources an admin allows static sites to add.", src)
		}
	}
	row.CspSources, _ = json.Marshal(csp)
	return row, nil
}

func orNone(ports []string) string {
	if len(ports) == 0 {
		return "no ports"
	}
	return strings.Join(ports, ", ")
}

// free is the lowest port from base that none of the igloo's sites use.
func free(rows []store.SitePortsOfIglooRow, base int32, of func(store.SitePortsOfIglooRow) pgtype.Int4) pgtype.Int4 {
	for p := base; p < base+1000; p++ {
		if !slices.ContainsFunc(rows, func(r store.SitePortsOfIglooRow) bool { v := of(r); return v.Valid && v.Int32 == p }) {
			return pgtype.Int4{Int32: p, Valid: true}
		}
	}
	return pgtype.Int4{}
}

// checkProcess checks a managed process's start command (spec §24.2).
func checkProcess(p *Process) error {
	if len(p.Argv) == 0 || len(p.Argv) > 64 || strings.TrimSpace(p.Argv[0]) == "" {
		return refuse("process", "Give the start command as a program and its arguments.")
	}
	for _, a := range p.Argv {
		if len(a) > 1024 || strings.ContainsRune(a, 0) {
			return refuse("process", "A start command argument is too long or holds a NUL character.")
		}
	}
	if p.Workdir != "" {
		w := path.Clean(p.Workdir)
		if w != workRoot && !strings.HasPrefix(w, workRoot+"/") {
			return refuse("process", "Run the process in a folder inside %s.", workRoot)
		}
		p.Workdir = w
	}
	if len(p.Env) > 64 {
		return refuse("process", "A process takes at most 64 environment variables.")
	}
	for k, v := range p.Env {
		if !envName.MatchString(k) || len(v) > 4096 || strings.ContainsRune(v, 0) {
			return refuse("process", "%q is not an environment variable Iglu can set.", k)
		}
	}
	return nil
}

func (s *Service) record(ctx context.Context, tx pgx.Tx, by audit.Actor, action string, site store.Site, details map[string]any) error {
	if s.Audit == nil {
		return nil
	}
	if details == nil {
		details = map[string]any{}
	}
	details["name"], details["igloo"], details["owner"] = site.Name, site.IglooID.String(), site.OwnerID.String()
	return s.Audit.Record(ctx, tx, audit.Event{Actor: by, Action: action, TargetType: "site", TargetID: site.ID.String(), Outcome: audit.Success, Details: details})
}

// changes are the fields a change touched, before and after, for the audit log.
func changes(a, b store.Site) map[string]any {
	out := map[string]any{}
	diff := func(key string, before, after any) {
		if fmt.Sprint(before) != fmt.Sprint(after) {
			out[key] = map[string]any{"before": before, "after": after}
		}
	}
	diff("name", a.Name, b.Name)
	diff("port", a.Port.Int32, b.Port.Int32)
	diff("folder", a.Folder.String, b.Folder.String)
	diff("process", string(a.ProcessJson), string(b.ProcessJson))
	diff("exposure", a.Exposure, b.Exposure)
	diff("audience", string(a.AudienceJson), string(b.AudienceJson))
	diff("expires_at", a.ExpiresAt.Time, b.ExpiresAt.Time)
	diff("keep_awake", a.KeepAwake, b.KeepAwake)
	diff("wake_on_request", a.WakeOnRequest, b.WakeOnRequest)
	diff("health_path", a.HealthPath, b.HealthPath)
	diff("pass_identity", a.PassIdentity, b.PassIdentity)
	diff("allow_embed", a.AllowEmbed, b.AllowEmbed)
	diff("index_file", a.IndexFile, b.IndexFile)
	diff("spa_fallback", a.SpaFallback, b.SpaFallback)
	diff("include_collaborators", a.IncludeCollaborators, b.IncludeCollaborators)
	diff("csp_sources", string(a.CspSources), string(b.CspSources))
	return out
}

// Touch has the edge check every viewer again at its next request, for a
// change of a site, or of what decides who may open one: a group, a policy, a
// sign-out (spec §24.6).
func (s *Service) Touch() {
	s.generation.Add(1)
	s.touched.Ring()
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

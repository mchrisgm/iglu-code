package hosting

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// AdminSite is a site as Admin → Hosting lists it (spec §24.8).
type AdminSite struct {
	Site
	OwnerName, IglooName, ProjectName, ExposureWhy string
	Viewers7d                                      int
}

// Builtin are the reserved names no admin can release.
func Builtin() []string { return slices.Clone(builtinReserved) }

// Reach is whose sites a role covers.
type Reach struct {
	Everywhere  bool
	CostCentres []string
	Groups      []string
}

// All lists every site that has not ended, narrowed by filter: firm,
// expiring (within 7 days), down, keep_awake, sensitive_data (the igloo has
// confidential or restricted data attached), or empty for all.
func (s *Service) All(ctx context.Context, filter string, reach Reach) ([]AdminSite, error) {
	q := store.New(s.pool)
	in := store.AdminSitesParams{Everywhere: reach.Everywhere, CostCentres: reach.CostCentres}
	for _, g := range reach.Groups {
		var id pgtype.UUID
		if err := id.Scan(g); err != nil {
			return nil, err
		}
		in.Groups = append(in.Groups, id)
	}
	rows, err := q.AdminSites(ctx, in)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	counts, err := q.RecentViewerCounts(ctx, at(now.AddDate(0, 0, -7)))
	if err != nil {
		return nil, err
	}
	viewers := map[pgtype.UUID]int{}
	for _, c := range counts {
		viewers[c.SiteID] = int(c.Viewers)
	}
	limits := map[pgtype.UUID]Limits{}
	out := []AdminSite{}
	for _, r := range rows {
		l, ok := limits[r.Site.IglooID]
		if !ok {
			ig, err := q.IglooByID(ctx, r.Site.IglooID)
			if err != nil {
				return nil, err
			}
			if l, err = s.limits(ctx, q, ig); err != nil {
				return nil, err
			}
			limits[r.Site.IglooID] = l
		}
		v := AdminSite{Site: s.view(ctx, r.Site, l.MaxExposure), OwnerName: r.OwnerName, IglooName: r.IglooName, ProjectName: r.ProjectName, ExposureWhy: l.ExposureWhy, Viewers7d: viewers[r.Site.ID]}
		end := r.Site.ExpiresAt
		keep := filter == "" ||
			filter == "firm" && v.Effective == "firm" ||
			filter == "expiring" && end.Valid && end.Time.Before(now.AddDate(0, 0, 7)) ||
			filter == "down" && r.Site.State == "down" ||
			filter == "keep_awake" && r.Site.KeepAwake ||
			filter == "sensitive_data" && r.SensitiveData
		if keep {
			out = append(out, v)
		}
	}
	return out, nil
}

// AdminView is one site as Admin → Hosting shows it.
func (s *Service) AdminView(ctx context.Context, id string) (AdminSite, error) {
	all, err := s.All(ctx, "", Reach{Everywhere: true})
	if err != nil {
		return AdminSite{}, err
	}
	for _, a := range all {
		if a.ID.String() == id {
			return a, nil
		}
	}
	return AdminSite{}, ErrNotFound
}

// Narrow lowers a site's exposure or brings its end forward, never the
// other way (spec §24.8). The owner is told.
func (s *Service) Narrow(ctx context.Context, by audit.Actor, id, exposure string, end *time.Time, reason string) error {
	var owner, name string
	err := s.locked(ctx, id, func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, _ store.Igloo, _ Limits) error {
		row := old
		if exposure != "" {
			if !slices.Contains(levels, exposure) {
				return refuse("invalid", "The exposure is private, iglu_users or firm.")
			}
			if narrower(exposure, old.Exposure) != exposure {
				return refuse("widens", "An admin can only lower a site's exposure.")
			}
			row.Exposure = exposure
		}
		if end != nil {
			if old.ExpiresAt.Valid && end.After(old.ExpiresAt.Time) {
				return refuse("widens", "An admin can only bring a site's end forward.")
			}
			if !end.After(s.Now()) {
				return refuse("invalid", "Choose an end in the future, or revoke the site.")
			}
			row.ExpiresAt = at(*end)
		}
		if row.Exposure != "iglu_users" {
			row.AudienceJson = []byte(`{"users": [], "groups": []}`)
		}
		updated, err := q.UpdateSite(ctx, store.UpdateSiteParams{
			ID: old.ID, Name: old.Name, Port: old.Port, Folder: old.Folder, RelayPort: old.RelayPort, StaticPort: old.StaticPort,
			ProcessJson: old.ProcessJson, Exposure: row.Exposure, AudienceJson: row.AudienceJson, ExpiresAt: row.ExpiresAt, KeepAwake: old.KeepAwake,
			WakeOnRequest: old.WakeOnRequest, HealthPath: old.HealthPath, PassIdentity: old.PassIdentity, AllowEmbed: old.AllowEmbed,
			CspSources: old.CspSources, WarnedAt: pgtype.Timestamptz{}, IncludeCollaborators: old.IncludeCollaborators, IndexFile: old.IndexFile, SpaFallback: old.SpaFallback,
		})
		if err != nil {
			return err
		}
		owner, name = old.OwnerID.String(), old.Name
		details := changes(old, updated)
		details["reason"] = reason
		return s.record(ctx, tx, by, "site.change", updated, details)
	})
	if err == nil {
		s.Touch()
		s.tell(ctx, owner, Notice{Kind: NoticeChanged, Title: name + " was narrowed by an admin", Body: reason, Link: sitePage(id)})
	}
	return err
}

// Suspend holds a site offline until an admin lifts it, or lifts it.
func (s *Service) Suspend(ctx context.Context, by audit.Actor, id, reason string, suspended bool) error {
	var owner, name string
	err := s.locked(ctx, id, func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
		owner, name = old.OwnerID.String(), old.Name
		if !suspended {
			if old.State != "suspended" {
				return nil
			}
			if held := hold(ig, l, old); held != "" {
				return refuse("held", "%s", held)
			}
			state, reason := resumed(ig, old)
			row, err := q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: state, StateReason: reason})
			if err != nil {
				return err
			}
			return s.record(ctx, tx, by, "site.unsuspend", row, nil)
		}
		row, err := q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: "suspended", StateReason: byAdmin + reason})
		if err != nil {
			return err
		}
		return s.record(ctx, tx, by, "site.suspend", row, map[string]any{"reason": reason})
	})
	if err == nil {
		s.Touch()
		if suspended {
			s.tell(ctx, owner, Notice{Kind: NoticeChanged, Title: name + " was suspended by an admin", Body: reason, Link: sitePage(id)})
		}
	}
	return err
}

// hold is why the rules, not an admin, keep a site suspended, or empty
// (spec §24.3, §24.6).
func hold(ig store.Igloo, l Limits, site store.Site) string {
	switch {
	case ig.Status == "quarantined":
		return "Its igloo is quarantined, so the site stays suspended until the igloo is released."
	case l.stopped:
		return "An emergency stop covers its igloo, so the site stays suspended until IT lifts the stop."
	case !l.Enabled:
		return "Its owner's policies no longer allow hosting."
	case !slices.Contains(l.Types, site.Type):
		return "Its owner's policies no longer allow this type of site."
	case site.ProcessJson != nil && !l.ManagedProcesses:
		return "Its owner's policies no longer let Iglu run a site's server."
	case site.Type == "live_port" && !l.PortAllowed(int(site.Port.Int32)):
		return "Its owner's policies no longer allow its port."
	}
	return ""
}

// AdminRevoke ends any site and tells its owner why.
func (s *Service) AdminRevoke(ctx context.Context, by audit.Actor, id, reason string) error {
	site, _, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.Revoke(ctx, by, id, reason); err != nil {
		return err
	}
	s.tell(ctx, site.OwnerID.String(), Notice{Kind: NoticeChanged, Title: site.Name + " was taken offline by an admin", Body: reason})
	return nil
}

// Names lists the names held by admins, renames and cooldowns.
func (s *Service) Names(ctx context.Context) ([]store.ListSiteNamesRow, error) {
	return store.New(s.pool).ListSiteNames(ctx, at(s.Now()))
}

// Reserve keeps a name for everyone, or for one group's members.
func (s *Service) Reserve(ctx context.Context, by audit.Actor, name, group, reason string) (store.ListSiteNamesRow, error) {
	if !nameShape.MatchString(name) {
		return store.ListSiteNamesRow{}, refuse("invalid", "Use 3 to 40 lowercase letters, digits and hyphens, starting and ending with a letter or digit.")
	}
	var g, creator pgtype.UUID
	if group != "" && g.Scan(group) != nil {
		return store.ListSiteNamesRow{}, refuse("invalid", "The group is not a group id.")
	}
	_ = creator.Scan(by.UserID) // empty for a system actor
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.SiteByName(ctx, name); err == nil {
			return refuse("taken", "A site is named %s. Revoke it first, or reserve another name.", name)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if g.Valid {
			if n, err := q.CountGroupsIn(ctx, []pgtype.UUID{g}); err != nil || n == 0 {
				return firstErr(err, refuse("invalid", "That group does not exist."))
			}
		}
		if err := q.PutSiteName(ctx, store.PutSiteNameParams{Name: name, Kind: "reserved", OwnerGroup: g, Reason: reason, CreatedBy: creator}); err != nil {
			return err
		}
		return s.Audit.Record(ctx, tx, audit.Event{Actor: by, Action: "site.name_reserve", TargetType: "site_name", TargetID: name, Outcome: audit.Success,
			Details: map[string]any{"group": group, "reason": reason}})
	})
	if err != nil {
		return store.ListSiteNamesRow{}, err
	}
	names, err := s.Names(ctx)
	for _, n := range names {
		if n.Name == name {
			return n, err
		}
	}
	return store.ListSiteNamesRow{}, firstErr(err, ErrNotFound)
}

// Release frees a held name.
func (s *Service) Release(ctx context.Context, by audit.Actor, name string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := store.New(tx).DeleteSiteName(ctx, name)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return s.Audit.Record(ctx, tx, audit.Event{Actor: by, Action: "site.name_release", TargetType: "site_name", TargetID: name, Outcome: audit.Success})
	})
}

// Notice kinds.
const (
	NoticeChanged  = "site.changed"
	NoticeExpiring = "site.expiring"
	NoticeInspect  = "site.inspected"
)

func (s *Service) tell(ctx context.Context, user string, n Notice) {
	if s.Notify != nil && user != "" {
		s.Notify(ctx, []string{user}, n)
	}
}

// sitePage is where a site is managed, which is gone once the site has ended.
func sitePage(id string) string { return "/sites/" + id }

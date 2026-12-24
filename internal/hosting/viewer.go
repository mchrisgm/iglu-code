package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Viewer is someone opening a site.
type Viewer struct {
	ID, Name, UPN string
	Active        bool
}

// member says whether the viewer signs in with a firm member's account at the
// company sign-in (spec §24.3, firm; §35.1). Entra names a guest's account with #EXT# in
// its user principal name.
// shortcut: the #EXT# name is how Entra marks guests; reading the token's userType claim needs the optional claim configured (§4 pre-provisioning).
func (v Viewer) member() bool {
	return v.Active && v.UPN != "" && !strings.Contains(strings.ToUpper(v.UPN), "#EXT#")
}

// id is user as a database id; one that is not is nobody.
func id(user string) (out pgtype.UUID) {
	_ = out.Scan(user)
	return out
}

func (s *Service) viewer(ctx context.Context, user string) (Viewer, error) {
	uid := id(user)
	if !uid.Valid {
		return Viewer{}, ErrNotFound
	}
	row, err := store.New(s.pool).SiteViewer(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Viewer{}, ErrNotFound
	}
	return Viewer{ID: user, Name: row.DisplayName, UPN: row.Upn, Active: row.Status == "active"}, err
}

// blocked records viewer's attempt to open a site of owner's when it was a
// barrier that refused it.
func (s *Service) blocked(ctx context.Context, owner, viewer string) {
	if s.Blocked == nil || s.Barred == nil {
		return
	}
	if barred, err := s.Barred(ctx, owner, viewer); err == nil && barred {
		s.Blocked(ctx, viewer, owner, barriers.SiteView)
	}
}

// MayView says whether user may open the site now (spec §24.3): its owner
// always, and others as far as the narrower of the site's exposure and its
// igloo's allows. Anyone else gets a 404 from the edge.
func (s *Service) MayView(ctx context.Context, site store.Site, user string) (bool, error) {
	if site.OwnerID.String() == user {
		return true, nil
	}
	q := store.New(s.pool)
	ig, err := q.IglooByID(ctx, site.IglooID)
	if err != nil {
		return false, err
	}
	l, err := s.limits(ctx, q, ig)
	if err != nil || !l.Enabled {
		return false, err
	}
	v, err := s.viewer(ctx, user)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil || !v.Active {
		return false, err
	}
	if s.Barred != nil {
		if barred, err := s.Barred(ctx, site.OwnerID.String(), user, site.ID.String()); err != nil || barred {
			return false, err
		}
	}
	// Every wider level includes what private does (spec §24.3).
	if site.IncludeCollaborators && ig.ProjectID.Valid {
		if in, err := q.IsProjectMember(ctx, store.IsProjectMemberParams{ProjectID: ig.ProjectID, UserID: id(user)}); err != nil || in {
			return in, err
		}
	}
	switch narrower(site.Exposure, l.MaxExposure) {
	case "firm":
		return v.member(), nil
	case "iglu_users":
		var aud Audience
		_ = json.Unmarshal(site.AudienceJson, &aud) // written by this package
		if slices.Contains(aud.Users, user) {
			return true, nil
		}
		if len(aud.Groups) == 0 {
			return false, nil
		}
		held, err := s.Groups(ctx, user)
		return slices.ContainsFunc(held, func(g GroupRef) bool { return slices.Contains(aud.Groups, g.ID) }), err
	}
	return false, nil
}

// traffic adds up requests in memory between flushes to the database.
type traffic struct {
	mu     sync.Mutex
	counts map[visitKey]*visitCount
}

type visitKey struct{ site, user pgtype.UUID }

type visitCount struct {
	requests, errors, bytes int64
	last                    time.Time
}

// Count records one request a viewer made: the access-log tail now, the
// viewer and hourly counts at the next Flush.
func (s *Service) Count(site, user pgtype.UUID, r Request) {
	s.logs.add(site, r)
	s.traffic.mu.Lock()
	defer s.traffic.mu.Unlock()
	if s.traffic.counts == nil {
		s.traffic.counts = map[visitKey]*visitCount{}
	}
	k := visitKey{site, user}
	c := s.traffic.counts[k]
	if c == nil {
		c = &visitCount{}
		s.traffic.counts[k] = c
	}
	c.requests++
	if r.Status >= 500 {
		c.errors++
	}
	c.bytes += r.Bytes
	c.last = r.At
}

// Flush writes the counts gathered since the last flush.
func (s *Service) Flush(ctx context.Context) error {
	s.traffic.mu.Lock()
	counts := s.traffic.counts
	s.traffic.counts = nil
	s.traffic.mu.Unlock()
	q := store.New(s.pool)
	errs := []error{s.forgetEnded(ctx, q)}
	for k, c := range counts {
		err := q.CountSiteVisit(ctx, store.CountSiteVisitParams{SiteID: k.site, UserID: k.user, At: at(c.last), Requests: c.requests, Errors: c.errors, Bytes: c.bytes})
		if err != nil {
			errs = append(errs, err) // a site that ended meanwhile; its counts go with it
		}
	}
	return errors.Join(errs...)
}

// forgetEnded drops what this instance keeps in memory for sites that have
// ended, on whichever instance they were ended: their access-log tails and
// snapshot file lists.
func (s *Service) forgetEnded(ctx context.Context, q *store.Queries) error {
	// Listed before the database is asked, so a site made meanwhile is not dropped.
	held := append(s.logs.held(), s.snaps.held()...)
	if len(held) == 0 {
		return nil
	}
	rows, err := q.LiveSites(ctx)
	if err != nil {
		return err
	}
	live := make(map[pgtype.UUID]bool, len(rows))
	for _, r := range rows {
		live[r.ID] = true
	}
	for _, id := range held {
		if !live[id] {
			s.logs.drop(id)
			s.snaps.drop(id)
		}
	}
	return nil
}

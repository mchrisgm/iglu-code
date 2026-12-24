package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// lifecycle is the actor of the rules' own changes to sites.
var lifecycle = audit.Actor{Display: "Iglu (site lifecycle)"}

// byAdmin starts the reason of a suspension an admin made, which only an
// admin lifts; the rules lift their own.
const byAdmin = "Suspended by an admin: "

// downAfter health check failures in a row mark a site down (spec §24.6).
const downAfter = 3

// Tend applies the rules to every site (spec §24.3, §24.6), within one
// pass: a deleted or transferred igloo's sites are revoked, an expired site
// ends, a quarantined igloo's or a no longer entitled owner's sites are
// suspended (and come back once that ends), a site wider than its owner's
// policies now allow is narrowed, and owners are warned a day before a site
// expires. Owners are told of every change.
func (s *Service) Tend(ctx context.Context) error {
	rows, err := store.New(s.pool).LiveSites(ctx)
	if err != nil {
		return err
	}
	var errs []error
	changed := false
	for _, r := range rows {
		var notes []Notice
		err := s.locked(ctx, r.ID.String(), func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
			var err error
			notes, err = s.tend(ctx, q, tx, old, ig, l)
			return err
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			errs = append(errs, fmt.Errorf("site %s: %w", r.Name, err))
			continue
		}
		for _, n := range notes {
			if n.Kind != NoticeExpiring {
				changed = true
			}
			s.tell(ctx, r.OwnerID.String(), n)
		}
	}
	if changed {
		s.Touch()
	}
	return errors.Join(errs...)
}

// tend applies the rules to one locked site, and says what to tell its owner.
func (s *Service) tend(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) ([]Notice, error) {
	now, link := s.Now(), sitePage(old.ID.String())
	end := func(state, reason, action, title string) ([]Notice, error) {
		return []Notice{{Kind: NoticeChanged, Title: title, Body: reason}}, s.end(ctx, q, tx, lifecycle, old, state, reason, action)
	}
	switch {
	case ig.Status == "deleting":
		return end("revoked", "Its igloo was deleted.", "site.revoke", old.Name+" was taken offline")
	case ig.OwnerID != old.OwnerID:
		return end("revoked", "Its igloo has a new owner.", "site.revoke", old.Name+" was taken offline")
	case old.ExpiresAt.Valid && !now.Before(old.ExpiresAt.Time):
		return end("expired", "Its sharing period ended.", "site.expire", old.Name+" expired")
	}
	held := hold(ig, l, old)
	if old.State == "suspended" {
		if held != "" || strings.HasPrefix(old.StateReason, byAdmin) {
			return nil, nil
		}
		state, reason := resumed(ig, old)
		row, err := q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: state, StateReason: reason})
		if err != nil {
			return nil, err
		}
		title, body := old.Name+" is back online", "What kept it suspended no longer applies."
		if state == "paused" {
			title, body = old.Name+" is no longer suspended", body+" You had paused it, so it stays offline until you resume it."
		}
		return []Notice{{Kind: NoticeChanged, Title: title, Body: body, Link: link}},
			s.record(ctx, tx, lifecycle, "site.unsuspend", row, nil)
	}
	if held != "" {
		row, err := q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: "suspended", StateReason: held})
		if err != nil {
			return nil, err
		}
		return []Notice{{Kind: NoticeChanged, Title: old.Name + " was suspended", Body: held, Link: link}},
			s.record(ctx, tx, lifecycle, "site.suspend", row, map[string]any{"reason": held})
	}
	var notes []Notice
	if why, row, err := s.narrowed(ctx, old, l, now); err != nil {
		return nil, err
	} else if why != "" {
		updated, err := q.UpdateSite(ctx, store.UpdateSiteParams{
			ID: old.ID, Name: old.Name, Port: old.Port, Folder: old.Folder, RelayPort: old.RelayPort, StaticPort: old.StaticPort,
			ProcessJson: old.ProcessJson, Exposure: row.Exposure, AudienceJson: row.AudienceJson, ExpiresAt: row.ExpiresAt, KeepAwake: row.KeepAwake,
			WakeOnRequest: row.WakeOnRequest, HealthPath: old.HealthPath, PassIdentity: old.PassIdentity, AllowEmbed: old.AllowEmbed,
			CspSources: old.CspSources, WarnedAt: old.WarnedAt, IncludeCollaborators: old.IncludeCollaborators, IndexFile: old.IndexFile, SpaFallback: old.SpaFallback,
		})
		if err != nil {
			return nil, err
		}
		details := changes(old, updated)
		details["reason"] = why
		if err := s.record(ctx, tx, lifecycle, "site.change", updated, details); err != nil {
			return nil, err
		}
		notes = append(notes, Notice{Kind: NoticeChanged, Title: old.Name + " was narrowed to fit your policies", Body: why, Link: link})
		old = updated
	}
	if old.ExpiresAt.Valid && !old.WarnedAt.Valid && old.ExpiresAt.Time.Sub(now) <= 24*time.Hour {
		if err := q.SetSiteWarned(ctx, old.ID); err != nil {
			return nil, err
		}
		notes = append(notes, Notice{Kind: NoticeExpiring, Title: old.Name + " expires " + old.ExpiresAt.Time.Format("2 Jan 15:04"),
			Body: "Extend it on the site's page to keep it shared.", Link: link})
	}
	return notes, nil
}

// narrowed is old brought within what l allows now, and why, or "" when it
// already fits (spec §24.3: policy changes flow through).
func (s *Service) narrowed(ctx context.Context, old store.Site, l Limits, now time.Time) (string, store.Site, error) {
	row, why := old, []string{}
	if narrower(row.Exposure, l.MaxExposure) != row.Exposure {
		row.Exposure = l.MaxExposure
		why = append(why, "it may be shown to "+exposureNames[l.MaxExposure]+" at most")
	}
	var a Audience
	_ = json.Unmarshal(row.AudienceJson, &a) // written by check
	// Someone suspended or a group that was deleted lets nobody in, so it is
	// no reason to end the sharing. They stay named: a person can come back.
	ids, err := store.New(store.Route(s.pool)).PresentAudience(ctx, store.PresentAudienceParams{Users: uuids(a.Users), Groups: uuids(a.Groups)})
	if err != nil {
		return "", row, err
	}
	gone := func(id string) bool { return !slices.Contains(ids, id) }
	aud, err := s.checkAudience(ctx, old.OwnerID.String(), l, row.Exposure,
		Audience{Users: slices.DeleteFunc(slices.Clone(a.Users), gone), Groups: slices.DeleteFunc(slices.Clone(a.Groups), gone)})
	var no *Refusal
	switch {
	case errors.As(err, &no):
		row.Exposure, aud = "private", Audience{Users: []string{}, Groups: []string{}}
		why = append(why, fmt.Sprintf("your policies let you share with %s only and it names someone else, so only you can open it", audienceWords[l.Audience]))
	case err != nil:
		return "", row, err
	case row.Exposure == "iglu_users":
		aud = a
	}
	row.AudienceJson, _ = json.Marshal(aud)
	if latest := l.latestEnd(row.Exposure, now); !latest.IsZero() && (!row.ExpiresAt.Valid || row.ExpiresAt.Time.After(latest)) {
		row.ExpiresAt = at(latest)
		why = append(why, fmt.Sprintf("it may stay shared for %d days at most", l.MaxDays[row.Exposure]))
	}
	if row.KeepAwake && l.KeepAwake == "off" {
		row.KeepAwake = false
		why = append(why, "its igloo may no longer be kept awake")
	}
	if row.WakeOnRequest && !l.WakeOnRequest {
		row.WakeOnRequest = false
		why = append(why, "a visit may no longer wake its igloo")
	}
	if len(why) == 0 {
		return "", old, nil
	}
	return "Changed because " + strings.Join(why, ", ") + ".", row, nil
}

// resumed is the state a site comes back to, and its reason.
func resumed(ig store.Igloo, old store.Site) (state, reason string) {
	switch {
	case old.WasPaused:
		return "paused", pausedReason
	case old.Type == "static_snapshot" && old.LiveVersion.Valid:
		return "live", ""
	}
	return initialState(ig.Status, old.Type), ""
}

const pausedReason = "Paused by its owner."

// EndIgloo revokes an igloo's sites before it is deleted, so their names go
// on cooldown (spec §24.6).
func (s *Service) EndIgloo(ctx context.Context, iglooID pgtype.UUID, why string) error {
	rows, err := store.New(s.pool).SitesOfIgloo(ctx, iglooID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		err := s.locked(ctx, r.ID.String(), func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, _ store.Igloo, _ Limits) error {
			return s.end(ctx, q, tx, lifecycle, old, "revoked", why, "site.revoke")
		})
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		s.tell(ctx, r.OwnerID.String(), Notice{Kind: NoticeChanged, Title: r.Name + " was taken offline", Body: why})
	}
	if len(rows) > 0 {
		s.Touch()
	}
	return nil
}

// KeptAwake says whether a site keeps igloo from its idle stop: a shared
// one, or any of an always-on igloo until its team's budget is used up (spec
// §24.5, §24.6).
func (s *Service) KeptAwake(ctx context.Context, igloo pgtype.UUID) (bool, error) {
	q := store.New(s.pool)
	kept, err := q.IglooKeptAwake(ctx, store.IglooKeptAwakeParams{IglooID: igloo, Private: true})
	if err != nil || !kept {
		return false, err
	}
	ig, err := q.IglooByID(ctx, igloo)
	if err != nil {
		return false, err
	}
	l, err := s.limits(ctx, q, ig)
	if err != nil {
		return false, err
	}
	if l.KeepAwake != "always_on" {
		return q.IglooKeptAwake(ctx, store.IglooKeptAwakeParams{IglooID: igloo})
	}
	if s.Budget == nil {
		return true, nil
	}
	usedUp, err := s.Budget(ctx, ig.OwnerID, ig.BillingGroupID)
	return usedUp == "", err
}

// waking says on the site's pages that a visit is starting its igloo.
func (s *Service) waking(ctx context.Context, site store.Site) {
	n, err := store.New(s.pool).SetSiteHealth(ctx, store.SetSiteHealthParams{ID: site.ID, State: "waking"})
	if err != nil {
		slog.WarnContext(ctx, "a site could not be marked waking", "event", "hosting.waking_failed", "site_id", site.ID.String(), "error", err.Error())
	} else if n > 0 {
		s.Touch()
	}
}

// HealthCheck asks a live site's health path: nil when it answers 2xx or
// 3xx within five seconds (spec §24.6).
func HealthCheck(ctx context.Context, site store.Site, ig store.Igloo) error {
	port := site.RelayPort.Int32
	if site.Type == "static_live" {
		port = site.StaticPort.Int32
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	u := url.URL{Scheme: "http", Host: netip.AddrPortFrom(*ig.Ip, uint16(port)).String(), Path: site.HealthPath} //nolint:gosec // 40000–41999 by the table's checks
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	res, err := healthClient.Do(req)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode >= 400 {
		return fmt.Errorf("the health path answered %d", res.StatusCode)
	}
	return nil
}

var healthClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// CheckHealth asks every live site in a running igloo its health path, at
// most once per hosting.health_check_interval: one that fails three times
// in a row is down, and its owner is told. A site whose igloo is not
// running is asleep (spec §24.6).
func (s *Service) CheckHealth(ctx context.Context) error {
	interval := "30s"
	if err := s.Settings.Decode("hosting.health_check_interval", &interval); err != nil {
		return err
	}
	every, err := time.ParseDuration(interval)
	if err != nil {
		return err
	}
	now := s.Now()
	// This server's own turn first, so the claims below are asked once per
	// interval and not at every call.
	if now.Sub(s.checked) < every {
		return nil
	}
	s.checked = now
	q := store.New(s.pool)
	rows, err := q.LiveSites(ctx)
	if err != nil {
		return err
	}
	check := s.Health
	if check == nil {
		check = HealthCheck
	}
	var (
		mu      sync.Mutex
		errs    []error
		changed bool
		wg      sync.WaitGroup
		slots   = make(chan struct{}, 8)
	)
	for _, site := range rows {
		if site.Type == "static_snapshot" || !slices.Contains([]string{"starting", "live", "down", "asleep", "waking"}, site.State) {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			moved, err := s.checkOne(ctx, q, site, now, every, check)
			mu.Lock()
			defer mu.Unlock()
			changed = changed || moved
			if err != nil {
				errs = append(errs, err)
			}
		}()
	}
	wg.Wait()
	if changed {
		s.Touch()
	}
	return errors.Join(errs...)
}

// checkOne asks one site, unless any server did within the last interval.
func (s *Service) checkOne(ctx context.Context, q *store.Queries, site store.Site, now time.Time, every time.Duration,
	check func(context.Context, store.Site, store.Igloo) error) (bool, error) {
	claimed, err := q.ClaimSiteHealth(ctx, store.ClaimSiteHealthParams{SiteID: site.ID, Now: at(now), Due: at(now.Add(-every))})
	if err != nil || claimed == 0 {
		return false, err
	}
	// Read again: another server may have counted since the list was made.
	if site, err = q.SiteByID(ctx, site.ID); err != nil {
		return false, err
	}
	ig, err := q.IglooByID(ctx, site.IglooID)
	if err != nil {
		return false, err
	}
	state, failures := "asleep", int32(0)
	if site.WakeOnRequest && (ig.Status == "starting" || ig.Status == "configuring") {
		state = "waking"
	}
	if ig.Status == "running" && ig.Ip != nil {
		state = site.State
		if state == "asleep" || state == "waking" {
			state = "starting"
		}
		if err := check(ctx, site, ig); err != nil {
			failures = site.HealthFailures + 1
			if failures >= downAfter {
				state = "down"
			}
			slog.DebugContext(ctx, "a site's health check failed", "event", "hosting.health_failed", "site_id", site.ID.String(), "error", err.Error())
		} else {
			state = "live"
		}
	}
	n, err := q.SetSiteHealth(ctx, store.SetSiteHealthParams{ID: site.ID, State: state, HealthFailures: failures})
	if err != nil || n == 0 || state == site.State {
		return false, err
	}
	if state == "down" {
		s.tell(ctx, site.OwnerID.String(), Notice{Kind: NoticeChanged, Title: site.Name + " is down", Link: sitePage(site.ID.String()),
			Body: fmt.Sprintf("Its health path %s failed %d times in a row. Viewers see a page saying it is down until it answers again.", site.HealthPath, downAfter)})
	}
	return true, nil
}

// Summarize records the daily access summary, one audit event per site and
// viewer with the requests since the last one (spec §24.6), and drops
// hourly counts older than the sparklines and the summary need.
func (s *Service) Summarize(ctx context.Context) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.TakeSiteSummaries(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if s.Audit == nil {
				break
			}
			if err := s.Audit.Record(ctx, tx, audit.Event{Actor: lifecycle, Action: "site.access_summary", TargetType: "site", TargetID: r.SiteID.String(),
				Outcome: audit.Success, Details: map[string]any{"viewer": r.UserID.String(), "requests": r.Requests, "last_seen": r.LastSeen.Time}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return store.New(s.pool).DeleteSiteHoursBefore(ctx, at(s.Now().AddDate(0, 0, -7)))
}

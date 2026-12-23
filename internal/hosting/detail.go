package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Request is one line of a site's access log.
type Request struct {
	At     time.Time
	Method string
	Path   string
	Status int
	Ms     int
	Viewer string
	// Bytes is the size of the answer's body, or what a WebSocket was sent.
	Bytes int64
}

// Hour is a site's traffic in one hour.
type Hour struct {
	Hour             time.Time
	Requests, Errors int64
}

// Version is a published snapshot, with how it differs from the one before.
type Version struct {
	Number, Files           int
	Bytes                   int64
	CreatedAt               time.Time
	CreatedBy               string
	Live, Diffed            bool
	Added, Changed, Removed int
}

// Detail is what the owner's site page shows beyond the site itself.
type Detail struct {
	Viewers  []store.SiteViewersRow
	Hours    []Hour
	Requests []Request
	Versions []Version
	// Waiting is a publish that waits for approval, or nil.
	Waiting *store.WaitingSiteRequestRow
	// Level is the igloo's download level, which publishing follows.
	Level downloads.Level
}

// logSize is how many requests a site's access-log tail keeps (spec §24.6).
const logSize = 200

// accessLogs keep each site's last requests in memory.
// shortcut: lost on restart, and while several servers run (Service.Everywhere) a busy edge pushes a site's requests out sooner; the counts in site_viewers and site_request_hours are durable.
type accessLogs struct {
	mu    sync.Mutex
	sites map[pgtype.UUID][]Request
}

func (a *accessLogs) add(site pgtype.UUID, r Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sites == nil {
		a.sites = map[pgtype.UUID][]Request{}
	}
	log := append(a.sites[site], r)
	if len(log) > logSize {
		log = log[len(log)-logSize:]
	}
	a.sites[site] = log
}

// held are the sites with a tail.
func (a *accessLogs) held() []pgtype.UUID {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Collect(maps.Keys(a.sites))
}

func (a *accessLogs) drop(site pgtype.UUID) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sites, site)
}

// tail is the site's requests, newest first.
func (a *accessLogs) tail(site pgtype.UUID) []Request {
	a.mu.Lock()
	defer a.mu.Unlock()
	log := a.sites[site]
	out := make([]Request, len(log))
	for i, r := range log {
		out[len(log)-1-i] = r
	}
	return out
}

// Detail reads a site's viewers, its last 24 hours, its access-log tail and
// its snapshot versions.
func (s *Service) Detail(ctx context.Context, site Site) (Detail, error) {
	q := store.New(s.pool)
	viewers, err := q.SiteViewers(ctx, site.ID)
	if err != nil {
		return Detail{}, err
	}
	now := s.Now().UTC().Truncate(time.Hour)
	rows, err := q.SiteHours(ctx, store.SiteHoursParams{SiteID: site.ID, Since: at(now.Add(-24 * time.Hour))})
	if err != nil {
		return Detail{}, err
	}
	d := Detail{Viewers: viewers}
	if d.Requests, err = s.Tail(ctx, site.ID, logSize); err != nil {
		return Detail{}, err
	}
	for h := now.Add(-23 * time.Hour); !h.After(now); h = h.Add(time.Hour) {
		hour := Hour{Hour: h}
		for _, r := range rows {
			if r.Hour.Time.Equal(h) {
				hour.Requests, hour.Errors = r.Requests, r.Errors
			}
		}
		d.Hours = append(d.Hours, hour)
	}
	if d.Versions, err = s.versions(ctx, q, site); err != nil || site.Type != "static_snapshot" {
		return d, err
	}
	ig, err := q.IglooByID(ctx, site.IglooID)
	if err != nil {
		return d, err
	}
	d.Level = downloads.LevelOf(ig.SettingsJson)
	switch waiting, err := q.WaitingSiteRequest(ctx, site.ID); {
	case err == nil:
		d.Waiting = &waiting
	case !errors.Is(err, pgx.ErrNoRows):
		return d, err
	}
	return d, nil
}

// manifestEntry is one file of a snapshot.
type manifestEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// versions lists a site's snapshots, newest first, each diffed against the
// one before it.
func (s *Service) versions(ctx context.Context, q *store.Queries, site Site) ([]Version, error) {
	rows, err := q.SiteVersions(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Version, 0, len(rows))
	for i, r := range rows {
		v := Version{Number: int(r.Number), Files: int(r.Files), Bytes: r.Bytes, CreatedAt: r.CreatedAt.Time, CreatedBy: r.CreatedByName.String,
			Live: site.LiveVersion.Valid && site.LiveVersion.Int32 == r.Number}
		if i+1 < len(rows) {
			v.Diffed = true
			v.Added, v.Changed, v.Removed = diff(rows[i+1].Manifest, r.Manifest)
		}
		out = append(out, v)
	}
	return out, nil
}

// diff counts the files added, changed and removed between two manifests.
func diff(before, after []byte) (added, changed, removed int) {
	var a, b []manifestEntry
	_ = json.Unmarshal(before, &a) // written by this package
	_ = json.Unmarshal(after, &b)
	old := map[string]string{}
	for _, e := range a {
		old[e.Path] = e.SHA256
	}
	for _, e := range b {
		sum, ok := old[e.Path]
		switch {
		case !ok:
			added++
		case sum != e.SHA256:
			changed++
		}
		delete(old, e.Path)
	}
	return added, changed, len(old)
}

// Tail is a site's last n requests, newest first, for its owner's page and the
// live console drawer (spec §19.5).
func (s *Service) Tail(ctx context.Context, site pgtype.UUID, n int) ([]Request, error) {
	if s.Everywhere != nil {
		if t, many, err := s.Everywhere(ctx, site, n); many || err != nil {
			return t, err
		}
	}
	t := s.logs.tail(site)
	return t[:min(n, len(t))], nil
}

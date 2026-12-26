package hosting

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// maxSnapshotFiles is the most files a published snapshot holds (spec §24.2).
const maxSnapshotFiles = 5000

// maxWarnings is how many DLP matches a publish reports; scanning stops there.
const maxWarnings = 100

// keepVersions is how many published versions a site keeps, besides the live one.
const keepVersions = 10

// publishTime is how long an igloo may take to hand over a site's folder; a
// test shortens it.
var publishTime = 15 * time.Minute

// Fetch copies a folder out of the site's igloo as a tar, within the limits.
type Fetch func(ctx context.Context, folder string, maxBytes int64, maxFiles int) (io.ReadCloser, error)

// Sealer encrypts what a snapshot stores (Iglu's keyring).
type Sealer interface {
	Seal(plaintext, context []byte) ([]byte, error)
	Open(ciphertext, context []byte) ([]byte, error)
}

// Publish copies a snapshot site's folder into encrypted site storage as a
// new version and makes it live (spec §24.2). Publishing copies data out of
// the igloo, so it follows the igloo's file download level: under approval
// the files wait as a download request, which it returns, with reason.
func (s *Service) Publish(ctx context.Context, by audit.Actor, id, reason string, fetch Fetch) (Site, *downloads.Request, error) {
	old, ig, l, err := s.toPublish(ctx, id)
	if err != nil {
		return Site{}, nil, err
	}
	if ig.Status != "running" {
		return Site{}, nil, refuse("igloo_unavailable", "Start the igloo to publish from it.")
	}
	limitMB := 100
	_ = s.Settings.Decode("hosting.snapshot_max_mb", &limitMB) // the default when unreadable
	limit := int64(limitMB) << 20
	// Its owner is root in the igloo, so its agent may send as slowly as they like.
	copying, cancel := context.WithTimeout(ctx, publishTime)
	defer cancel()
	late := func(err error) error {
		if err != nil && ctx.Err() == nil && copying.Err() != nil {
			return refuse("igloo_unavailable", "The igloo took longer than %.0f minutes to hand over the folder, so nothing was published.", publishTime.Minutes())
		}
		return err
	}
	if downloads.LevelOf(ig.SettingsJson) == "approval" {
		if s.Ask == nil {
			return Site{}, nil, refuse("igloo_unavailable", "Iglu has no download approval set up.")
		}
		req, err := s.Ask(copying, downloads.Ask{IglooID: ig.ID.String(), IglooName: ig.Name, RequesterID: ig.OwnerID.String(), Settings: ig.SettingsJson,
			Justification: reason, Site: &downloads.Site{ID: old.ID.String(), Name: old.Name, MaxFiles: maxSnapshotFiles, MaxBytes: limit, Keep: publishes}},
			func(ctx context.Context, _ []string, maxBytes int64) (io.ReadCloser, error) {
				return fetch(ctx, old.Folder.String, maxBytes, maxSnapshotFiles)
			})
		if err != nil {
			return Site{}, nil, late(err)
		}
		return s.view(ctx, old, l.MaxExposure), &req, nil
	}
	var scan func(string, []byte) []downloads.Finding
	if s.DLP != nil {
		if scan, err = s.DLP(ctx, ig.OwnerID.String()); err != nil {
			return Site{}, nil, err
		}
	}
	stream, err := fetch(copying, old.Folder.String, limit, maxSnapshotFiles)
	if err != nil {
		return Site{}, nil, late(err)
	}
	defer func() { _ = stream.Close() }()
	out, err := s.publish(ctx, by, old, stream, limit, scan, map[string]any{}, func(_ *store.Queries, ig store.Igloo, manifest []manifestEntry) error {
		if len(manifest) == 0 {
			return refuse("folder", "The folder %s has no files to publish.", old.Folder.String)
		}
		if downloads.LevelOf(ig.SettingsJson) != "on" {
			return refuse("download_off", "This igloo's downloads need approval now. Publish again to ask for it.")
		}
		return nil
	})
	return out, nil, late(err)
}

// toPublish returns a site that a version may go on, with its igloo.
func (s *Service) toPublish(ctx context.Context, id string) (site store.Site, ig store.Igloo, l Limits, err error) {
	err = s.locked(ctx, id, func(_ context.Context, _ *store.Queries, _ pgx.Tx, old store.Site, its store.Igloo, limits Limits) error {
		site, ig, l = old, its, limits
		return s.publishable(old, its)
	})
	return site, ig, l, err
}

// publish stores a version's files and makes it live. The files are read and
// sealed before the site is locked: reading them can take minutes, and an
// admin must be able to suspend the site meanwhile. So the site is asked
// again, with may, in the transaction that goes live.
func (s *Service) publish(ctx context.Context, by audit.Actor, site store.Site, files io.Reader, limit int64, scan func(string, []byte) []downloads.Finding,
	details map[string]any, may func(q *store.Queries, ig store.Igloo, manifest []manifestEntry) error) (Site, error) {
	var out Site
	manifest, total, found, err := s.store(ctx, store.New(s.pool), site.ID, files, limit, scan)
	if err == nil {
		err = s.locked(ctx, site.ID.String(), func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
			if err := s.publishable(old, ig); err != nil {
				return err
			}
			if err := may(q, ig, manifest); err != nil {
				return err
			}
			names := make([]string, len(manifest))
			for i, m := range manifest {
				names[i] = m.SHA256
			}
			if missing, err := q.MissingSiteBlobs(ctx, store.MissingSiteBlobsParams{SiteID: old.ID, Sha256: names}); err != nil {
				return err
			} else if missing {
				return errOvertaken
			}
			if len(found) > 0 {
				details["dlp_matches"], details["dlp"] = len(found), found[:min(len(found), maxWarnings)]
			}
			row, err := s.release(ctx, q, tx, by, old, manifest, total, details)
			out = s.view(ctx, row, l.MaxExposure)
			out.Warnings = found
			return err
		})
	}
	if err != nil {
		s.dropUnused(context.WithoutCancel(ctx), site.ID)
		return Site{}, err
	}
	s.Touch()
	return out, nil
}

// dropUnused removes the files a failed publish stored. A server that stops
// before this leaves them until the site's next version, or its end. It locks
// the site, so that it cannot take the files of a version just going live.
func (s *Service) dropUnused(ctx context.Context, site pgtype.UUID) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if _, err := q.SiteByIDForUpdate(ctx, site); err != nil {
			return err
		}
		return q.PruneSiteBlobs(ctx, site)
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.WarnContext(ctx, "files of a failed publish are left", "event", "hosting.prune_failed", "site_id", site.String(), "error", err.Error())
	}
}

var (
	errDownloadsOff = refuse("download_off", "This igloo does not allow downloads, so its folders cannot be published.")
	// errOvertaken: another publish of the site dropped files this one shares.
	errOvertaken = refuse("version", "Another version of this site was published at the same moment. Publish again.")
	// errPublished: another instance has just published the request.
	errPublished = errors.New("hosting: the request is published already")
)

// publishable says why a version of ig's files cannot go on site, or nil.
func (s *Service) publishable(site store.Site, ig store.Igloo) error {
	switch {
	case site.Type != "static_snapshot":
		return refuse("type", "Only a published snapshot site is published.")
	case site.State == "suspended":
		return refuse("suspended", "This site is suspended. %s", site.StateReason)
	case ig.NetworkCutAt.Valid || ig.Status == "quarantined":
		return refuse("network_cut", "IT has cut this igloo off from the network, so nothing goes live from it.")
	case s.Keys == nil:
		return refuse("igloo_unavailable", "Iglu has no site storage set up.")
	case downloads.LevelOf(ig.SettingsJson) == "off":
		return errDownloadsOff
	}
	return nil
}

// PublishApproved puts an approved request's files on its site, once: it is
// the Publish of the downloads service. The igloo need not run; its downloads
// must not have been switched off since.
func (s *Service) PublishApproved(ctx context.Context, req downloads.Request, files io.Reader) (why string, err error) {
	site, _, _, err := s.toPublish(ctx, req.SiteID)
	if err == nil {
		_, err = s.publish(ctx, audit.Actor{UserID: req.RequesterID, Display: req.RequesterName}, site, files, req.TotalBytes, nil, map[string]any{"request": req.ID},
			func(q *store.Queries, _ store.Igloo, manifest []manifestEntry) error {
				var id pgtype.UUID
				_ = id.Scan(req.ID) // from the database
				if n, err := q.TakeSiteRequest(ctx, store.TakeSiteRequestParams{ID: id, SiteID: site.ID}); err != nil || n == 0 {
					return cmp.Or(err, errPublished)
				}
				if !slices.EqualFunc(manifest, req.Files, func(m manifestEntry, f downloads.File) bool { return m.Path == f.Path && m.SHA256 == f.SHA256 }) {
					return fmt.Errorf("hosting: the staged files of request %s are not the ones approved", req.ID)
				}
				return nil
			})
	}
	var no *Refusal
	switch {
	case errors.Is(err, errPublished):
		return "", nil
	case errors.Is(err, errOvertaken): // tried again
		return "", err
	case errors.As(err, &no):
		return no.Message, nil
	case errors.Is(err, ErrNotFound):
		return "The site has ended.", nil
	}
	return "", err
}

// release makes the stored files the site's next version, live, and audits it.
func (s *Service) release(ctx context.Context, q *store.Queries, tx pgx.Tx, by audit.Actor, site store.Site, manifest []manifestEntry, total int64, details map[string]any) (store.Site, error) {
	number, err := q.NextSiteVersion(ctx, site.ID)
	if err != nil {
		return site, err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return site, err
	}
	var user pgtype.UUID
	_ = user.Scan(by.UserID)                                                                                                       // empty for Iglu itself
	if err := q.InsertSiteVersion(ctx, store.InsertSiteVersionParams{SiteID: site.ID, Number: number, Files: int32(len(manifest)), //nolint:gosec // at most maxSnapshotFiles
		Bytes: total, Manifest: raw, CreatedBy: user}); err != nil {
		return site, err
	}
	row, err := s.goLive(ctx, q, site, number)
	if err != nil {
		return site, err
	}
	details["version"], details["files"], details["bytes"] = number, len(manifest), total
	return row, s.record(ctx, tx, by, "site.publish", row, details)
}

// Rollback makes an earlier version live again.
func (s *Service) Rollback(ctx context.Context, by audit.Actor, id string, number int) (Site, error) {
	var out Site
	err := s.locked(ctx, id, func(ctx context.Context, q *store.Queries, tx pgx.Tx, old store.Site, _ store.Igloo, l Limits) error {
		v, err := q.SiteVersion(ctx, store.SiteVersionParams{SiteID: old.ID, Number: int32(number)}) //nolint:gosec // looked up, never stored
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse("version", "This site has no version %d.", number)
		}
		if err != nil {
			return err
		}
		row, err := s.goLive(ctx, q, old, v.Number)
		if err != nil {
			return err
		}
		out = s.view(ctx, row, l.MaxExposure)
		return s.record(ctx, tx, by, "site.rollback", row, map[string]any{"version": v.Number, "from": old.LiveVersion.Int32})
	})
	if err == nil {
		s.Touch()
	}
	return out, err
}

// goLive serves version number, and prunes versions beyond the newest few.
func (s *Service) goLive(ctx context.Context, q *store.Queries, old store.Site, number int32) (store.Site, error) {
	row, err := q.SetSiteVersion(ctx, store.SetSiteVersionParams{ID: old.ID, LiveVersion: pgtype.Int4{Int32: number, Valid: true}})
	if err != nil {
		return row, err
	}
	if row.State != "paused" {
		if row, err = q.SetSiteState(ctx, store.SetSiteStateParams{ID: old.ID, State: "live"}); err != nil {
			return row, err
		}
	}
	if err := q.PruneSiteVersions(ctx, store.PruneSiteVersionsParams{SiteID: old.ID, Live: number, Keep: keepVersions}); err != nil {
		return row, err
	}
	return row, q.PruneSiteBlobs(ctx, old.ID)
}

// store seals each regular file of the tar and returns the manifest. It
// refuses anything but plain relative paths, dotfiles and more than the
// limits, whatever the agent sent.
func (s *Service) store(ctx context.Context, q *store.Queries, site pgtype.UUID, stream io.Reader, limit int64,
	scan func(string, []byte) []downloads.Finding) ([]manifestEntry, int64, []downloads.Finding, error) {
	tr := tar.NewReader(stream)
	var found []downloads.Finding
	var manifest []manifestEntry
	var total int64
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return manifest, total, found, nil
		}
		if err != nil {
			return nil, 0, nil, fmt.Errorf("hosting: the snapshot could not be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := h.Name
		if !publishes(name) || seen[name] {
			return nil, 0, nil, refuse("folder", "The snapshot holds a file Iglu does not publish: %q.", name)
		}
		if total += h.Size; total > limit || len(manifest) >= maxSnapshotFiles {
			return nil, 0, nil, refuse("folder", "The folder is over %d MB or %d files. Publish a smaller folder.", limit>>20, maxSnapshotFiles)
		}
		body, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, 0, nil, err
		}
		if scan != nil && len(found) < maxWarnings {
			found = append(found, scan(name, body)...)
		}
		sum := sha256.Sum256(body)
		sealed, err := s.Keys.Seal(body, blobContext(site, sum[:]))
		if err != nil {
			return nil, 0, nil, err
		}
		if err := q.PutSiteBlob(ctx, store.PutSiteBlobParams{SiteID: site, Sha256: sum[:], Size: int64(len(body)), Sealed: sealed}); err != nil {
			return nil, 0, nil, err
		}
		seen[name] = true
		manifest = append(manifest, manifestEntry{Path: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])})
	}
}

// publishes says whether a snapshot may hold a file of this name: a plain
// relative path without dotfiles.
func publishes(name string) bool {
	return name == path.Clean(name) && !path.IsAbs(name) && !strings.HasPrefix(name, "../") && !hidden(name)
}

func hidden(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// blobContext binds a sealed file to its site and content.
func blobContext(site pgtype.UUID, sum []byte) []byte {
	return append(append([]byte("iglu-site-blob:"), site.Bytes[:]...), sum...)
}

const (
	// largeFile and up is read and decrypted at most len(largeLoads) at a time,
	// and is part of largeHeld.
	largeFile = 8 << 20
	// largeHeld is how much of different large files is held in memory at once:
	// one file of any size, or several up to this.
	largeHeld = 1 << 30
	// stalled ends an answer whose browser takes nothing for this long, so it
	// does not hold a file for ever.
	stalled = time.Minute
)

var (
	largeLoads = make(chan struct{}, 2)
	errBusy    = errors.New("hosting: too many large files are being served")
)

// snapshots caches the live manifest of each snapshot site, and holds the
// files being served now.
type snapshots struct {
	mu   sync.Mutex
	byID map[[16]byte]snapshotFiles
	open map[string]*sharedBody // by site and content
	// large is the total size of the large files in open.
	large int64
}

// sharedBody is one file's content in memory, for every request serving it.
type sharedBody struct {
	once  sync.Once
	data  []byte
	err   error
	users int
}

// body returns a file's content, loading it only if no request is serving it
// now. Call release once the response is written.
func (c *snapshots) body(key string, size int64, load func() ([]byte, error)) (data []byte, release func(), err error) {
	large := size >= largeFile
	if !large {
		size = 0
	}
	c.mu.Lock()
	b := c.open[key]
	if b == nil {
		if large && c.large > 0 && c.large+size > largeHeld {
			c.mu.Unlock()
			return nil, func() {}, errBusy
		}
		c.large += size
		if c.open == nil {
			c.open = map[string]*sharedBody{}
		}
		b = &sharedBody{}
		c.open[key] = b
	}
	b.users++
	c.mu.Unlock()
	b.once.Do(func() {
		if large {
			largeLoads <- struct{}{}
			defer func() { <-largeLoads }()
		}
		b.data, b.err = load()
	})
	return b.data, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if b.users--; b.users == 0 {
			delete(c.open, key)
			c.large -= size
		}
	}, b.err
}

// answer is a published file on its way to a browser. It ends once the request
// does, so a viewer who loses the site gets no more of it (spec §24.6).
type answer struct {
	io.ReadSeeker
	ctx  context.Context //nolint:containedctx // it lives as long as the request
	conn *http.ResponseController
}

func (a answer) Read(p []byte) (int, error) {
	if err := a.ctx.Err(); err != nil {
		return 0, err
	}
	_ = a.conn.SetWriteDeadline(time.Now().Add(stalled)) // a test's recorder has none
	return a.ReadSeeker.Read(p)
}

// has says whether an If-None-Match header names etag (RFC 9110 §13.1.2).
func has(ifNoneMatch, etag string) bool {
	for _, t := range strings.Split(ifNoneMatch, ",") {
		if t = strings.TrimSpace(t); t == "*" || strings.TrimPrefix(t, "W/") == etag {
			return true
		}
	}
	return false
}

type snapshotFiles struct {
	version int32
	at      time.Time
	files   map[string]manifestEntry // by path
}

// held are the sites with a cached file list.
func (c *snapshots) held() []pgtype.UUID {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]pgtype.UUID, 0, len(c.byID))
	for id := range c.byID {
		out = append(out, pgtype.UUID{Bytes: id, Valid: true})
	}
	return out
}

func (c *snapshots) drop(site pgtype.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byID, site.Bytes)
}

// Snapshot serves a snapshot site's live version from site storage (spec
// §24.2), as the agent serves a live folder: the site's index file for a
// folder and, with its fallback on, for an unknown path without an extension; never a listing or a dotfile.
func (s *Service) Snapshot(site store.Site) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		files, err := s.manifest(r.Context(), site)
		if err != nil {
			render(w, http.StatusBadGateway, pageDown, map[string]string{"Name": site.Name})
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		served := ""
		for _, try := range []string{name, path.Join(name, site.IndexFile)} {
			if _, ok := files.files[try]; ok && try != "" && !hidden(try) {
				served = try
				break
			}
		}
		if served == "" && site.SpaFallback && path.Ext(name) == "" {
			if _, ok := files.files[site.IndexFile]; ok {
				served = site.IndexFile
			}
		}
		if served == "" {
			render(w, http.StatusNotFound, pageNotFound, map[string]string{"Name": site.Name})
			return
		}
		entry := files.files[served]
		etag := `"` + entry.SHA256 + `"`
		w.Header().Set("ETag", etag)
		// The manifest is enough to answer a browser that has the file.
		if has(r.Header.Get("If-None-Match"), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		raw, _ := hex.DecodeString(entry.SHA256)
		// Others may wait on this load, so it outlives the request that began it.
		ctx := context.WithoutCancel(r.Context())
		body, release, err := s.snaps.body(string(site.ID.Bytes[:])+string(raw), entry.Size, func() ([]byte, error) {
			sealed, err := store.New(s.pool).SiteBlob(ctx, store.SiteBlobParams{SiteID: site.ID, Sha256: raw})
			if err != nil {
				return nil, err
			}
			return s.Keys.Open(sealed, blobContext(site.ID, raw))
		})
		defer release()
		if errors.Is(err, errBusy) {
			w.Header().Del("ETag")
			w.Header().Set("Retry-After", "30")
			render(w, http.StatusServiceUnavailable, pageBusy, map[string]string{"Name": site.Name})
			return
		}
		if err != nil {
			w.Header().Del("ETag")
			render(w, http.StatusBadGateway, pageDown, map[string]string{"Name": site.Name})
			return
		}
		conn := http.NewResponseController(w)
		defer func() { _ = conn.SetWriteDeadline(time.Time{}) }() // the connection may serve another request
		http.ServeContent(w, r, path.Base(served), files.at, answer{bytes.NewReader(body), r.Context(), conn})
	})
}

func (s *Service) manifest(ctx context.Context, site store.Site) (snapshotFiles, error) {
	s.snaps.mu.Lock()
	got, ok := s.snaps.byID[site.ID.Bytes]
	s.snaps.mu.Unlock()
	if ok && got.version == site.LiveVersion.Int32 {
		return got, nil
	}
	v, err := store.New(s.pool).SiteVersion(ctx, store.SiteVersionParams{SiteID: site.ID, Number: site.LiveVersion.Int32})
	if err != nil {
		return snapshotFiles{}, err
	}
	var entries []manifestEntry
	_ = json.Unmarshal(v.Manifest, &entries) // written by store
	got = snapshotFiles{version: v.Number, at: v.CreatedAt.Time, files: make(map[string]manifestEntry, len(entries))}
	for _, e := range entries {
		got.files[e.Path] = e
	}
	s.snaps.mu.Lock()
	if s.snaps.byID == nil {
		s.snaps.byID = map[[16]byte]snapshotFiles{}
	}
	s.snaps.byID[site.ID.Bytes] = got
	s.snaps.mu.Unlock()
	return got, nil
}

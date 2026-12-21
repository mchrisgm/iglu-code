package hosting

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// maxSnapshotFiles is the most files a published snapshot holds (spec §24.2).
const maxSnapshotFiles = 5000

// keepVersions is how many published versions a site keeps, besides the live one.
const keepVersions = 10

// Fetch copies a folder out of the site's igloo as a tar, within the limits.
type Fetch func(ctx context.Context, folder string, maxBytes int64, maxFiles int) (io.ReadCloser, error)

// Sealer encrypts what a snapshot stores (Iglu's keyring).
type Sealer interface {
	Seal(plaintext, context []byte) ([]byte, error)
	Open(ciphertext, context []byte) ([]byte, error)
}

// Publish copies a snapshot site's folder into encrypted site storage as a
// new version and makes it live (spec §24.2). Publishing copies data out of
// the igloo, so it follows the igloo's file download level.
func (s *Service) Publish(ctx context.Context, by audit.Actor, id string, fetch Fetch) (Site, error) {
	var out Site
	err := s.locked(ctx, id, func(q *store.Queries, tx pgx.Tx, old store.Site, ig store.Igloo, l Limits) error {
		switch {
		case old.Type != "static_snapshot":
			return refuse("type", "Only a published snapshot site is published.")
		case old.State == "suspended":
			return refuse("suspended", "This site is suspended. %s", old.StateReason)
		case s.Keys == nil:
			return refuse("igloo_unavailable", "Iglu has no site storage set up.")
		}
		var level struct {
			Download string `json:"features.file_download"`
		}
		_ = json.Unmarshal(ig.SettingsJson, &level) // checked when stored
		switch level.Download {
		case "on":
		case "approval":
			// shortcut: snapshots are not sent through download approval yet (#298); until they are, approval-level igloos cannot publish.
			return refuse("download_approval", "This igloo's downloads need approval, so publishing does too, and publishing cannot ask for approval yet.")
		default:
			return refuse("download_off", "This igloo does not allow downloads, so its folders cannot be published.")
		}
		if ig.Status != "running" {
			return refuse("igloo_unavailable", "Start the igloo to publish from it.")
		}
		limitMB := 100
		_ = s.Settings.Decode("hosting.snapshot_max_mb", &limitMB) // the default when unreadable
		stream, err := fetch(ctx, old.Folder.String, int64(limitMB)<<20, maxSnapshotFiles)
		if err != nil {
			return err
		}
		defer func() { _ = stream.Close() }()
		manifest, total, err := s.store(ctx, q, old.ID, stream, int64(limitMB)<<20)
		if err != nil {
			return err
		}
		if len(manifest) == 0 {
			return refuse("folder", "The folder %s has no files to publish.", old.Folder.String)
		}
		number, err := q.NextSiteVersion(ctx, old.ID)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(manifest)
		if err != nil {
			return err
		}
		var user pgtype.UUID
		_ = user.Scan(by.UserID)                                                                                                      // empty for Iglu itself
		if err := q.InsertSiteVersion(ctx, store.InsertSiteVersionParams{SiteID: old.ID, Number: number, Files: int32(len(manifest)), //nolint:gosec // at most maxSnapshotFiles
			Bytes: total, Manifest: raw, CreatedBy: user}); err != nil {
			return err
		}
		row, err := s.goLive(ctx, q, old, number)
		if err != nil {
			return err
		}
		out = s.view(row, l.MaxExposure)
		return s.record(ctx, tx, by, "site.publish", row, map[string]any{"version": number, "files": len(manifest), "bytes": total})
	})
	if err == nil {
		s.bump()
	}
	return out, err
}

// Rollback makes an earlier version live again.
func (s *Service) Rollback(ctx context.Context, by audit.Actor, id string, number int) (Site, error) {
	var out Site
	err := s.locked(ctx, id, func(q *store.Queries, tx pgx.Tx, old store.Site, _ store.Igloo, l Limits) error {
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
		out = s.view(row, l.MaxExposure)
		return s.record(ctx, tx, by, "site.rollback", row, map[string]any{"version": v.Number, "from": old.LiveVersion.Int32})
	})
	if err == nil {
		s.bump()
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
func (s *Service) store(ctx context.Context, q *store.Queries, site pgtype.UUID, stream io.Reader, limit int64) ([]manifestEntry, int64, error) {
	tr := tar.NewReader(stream)
	var manifest []manifestEntry
	var total int64
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return manifest, total, nil
		}
		if err != nil {
			return nil, 0, fmt.Errorf("hosting: the snapshot could not be read: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		name := h.Name
		if name != path.Clean(name) || path.IsAbs(name) || strings.HasPrefix(name, "../") || hidden(name) || seen[name] {
			return nil, 0, refuse("folder", "The snapshot holds a file Iglu does not publish: %q.", name)
		}
		if total += h.Size; total > limit || len(manifest) >= maxSnapshotFiles {
			return nil, 0, refuse("folder", "The folder is over %d MB or %d files. Publish a smaller folder.", limit>>20, maxSnapshotFiles)
		}
		body, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, 0, err
		}
		sum := sha256.Sum256(body)
		sealed, err := s.Keys.Seal(body, blobContext(site, sum[:]))
		if err != nil {
			return nil, 0, err
		}
		if err := q.PutSiteBlob(ctx, store.PutSiteBlobParams{SiteID: site, Sha256: sum[:], Size: int64(len(body)), Sealed: sealed}); err != nil {
			return nil, 0, err
		}
		seen[name] = true
		manifest = append(manifest, manifestEntry{Path: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:])})
	}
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

// snapshots caches the live manifest of each snapshot site.
type snapshots struct {
	mu   sync.Mutex
	byID map[[16]byte]snapshotFiles
}

type snapshotFiles struct {
	version int32
	at      time.Time
	files   map[string]string // path to SHA-256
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
// §24.2), as the agent serves a live folder: index.html for a folder and
// for an unknown path without an extension, never a listing or a dotfile.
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
		for _, try := range []string{name, path.Join(name, "index.html")} {
			if _, ok := files.files[try]; ok && try != "" && !hidden(try) {
				served = try
				break
			}
		}
		if served == "" && path.Ext(name) == "" {
			if _, ok := files.files["index.html"]; ok {
				served = "index.html"
			}
		}
		if served == "" {
			render(w, http.StatusNotFound, pageNotFound, map[string]string{"Name": site.Name})
			return
		}
		sum := files.files[served]
		raw, _ := hex.DecodeString(sum)
		sealed, err := store.New(s.pool).SiteBlob(r.Context(), store.SiteBlobParams{SiteID: site.ID, Sha256: raw})
		var body []byte
		if err == nil {
			body, err = s.Keys.Open(sealed, blobContext(site.ID, raw))
		}
		if err != nil {
			render(w, http.StatusBadGateway, pageDown, map[string]string{"Name": site.Name})
			return
		}
		w.Header().Set("ETag", `"`+sum+`"`)
		http.ServeContent(w, r, path.Base(served), files.at, bytes.NewReader(body))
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
	got = snapshotFiles{version: v.Number, at: v.CreatedAt.Time, files: make(map[string]string, len(entries))}
	for _, e := range entries {
		got.files[e.Path] = e.SHA256
	}
	s.snaps.mu.Lock()
	if s.snaps.byID == nil {
		s.snaps.byID = map[[16]byte]snapshotFiles{}
	}
	s.snaps.byID[site.ID.Bytes] = got
	s.snaps.mu.Unlock()
	return got, nil
}

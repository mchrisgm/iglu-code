package downloads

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
	"log/slog"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Rules is an igloo's download_approval object (spec §16.1).
type Rules struct {
	Approvers             []string `json:"approvers"`
	MinApprovals          int      `json:"min_approvals"`
	SelfApproveBelowKB    int      `json:"self_approve_below_kb"`
	MaxFileMB             int      `json:"max_file_mb"`
	AllowedExtensions     []string `json:"allowed_extensions"`
	BlockedExtensions     []string `json:"blocked_extensions"`
	DLPScan               string   `json:"dlp_scan"`
	DLPPatterns           []string `json:"dlp_patterns"`
	JustificationRequired bool     `json:"justification_required"`
	LinkExpiryHours       int      `json:"link_expiry_hours"`
	LinkMaxUses           int      `json:"link_max_uses"`
	NotifyOwner           bool     `json:"notify_owner_on_download"`
}

// Level is how an igloo's files may leave it: off, approval or on.
type Level string

// downloadField is the policy field that says so.
const downloadField = "features.file_download"

// LevelOf reads an igloo's download level from its settings. The rules are
// not among them: they come from the requester's policies when they ask.
func LevelOf(raw []byte) Level {
	var s struct {
		Level Level `json:"features.file_download"`
	}
	_ = json.Unmarshal(raw, &s) // checked when stored; a missing level is off
	if s.Level != "approval" && s.Level != "on" {
		s.Level = "off"
	}
	return s.Level
}

// File is one staged file: its path in the work folder, size, SHA-256 and
// MIME type from its content (spec §16.2 step 3).
type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	MIME   string `json:"mime"`
}

// Request is a download request.
type Request struct {
	// Kind is Files, Duplicate or Work.
	Kind                                                                      string
	ID, IglooID, IglooName, RequesterID, RequesterName, Justification, Status string
	// SiteID and SiteName are set when approving puts the files on a
	// published site instead of giving a link (spec §24.2).
	SiteID, SiteName string
	// Files are every file, except in a list, which holds the first 20 of
	// FileCount.
	Files                    []File
	FileCount                int
	TotalBytes               int64
	Checks                   Checks
	Rules                    Rules
	ApprovalsNeeded          int
	AutoApproved, Staged     bool
	CreatedAt, ExpiresAt     time.Time
	DecidedAt, LinkExpiresAt *time.Time
	UsesLeft                 *int
}

// Checks is what the checks found (spec §16.2 step 4).
type Checks struct {
	Findings []Finding `json:"findings"`
	// Work is what an export of the work folder holds.
	Work *Packed `json:"work,omitempty"`
}

// Finding is one DLP match, with the matched text masked.
type Finding struct {
	File   string `json:"file"`
	Rule   string `json:"rule"`
	Line   int    `json:"line"`
	Masked string `json:"masked"`
}

// Stage streams the chosen files of the igloo's work folder as a tar, or
// refuses with an *agentapi.Refused.
type Stage func(ctx context.Context, paths []string, maxBytes int64) (io.ReadCloser, error)

// Ask is a download request as the person submits it.
type Ask struct {
	IglooID, IglooName, RequesterID string
	Settings                        []byte
	Paths                           []string
	Justification                   string
	// Site asks to publish a folder instead: the stage sends whatever it
	// holds, and Paths is empty.
	Site *Site
}

// Site is the published site a request's files are for (spec §24.2).
type Site struct {
	ID, Name string
	MaxFiles int
	MaxBytes int64
	// Keep says whether a site may hold a file of this name.
	Keep func(name string) bool
}

// Service runs download requests.
type Service struct {
	pool *store.DB
	// Dir is the staging store (DOWNLOAD_STAGING_PATH), on encrypted storage.
	Dir string
	// TTL is how long a request waits for a decision (downloads.request_ttl_hours).
	TTL func() time.Duration
	// ExportMax is how many bytes of files an export of a work folder holds
	// at most.
	ExportMax func() int64
	Now       func() time.Time
	// Patterns is the DLP library a scan reads.
	Patterns *Patterns
	// Policy reads a person's download rules and the groups that set approval.
	Policy Policy
	// Notify tells approvers and requesters.
	Notify *notify.Service
	// Across says whether an information barrier stands between the requester
	// and a candidate approver (spec §5.9); nil means there are no barriers.
	Across func(ctx context.Context, requester, candidate string) (bool, error)
	// Holders lists who holds one of the named roles over a person, for
	// role:<name> approvers; nil means nobody does.
	Holders func(ctx context.Context, roles []string, person string) ([]string, error)
	// Audit records what the sweep ends for suspended people.
	Audit *audit.Log
	// Publish puts an approved request's files, sent as a tar, on its site,
	// once. why is what the site refuses; an error is tried again.
	Publish func(ctx context.Context, req Request, files io.Reader) (why string, err error)

	// work are the exports being made here, packing the few that may be made
	// at once, beat how often each says that it goes on, and limit how long it
	// may take.
	work        sync.WaitGroup
	packing     chan struct{}
	beat, limit time.Duration

	mu sync.Mutex
	// staging counts the requests whose files are being copied here, by person.
	staging map[string]int
}

// What one person's requests may keep in the staging store, which holds
// everybody's downloads, exports and sites.
const (
	maxWaiting = 20 // requests without a decision
	maxHeld    = 5  // times the largest request the person's rules allow, in bytes
	maxStaging = 3  // requests whose files are being copied at once, on each server
)

// roomFor says why the person has no room for another request, or for one more
// of size bytes: nil when there is.
func (s *Service) roomFor(ctx context.Context, q *store.Queries, person string, rules Rules, size int64) error {
	held, err := q.HeldDownloads(ctx, store.HeldDownloadsParams{RequesterID: pgUUID(person), Now: pgtype.Timestamptz{Time: s.Now(), Valid: true}})
	switch most := maxHeld * int64(max(rules.MaxFileMB, 1)) << 20 * agentapi.MaxStagedFiles; {
	case err != nil:
		return fmt.Errorf("downloads: the person's requests: %w", err)
	case held.Waiting >= maxWaiting:
		return tooMany(fmt.Sprintf("%d of your requests wait for a decision already. Ask again when some of them are decided.", held.Waiting))
	case held.Bytes >= most || held.Bytes+size > most:
		return tooMany(fmt.Sprintf("Iglu keeps at most %d MB of files for one person, and your earlier requests hold %d MB. Download what is ready first; rejected files go after 7 days.", most>>20, held.Bytes>>20))
	}
	return nil
}

func tooMany(message string) *Problem { return &Problem{Code: "too_many", Message: message} }

// startStaging counts one more request whose files are copied here, until the
// returned func is called.
func (s *Service) startStaging(person string) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.staging[person] >= maxStaging {
		return nil, tooMany(fmt.Sprintf("Iglu is still copying the files of %d of your requests. Ask again when they are done.", maxStaging))
	}
	s.staging[person]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.staging[person]--; s.staging[person] == 0 {
			delete(s.staging, person)
		}
	}, nil
}

// New returns a Service staging files in dir.
func New(pool *pgxpool.Pool, dir string, ttl func() time.Duration) *Service {
	return &Service{pool: store.Route(pool), Dir: dir, TTL: ttl, Now: time.Now, Patterns: NewPatterns(pool), packing: make(chan struct{}, 2), staging: map[string]int{},
		ExportMax: func() int64 { return 10 << 30 }}
}

// Submit stages the files and stores the request (spec §16.2 steps 2 and 3).
func (s *Service) Submit(ctx context.Context, ask Ask, stage Stage) (Request, error) {
	level := LevelOf(ask.Settings)
	if s.Policy == nil {
		return Request{}, &Problem{Code: "unavailable", Message: "Iglu cannot read download rules yet."}
	}
	rules, granting, err := s.Policy(ctx, ask.RequesterID, downloadField)
	if err != nil {
		return Request{}, fmt.Errorf("downloads: rules: %w", err)
	}
	ask.Justification = strings.TrimSpace(ask.Justification)
	switch {
	case s.Dir == "":
		return Request{}, noStaging
	case level == "off":
		return Request{}, &Problem{Code: "download_off", Message: "This igloo does not allow downloads."}
	case ask.Site == nil && (len(ask.Paths) == 0 || len(ask.Paths) > agentapi.MaxStagedFiles):
		return Request{}, invalid("paths", fmt.Sprintf("Choose 1 to %d files.", agentapi.MaxStagedFiles))
	case len(ask.Justification) > 2000:
		return Request{}, invalid("justification", "Keep the reason to 2,000 characters.")
	case level == "approval" && rules.JustificationRequired && ask.Justification == "":
		return Request{}, invalid("justification", "Say why these files need to leave the igloo.")
	}
	for i, p := range ask.Paths { // as the agent names them, so the tar matches
		ask.Paths[i] = pathpkg.Clean("/" + p)[1:]
		if ask.Paths[i] == "" || slices.Contains(ask.Paths[:i], ask.Paths[i]) {
			return Request{}, invalid("paths", "Choose each file once, by its path in the work folder.")
		}
	}
	limit := int64(max(rules.MaxFileMB, 1)) << 20 * int64(len(ask.Paths))
	if ask.Site != nil {
		limit = ask.Site.MaxBytes
	}
	if level == "on" || ask.Site != nil {
		rules.AllowedExtensions = nil // only a download under approval asks for listed types (spec §16.1)
	}
	if ask.Site == nil {
		if err := s.roomFor(ctx, store.New(s.pool), ask.RequesterID, rules, 0); err != nil {
			return Request{}, err
		}
		done, err := s.startStaging(ask.RequesterID)
		if err != nil {
			return Request{}, err
		}
		defer done()
	}
	id := uuid.New()
	dir := filepath.Join(s.Dir, id.String())
	files, err := s.receive(ctx, dir, ask, limit, stage)
	if err != nil {
		_ = os.RemoveAll(dir)
		return Request{}, err
	}
	blocked, findings, err := s.check(ctx, dir, files, rules)
	if err == nil && len(blocked) > 0 {
		metrics.Downloads.WithLabelValues("blocked").Inc()
		err = &Problem{Code: "blocked", Message: "Some files cannot be downloaded: " + blocked[0].File + ". " + blocked[0].Reason, Field: "paths", Blocked: blocked[:min(len(blocked), 100)]}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return Request{}, err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	filesJSON, _ := json.Marshal(files)
	rulesJSON, _ := json.Marshal(rules)
	if findings == nil {
		findings = []Finding{}
	}
	checksJSON, _ := json.Marshal(Checks{Findings: findings})
	groups := groupIDs(granting)
	// In on mode a request is approved at once and DLP only warns (spec §16.1);
	// under approval, small clean requests approve themselves (step 5), but a
	// site is for other people to read, so someone always looks at it.
	auto := ask.Site == nil && (level == "on" || rules.SelfApproveBelowKB > 0 && total < int64(rules.SelfApproveBelowKB)<<10 && len(findings) == 0)
	needed := min(max(rules.MinApprovals, 1), 2)
	var approvers []pgtype.UUID
	if !auto {
		if approvers, err = s.enoughApprovers(ctx, ask.RequesterID, rules, groups, needed); err != nil {
			_ = os.RemoveAll(dir)
			return Request{}, err
		}
	}
	pid := pgtype.UUID{Bytes: id, Valid: true}
	var site Site
	if ask.Site != nil {
		site = *ask.Site
	}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if ask.Site != nil {
			// One at a time, so that two asked at once do not both wait.
			if _, err := q.SiteByIDForUpdate(ctx, pgUUID(site.ID)); err != nil {
				return err
			}
			if err := q.ReplaceSiteRequests(ctx, store.ReplaceSiteRequestsParams{SiteID: pgUUID(site.ID), Now: pgtype.Timestamptz{Time: s.Now(), Valid: true}}); err != nil {
				return err
			}
		} else {
			if err := q.LockDownloadsOf(ctx, ask.RequesterID); err != nil {
				return err
			}
			if err := s.roomFor(ctx, q, ask.RequesterID, rules, total); err != nil {
				return err
			}
		}
		if _, err := q.InsertDownloadRequest(ctx, store.InsertDownloadRequestParams{
			ID: pid, Kind: Files, Status: "pending", IglooID: pgUUID(ask.IglooID), IglooName: ask.IglooName, RequesterID: pgUUID(ask.RequesterID),
			Justification: ask.Justification, Files: filesJSON, TotalBytes: total, Checks: checksJSON, Rules: rulesJSON, GroupIds: groups, SiteID: pgUUID(site.ID), SiteName: site.Name,
			ApprovalsNeeded: int32(needed), //nolint:gosec // G115: 1 or 2
			ExpiresAt:       pgtype.Timestamptz{Time: s.Now().Add(s.TTL()), Valid: true},
		}); err != nil {
			return err
		}
		if auto {
			return q.AutoApproveDownload(ctx, store.AutoApproveDownloadParams{ID: pid,
				LinkExpiresAt: pgtype.Timestamptz{Time: s.Now().Add(time.Duration(max(rules.LinkExpiryHours, 1)) * time.Hour), Valid: true},
				UsesLeft:      pgtype.Int4{Int32: int32(max(rules.LinkMaxUses, 1)), Valid: true}, //nolint:gosec // G115: a policy number, far below 2^31
			})
		}
		return q.AddDownloadApprovers(ctx, store.AddDownloadApproversParams{RequestID: pid, UserIds: approvers})
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		return Request{}, fmt.Errorf("downloads: store the request: %w", err)
	}
	if auto {
		metrics.Downloads.WithLabelValues("auto_approved").Inc()
	}
	req, err := s.Get(ctx, id.String())
	if err == nil && !auto {
		s.tellApprovers(ctx, req, approvers)
	}
	return req, err
}

// tellApprovers tells the people who may decide a request that it waits. They
// may all know who asks: they decide on it.
func (s *Service) tellApprovers(ctx context.Context, req Request, approvers []pgtype.UUID) {
	if s.Notify == nil {
		return
	}
	to := make([]string, len(approvers))
	for i, a := range approvers {
		to[i] = a.String()
	}
	title, body := req.RequesterName+" asks to download files", fmt.Sprintf("%d file(s) from %s: %s", len(req.Files), req.IglooName, req.Justification)
	switch {
	case req.Kind == Work:
		w := req.Checks.Work
		title = req.RequesterName + " asks to export the work of " + req.IglooName
		body = fmt.Sprintf("%d file(s), %d MB: %s", w.Files, (w.Bytes+1<<20-1)>>20, req.Justification)
	case req.Kind == Duplicate:
		title, body = req.RequesterName+" asks to duplicate an igloo", req.IglooName+": "+req.Justification
	case req.SiteID != "":
		title = req.RequesterName + " asks to publish the site " + req.SiteName
	}
	if _, err := s.Notify.Send(ctx, to, notify.Notice{Kind: notify.DownloadPending, Asks: "download_request", Title: title, Body: body, Link: "/approvals/downloads/" + req.ID}); err != nil {
		slog.WarnContext(ctx, "approvers were not told of a download request", "event", "downloads.notify_failed", "error", err.Error())
	}
}

// inTx runs fn in one transaction.
func (s *Service) inTx(ctx context.Context, fn func(*store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// receive writes the staged tar into dir, one file per chosen path, or every
// file of a site's folder, named by its position so no path from the igloo
// ever names a file on the host.
func (s *Service) receive(ctx context.Context, dir string, ask Ask, maxBytes int64, stage Stage) ([]File, error) {
	stream, err := stage(ctx, ask.Paths, maxBytes)
	var refused *agentapi.Refused
	switch {
	case errors.As(err, &refused) && refused.Status == agentapi.SnapshotTooLarge:
		return nil, invalid("paths", fmt.Sprintf("The files come to more than %d MB.", maxBytes>>20))
	case errors.As(err, &refused) && refused.Status < 500:
		return nil, invalid("paths", refused.Message)
	case err != nil:
		return nil, err
	}
	defer func() { _ = stream.Close() }()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("downloads: staging folder: %w", err)
	}
	want := map[string]int{}
	for i, p := range ask.Paths {
		want[p] = i
	}
	files := make([]File, len(ask.Paths))
	var total int64
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("downloads: read the staged files: %w", err)
		}
		if ask.Site != nil {
			if h.Typeflag != tar.TypeReg {
				continue
			}
			if _, twice := want[h.Name]; twice || !ask.Site.Keep(h.Name) {
				return nil, invalid("paths", fmt.Sprintf("The folder holds a file Iglu does not publish: %q.", h.Name))
			}
			if len(files) == ask.Site.MaxFiles {
				return nil, invalid("paths", fmt.Sprintf("The folder holds more than %d files.", ask.Site.MaxFiles))
			}
			want[h.Name], files = len(files), append(files, File{})
		}
		i, ok := want[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || files[i].Path != "" || h.Size < 0 {
			return nil, fmt.Errorf("downloads: the agent sent %q, which was not asked for", h.Name)
		}
		if total += h.Size; total > maxBytes {
			return nil, invalid("paths", fmt.Sprintf("The files come to more than %d MB.", maxBytes>>20))
		}
		f, err := writeStaged(filepath.Join(dir, strconv.Itoa(i)), io.LimitReader(tr, h.Size), ask.Site == nil)
		if err != nil {
			return nil, err
		}
		f.Path = h.Name
		files[i] = f
	}
	if len(files) == 0 {
		return nil, invalid("paths", "The folder has no files to publish.")
	}
	for i, f := range files {
		if f.Path == "" {
			return nil, fmt.Errorf("downloads: the agent did not send %q", ask.Paths[i])
		}
	}
	return files, nil
}

// writeStaged copies r to name (0600), hashing it and sniffing its type. A
// site's many files are not each synced to disk: their hashes are checked
// again when they are published.
func writeStaged(name string, r io.Reader, sync bool) (File, error) {
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return File{}, fmt.Errorf("downloads: stage a file: %w", err)
	}
	defer func() { _ = out.Close() }()
	h := sha256.New()
	head := make([]byte, 512)
	n, _ := io.ReadFull(r, head)
	head = head[:n]
	size, err := io.Copy(io.MultiWriter(out, h), io.MultiReader(bytes.NewReader(head), r))
	if err != nil {
		return File{}, fmt.Errorf("downloads: stage a file: %w", err)
	}
	if sync {
		if err := out.Sync(); err != nil {
			return File{}, fmt.Errorf("downloads: stage a file: %w", err)
		}
	}
	return File{Size: size, SHA256: hex.EncodeToString(h.Sum(nil)), MIME: http.DetectContentType(head)}, nil
}

// Get returns one request.
func (s *Service) Get(ctx context.Context, id string) (Request, error) {
	row, err := store.New(s.pool).DownloadRequest(ctx, pgUUID(id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, errNoRequest
	}
	if err != nil {
		return Request{}, fmt.Errorf("downloads: request: %w", err)
	}
	return requestOf(row.DownloadRequest, row.RequesterName), nil
}

// Mine returns a person's requests, newest first.
func (s *Service) Mine(ctx context.Context, userID string) ([]Request, error) {
	rows, err := store.New(s.pool).DownloadRequestsOf(ctx, pgUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("downloads: requests: %w", err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		out[i] = requestOf(store.DownloadRequest(r.DownloadRequestsBrief), r.RequesterName)
	}
	return out, nil
}

var noStaging = &Problem{Code: "unavailable", Message: "Iglu has no download staging store set up. Ask an admin to set the download staging folder in Settings."}

var errNoRequest = &Problem{Code: "not_found", Message: "There is no such download request."}

func pgUUID(s string) pgtype.UUID {
	id, err := uuid.Parse(s)
	return pgtype.UUID{Bytes: id, Valid: err == nil}
}

func requestOf(r store.DownloadRequest, requester string) Request {
	out := Request{Kind: r.Kind, ID: r.ID.String(), IglooID: r.IglooID.String(), IglooName: r.IglooName, RequesterID: r.RequesterID.String(), RequesterName: requester,
		Justification: r.Justification, Status: r.Status, SiteName: r.SiteName, FileCount: int(r.FileCount), TotalBytes: r.TotalBytes, ApprovalsNeeded: int(r.ApprovalsNeeded),
		AutoApproved: r.AutoApproved, Staged: r.Staged, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}
	if r.SiteID.Valid {
		out.SiteID = r.SiteID.String()
	}
	_ = json.Unmarshal(r.Files, &out.Files)
	_ = json.Unmarshal(r.Checks, &out.Checks)
	_ = json.Unmarshal(r.Rules, &out.Rules)
	if r.DecidedAt.Valid {
		out.DecidedAt = &r.DecidedAt.Time
	}
	if r.LinkExpiresAt.Valid {
		out.LinkExpiresAt = &r.LinkExpiresAt.Time
	}
	if r.UsesLeft.Valid {
		n := int(r.UsesLeft.Int32)
		out.UsesLeft = &n
	}
	return out
}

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
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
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

// Settings reads an igloo's download level and rules from its settings.
func Settings(raw []byte) (Level, Rules) {
	var s struct {
		Level Level `json:"features.file_download"`
		Rules Rules `json:"features.download_approval"`
	}
	_ = json.Unmarshal(raw, &s) // checked when stored; a missing level is off
	if s.Level != "approval" && s.Level != "on" {
		s.Level = "off"
	}
	return s.Level, s.Rules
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
	ID, IglooID, IglooName, RequesterID, RequesterName, Justification, Status string
	Files                                                                     []File
	TotalBytes                                                                int64
	Checks                                                                    Checks
	Rules                                                                     Rules
	ApprovalsNeeded                                                           int
	AutoApproved, Staged                                                      bool
	CreatedAt, ExpiresAt                                                      time.Time
	DecidedAt, LinkExpiresAt                                                  *time.Time
	UsesLeft                                                                  *int
}

// Checks is what the checks found (spec §16.2 step 4).
type Checks struct {
	Findings []Finding `json:"findings"`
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
}

// Service runs download requests.
type Service struct {
	pool *store.DB
	// Dir is the staging store (DOWNLOAD_STAGING_PATH), on encrypted storage.
	Dir string
	// TTL is how long a request waits for a decision (DOWNLOAD_REQUEST_TTL_HOURS).
	TTL time.Duration
	Now func() time.Time
	// Patterns is the DLP library a scan reads.
	Patterns *Patterns
}

// New returns a Service staging files in dir.
func New(pool *pgxpool.Pool, dir string, ttl time.Duration) *Service {
	return &Service{pool: store.Route(pool), Dir: dir, TTL: ttl, Now: time.Now, Patterns: NewPatterns(pool)}
}

// Submit stages the files and stores the request (spec §16.2 steps 2 and 3).
func (s *Service) Submit(ctx context.Context, ask Ask, stage Stage) (Request, error) {
	level, rules := Settings(ask.Settings)
	ask.Justification = strings.TrimSpace(ask.Justification)
	switch {
	case s.Dir == "":
		return Request{}, &Problem{Code: "unavailable", Message: "Iglu has no download staging store set up. Ask an admin to set IGLU_DOWNLOAD_STAGING_PATH."}
	case level == "off":
		return Request{}, &Problem{Code: "download_off", Message: "This igloo does not allow downloads."}
	case len(ask.Paths) == 0 || len(ask.Paths) > agentapi.MaxStagedFiles:
		return Request{}, invalid("paths", fmt.Sprintf("Choose 1 to %d files.", agentapi.MaxStagedFiles))
	case len(ask.Justification) > 2000:
		return Request{}, invalid("justification", "Keep the reason to 2,000 characters.")
	case level == "approval" && rules.JustificationRequired && ask.Justification == "":
		return Request{}, invalid("justification", "Say why you need these files.")
	}
	id := uuid.New()
	dir := filepath.Join(s.Dir, id.String())
	files, err := s.receive(ctx, dir, ask.Paths, int64(max(rules.MaxFileMB, 1))<<20*int64(len(ask.Paths)), stage)
	if err != nil {
		_ = os.RemoveAll(dir)
		return Request{}, err
	}
	blocked, findings, err := s.check(ctx, dir, files, rules)
	if err == nil && len(blocked) > 0 {
		err = &Problem{Code: "blocked", Message: "Some files cannot be downloaded: " + blocked[0].File + ". " + blocked[0].Reason, Field: "paths", Blocked: blocked}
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
	_, err = store.New(s.pool).InsertDownloadRequest(ctx, store.InsertDownloadRequestParams{
		ID: pgtype.UUID{Bytes: id, Valid: true}, IglooID: pgUUID(ask.IglooID), IglooName: ask.IglooName, RequesterID: pgUUID(ask.RequesterID),
		Justification: ask.Justification, Files: filesJSON, TotalBytes: total, Checks: checksJSON, Rules: rulesJSON, GroupIds: []pgtype.UUID{},
		ApprovalsNeeded: int32(min(max(rules.MinApprovals, 1), 2)), //nolint:gosec // G115: 1 or 2
		ExpiresAt:       pgtype.Timestamptz{Time: s.Now().Add(s.TTL), Valid: true},
	})
	if err != nil {
		_ = os.RemoveAll(dir)
		return Request{}, fmt.Errorf("downloads: store the request: %w", err)
	}
	return s.Get(ctx, id.String())
}

// receive writes the staged tar into dir, one file per chosen path, named by
// its position so no path from the igloo ever names a file on the host.
func (s *Service) receive(ctx context.Context, dir string, paths []string, maxBytes int64, stage Stage) ([]File, error) {
	stream, err := stage(ctx, paths, maxBytes)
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
	for i, p := range paths {
		want[p] = i
	}
	files := make([]File, len(paths))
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
		i, ok := want[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || files[i].Path != "" || h.Size < 0 {
			return nil, fmt.Errorf("downloads: the agent sent %q, which was not asked for", h.Name)
		}
		if total += h.Size; total > maxBytes {
			return nil, invalid("paths", fmt.Sprintf("The files come to more than %d MB.", maxBytes>>20))
		}
		f, err := writeStaged(filepath.Join(dir, strconv.Itoa(i)), io.LimitReader(tr, h.Size))
		if err != nil {
			return nil, err
		}
		f.Path = h.Name
		files[i] = f
	}
	for i, f := range files {
		if f.Path == "" {
			return nil, fmt.Errorf("downloads: the agent did not send %q", paths[i])
		}
	}
	return files, nil
}

// writeStaged copies r to name (0600), hashing it and sniffing its type.
func writeStaged(name string, r io.Reader) (File, error) {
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
	if err := out.Sync(); err != nil {
		return File{}, fmt.Errorf("downloads: stage a file: %w", err)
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
		out[i] = requestOf(r.DownloadRequest, r.RequesterName)
	}
	return out, nil
}

var errNoRequest = &Problem{Code: "not_found", Message: "There is no such download request."}

func pgUUID(s string) pgtype.UUID {
	id, err := uuid.Parse(s)
	return pgtype.UUID{Bytes: id, Valid: err == nil}
}

func requestOf(r store.DownloadRequest, requester string) Request {
	out := Request{ID: r.ID.String(), IglooID: r.IglooID.String(), IglooName: r.IglooName, RequesterID: r.RequesterID.String(), RequesterName: requester,
		Justification: r.Justification, Status: r.Status, TotalBytes: r.TotalBytes, ApprovalsNeeded: int(r.ApprovalsNeeded),
		AutoApproved: r.AutoApproved, Staged: r.Staged, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}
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

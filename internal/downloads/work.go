package downloads

import (
	"archive/tar"
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/klauspost/compress/zstd"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Work is an export of an igloo's whole work folder (spec §25.3).
const Work = "work"

const (
	exportField = "features.export"
	// maxWorkEntries is the most files, folders and links of one export.
	maxWorkEntries = 500_000
	// workTimeout ends an export that an agent sends too slowly.
	workTimeout = 3 * time.Hour
	// workLease is how long an export may be without word from the server
	// that makes it.
	workLease = 2 * time.Minute
	// maxLeftOut is how many files left out are named in the request itself;
	// the manifest names them all.
	maxLeftOut   = 100
	manifestFile = "manifest"
)

// Packed is what an export of a work folder holds.
type Packed struct {
	// Files and Bytes are what is in the archive, unpacked.
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
	// Without are the folders the requester left out, by name.
	Without []string `json:"without"`
	// LeftOut is how many files Iglu left out, and LeftOutFirst the first.
	LeftOut      int       `json:"left_out"`
	LeftOutFirst []Blocked `json:"left_out_first"`
	// Problem is why there is no archive.
	Problem string `json:"problem,omitempty"`
}

// Manifested is one file of an export's manifest. It is in the archive when
// LeftOut is empty.
type Manifested struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256,omitempty"`
	LeftOut string `json:"left_out,omitempty"`
}

// WorkAsk asks for an export of an igloo's work folder.
type WorkAsk struct {
	IglooID, IglooName, OwnerID, RequesterID, Reason string
	// Without are the names of folders to leave out.
	Without []string
	// Staff: the requester exports for the organisation. Their reason is the
	// approval (spec §25.3 "admin_only").
	Staff bool
	// Ended hears how it went, once.
	Ended func(context.Context, Request)
}

// OpenWork streams a work folder as a tar, with how many bytes of files it holds.
type OpenWork func(context.Context) (io.ReadCloser, int64, error)

// Export starts an export and returns it as preparing. The archive is made
// after: files of blocked types, too large or not checkable are left out and
// named, as one key file should not stop the export of a project.
func (s *Service) Export(ctx context.Context, ask WorkAsk, open OpenWork) (Request, error) {
	ask.Reason = strings.TrimSpace(ask.Reason)
	switch {
	case s.Policy == nil:
		return Request{}, &Problem{Code: "unavailable", Message: "Iglu cannot read the approval rules yet."}
	case s.Dir == "":
		return Request{}, noStaging
	case ask.Reason == "":
		return Request{}, invalid("justification", "Say why the work needs to leave the igloo.")
	case utf8.RuneCountInString(ask.Reason) > 2000:
		return Request{}, invalid("justification", "Keep the reason to 2,000 characters.")
	}
	rules, granting, err := s.Policy(ctx, ask.OwnerID, exportField)
	if err != nil {
		return Request{}, fmt.Errorf("downloads: rules: %w", err)
	}
	rules.AllowedExtensions = nil // the approver sees the manifest of a whole folder instead
	rules.LinkMaxUses = 1         // spec §25.3: a single-use link
	groups, needed := groupIDs(granting), min(max(rules.MinApprovals, 1), 2)
	var approvers []pgtype.UUID
	if !ask.Staff {
		if approvers, err = s.enoughApprovers(ctx, ask.RequesterID, rules, groups, needed); err != nil {
			return Request{}, err
		}
	}
	id := uuid.New()
	rulesJSON, _ := json.Marshal(rules)
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockOwnerIgloos(ctx, ask.RequesterID); err != nil { // so that two at once cannot both start
			return err
		}
		if err := s.noExport(ctx, q, ask.IglooID, ask.RequesterID); err != nil {
			return err
		}
		if _, err := q.InsertDownloadRequest(ctx, store.InsertDownloadRequestParams{
			ID: pgUUID(id.String()), Kind: Work, Status: "preparing", IglooID: pgUUID(ask.IglooID), IglooName: ask.IglooName, RequesterID: pgUUID(ask.RequesterID), Justification: ask.Reason,
			Files: []byte("[]"), Checks: []byte(`{"findings":[]}`), Rules: rulesJSON, GroupIds: groups, ApprovalsNeeded: int32(needed), //nolint:gosec // G115: 1 or 2
			ExpiresAt: s.at(workLease),
		}); err != nil {
			return err
		}
		return q.AddDownloadApprovers(ctx, store.AddDownloadApproversParams{RequestID: pgUUID(id.String()), UserIds: approvers})
	})
	if err != nil {
		if _, ok := errors.AsType[*Problem](err); ok {
			return Request{}, err
		}
		return Request{}, fmt.Errorf("downloads: store the request: %w", err)
	}
	req, err := s.Get(ctx, id.String())
	if err != nil {
		return req, err
	}
	s.work.Go(func() { s.makeExport(context.WithoutCancel(ctx), req, ask, approvers, open) })
	return req, nil
}

// NoExport is a Problem while someone has an export of an igloo's work that
// is being made, waits for a decision or is ready to download.
func (s *Service) NoExport(ctx context.Context, igloo, requester string) error {
	return s.noExport(ctx, store.New(s.pool), igloo, requester)
}

func (s *Service) noExport(ctx context.Context, q *store.Queries, igloo, requester string) error {
	status, err := q.OpenWorkExport(ctx, store.OpenWorkExportParams{IglooID: pgUUID(igloo), RequesterID: pgUUID(requester), Now: s.at(0)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("downloads: open export: %w", err)
	}
	return &Problem{Code: "already_asked", Message: map[string]string{"preparing": "Iglu is already making an export of this igloo for you. Follow it on Downloads.",
		"pending": "You have asked already. Someone still has to decide.", "approved": "You have an export of this igloo that is ready. Download it from Downloads."}[status]}
}

// Wait returns when no export is being made here.
func (s *Service) Wait() { s.work.Wait() }

func (s *Service) at(in time.Duration) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: s.Now().Add(in), Valid: true}
}

// makeExport makes the archive of a request and says how it went.
func (s *Service) makeExport(ctx context.Context, req Request, ask WorkAsk, approvers []pgtype.UUID, open OpenWork) {
	dir := filepath.Join(s.Dir, req.ID)
	working, stop := context.WithTimeout(ctx, workTimeout)
	defer stop()
	p := &packer{Packed: Packed{Without: ask.Without, LeftOutFirst: []Blocked{}}, rules: req.Rules, max: s.ExportMax(), findings: []Finding{}}
	beating := make(chan struct{})
	go func() { // the request may end meanwhile: its requester is suspended, or the igloo changes hands
		defer close(beating)
		for tick := time.NewTicker(cmp.Or(s.beat, 5*time.Second)); ; {
			select {
			case <-working.Done():
				tick.Stop()
				return
			case <-tick.C:
			}
			n, err := store.New(s.pool).KeepWorkExport(working, store.KeepWorkExportParams{ID: pgUUID(req.ID), ExpiresAt: s.at(workLease), TotalBytes: p.done.Load()})
			if err == nil && n == 0 {
				stop()
			}
		}
	}()
	archive, err := s.pack(working, dir, req, p, open)
	stop()
	<-beating

	status, files, uses := "pending", []File{archive}, pgtype.Int4{}
	var decided, link pgtype.Timestamptz
	expires := s.at(s.TTL())
	switch {
	case err != nil:
		p.Problem, status, files, expires = workProblem(ctx, req.ID, err), "failed", []File{}, s.at(0)
		metrics.Downloads.WithLabelValues("failed").Inc()
		_ = os.RemoveAll(dir)
	case ask.Staff:
		status, decided = "approved", s.at(0)
		link, uses = s.at(time.Duration(max(req.Rules.LinkExpiryHours, 1))*time.Hour), pgtype.Int4{Int32: 1, Valid: true}
	}
	filesJSON, _ := json.Marshal(files)
	checksJSON, _ := json.Marshal(Checks{Findings: p.findings, Work: &p.Packed})
	n, err := store.New(s.pool).FinishWorkExport(ctx, store.FinishWorkExportParams{ID: pgUUID(req.ID), Status: status, Files: filesJSON, TotalBytes: archive.Size, Checks: checksJSON,
		ExpiresAt: expires, Staged: status != "failed", DecidedAt: decided, LinkExpiresAt: link, UsesLeft: uses})
	if err != nil || n == 0 { // the sweep ends it if the database would not
		_ = os.RemoveAll(dir)
		if err != nil {
			slog.ErrorContext(ctx, "an export was made but not saved", "event", "downloads.export_not_saved", "request", req.ID, "error", err.Error())
		}
		return
	}
	if req, err = s.Get(ctx, req.ID); err != nil {
		slog.ErrorContext(ctx, "an export was made but cannot be read", "event", "downloads.export_not_read", "error", err.Error())
		return
	}
	if ask.Ended != nil {
		ask.Ended(ctx, req)
	}
	if status == "pending" {
		s.tellApprovers(ctx, req, approvers)
		return
	}
	s.tellExport(ctx, req)
}

// tellExport tells a requester that their export is ready or failed.
func (s *Service) tellExport(ctx context.Context, req Request) {
	if s.Notify == nil {
		return
	}
	n := notify.Notice{Kind: notify.DownloadDecided, Title: "Your export of " + req.IglooName + " is ready", Body: "Download it once from Downloads.", Link: "/downloads"}
	if req.Status == "failed" {
		n.Title, n.Body, n.Severity = "Your export of "+req.IglooName+" failed", req.Checks.Work.Problem, "warning"
	}
	if _, err := s.Notify.Send(ctx, []string{req.RequesterID}, n); err != nil {
		slog.WarnContext(ctx, "a requester was not told of their export", "event", "downloads.notify_failed", "error", err.Error())
	}
}

// loseExports fails the exports of a server that is gone.
func (s *Service) loseExports(ctx context.Context) error {
	q := store.New(s.pool)
	lost, err := q.LostWorkExports(ctx, s.at(0))
	if err != nil {
		return fmt.Errorf("downloads: lost exports: %w", err)
	}
	for _, id := range lost {
		checks, _ := json.Marshal(Checks{Findings: []Finding{}, Work: &Packed{Without: []string{}, LeftOutFirst: []Blocked{}, Problem: "Iglu stopped while it made this export. Ask again."}})
		// staged stays true, so that the sweep deletes what there is.
		n, err := q.FinishWorkExport(ctx, store.FinishWorkExportParams{ID: id, Status: "failed", Files: []byte("[]"), Checks: checks, ExpiresAt: s.at(0), Staged: true})
		if err != nil {
			return fmt.Errorf("downloads: a lost export: %w", err)
		}
		if n == 0 {
			continue
		}
		req, err := s.Get(ctx, id.String())
		if err != nil {
			return err
		}
		s.tellExport(ctx, req)
	}
	return nil
}

// unsent is an error of the igloo's side of an export.
type unsent struct{ error }

func (u unsent) Unwrap() error { return u.error }

// workProblem says why there is no archive, in words for its requester.
func workProblem(ctx context.Context, id string, err error) string {
	if p, ok := errors.AsType[*Problem](err); ok {
		return p.Message
	}
	if r, ok := errors.AsType[*agentapi.Refused](err); ok {
		return "The igloo's agent refused: " + r.Message + "."
	}
	slog.WarnContext(ctx, "an export was not made", "event", "downloads.export_failed", "request", id, "error", err.Error())
	if errors.Is(err, context.DeadlineExceeded) {
		return "The igloo took too long to send its files. Leave out folders you don't need, or ask an admin."
	}
	if _, ok := errors.AsType[unsent](err); ok {
		return "The igloo's agent did not answer, or stopped halfway. Check that the igloo runs, then try again."
	}
	return "Iglu could not store the export. Tell your admin: the download staging store may be full."
}

// packer checks a work folder and packs what may leave.
type packer struct {
	Packed
	rules    Rules
	max      int64
	findings []Finding
	// done is how many bytes of files were read.
	done atomic.Int64
	// links are the links in the archive, which no later name may go through.
	links map[string]bool
	names *json.Encoder
}

// pack writes a work folder to dir as a .tar.zst with its manifest.
func (s *Service) pack(ctx context.Context, dir string, req Request, p *packer, open OpenWork) (File, error) {
	select { // each reads an igloo's whole disk and fills the staging store
	case s.packing <- struct{}{}:
		defer func() { <-s.packing }()
	case <-ctx.Done():
		return File{}, ctx.Err()
	}
	patterns, err := s.patterns(ctx, p.rules)
	if err != nil {
		return File{}, err
	}
	detector, err := newDetector(p.rules)
	if err != nil {
		return File{}, err
	}
	stream, size, err := open(ctx)
	if err != nil {
		return File{}, unsent{err}
	}
	defer func() { _ = stream.Close() }()
	if size > p.max {
		return File{}, p.tooLarge()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return File{}, err
	}
	out, err := os.OpenFile(filepath.Join(dir, "0"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return File{}, err
	}
	defer func() { _ = out.Close() }()
	list, err := os.OpenFile(filepath.Join(dir, manifestFile), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return File{}, err
	}
	defer func() { _ = list.Close() }()
	held, err := os.CreateTemp(dir, "held-*") // one file at a time, while it is checked
	if err != nil {
		return File{}, err
	}
	defer func() { _ = held.Close() }()
	_ = os.Remove(held.Name())

	sum, lines := sha256.New(), bufio.NewWriter(list)
	p.names, p.links = json.NewEncoder(lines), map[string]bool{}
	zw, err := zstd.NewWriter(io.MultiWriter(out, sum))
	if err != nil {
		return File{}, err
	}
	defer func() { _ = zw.Close() }()
	tw := tar.NewWriter(zw)
	in := tar.NewReader(stream)
	for n := 0; ; n++ {
		h, err := in.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if ctx.Err() != nil {
			return File{}, ctx.Err()
		}
		if err != nil {
			return File{}, unsent{err}
		}
		if n == maxWorkEntries {
			return File{}, &Problem{Code: "too_large", Message: fmt.Sprintf("The work folder holds more than %d files and folders. Leave out folders you don't need.", maxWorkEntries)}
		}
		if err := p.add(tw, h, in, held, func(name string, size int64) ([]Finding, error) {
			return inspect(held, size, name, p.rules, patterns, detector)
		}); err != nil {
			return File{}, err
		}
	}
	if err := errors.Join(tw.Close(), zw.Close(), lines.Flush(), out.Sync()); err != nil {
		return File{}, err
	}
	info, err := out.Stat()
	if err != nil {
		return File{}, err
	}
	return File{Path: "igloo-" + safeName(req.IglooName) + "-work.tar.zst", Size: info.Size(), SHA256: hex.EncodeToString(sum.Sum(nil)), MIME: "application/zstd"}, nil
}

func (p *packer) tooLarge() *Problem {
	return &Problem{Code: "too_large", Message: fmt.Sprintf("The work folder is too large: an export holds at most %d MB. Leave out folders you don't need, or ask an admin.", p.max>>20)}
}

// add puts one entry of the agent's tar into the archive, or names it in the
// manifest as left out. held is where a file waits while look looks into it.
func (p *packer) add(tw *tar.Writer, h *tar.Header, body io.Reader, held *os.File, look func(name string, size int64) ([]Finding, error)) error {
	name := path.Clean(h.Name)
	parts := strings.Split(name, "/")
	through := false
	for i := range parts[:len(parts)-1] {
		through = through || p.links[path.Join(parts[:i+1]...)]
	}
	if !filepath.IsLocal(name) || through {
		return &Problem{Code: "invalid", Message: fmt.Sprintf("The igloo sent %q, which is not a name in the work folder.", h.Name)}
	}
	if folders := parts[:len(parts)-1]; slices.ContainsFunc(folders, func(d string) bool { return slices.Contains(p.Without, d) }) ||
		h.Typeflag == tar.TypeDir && slices.Contains(p.Without, parts[len(parts)-1]) {
		return nil // an agent from before sends them
	}
	out := tar.Header{Name: name, Mode: int64(fs.FileMode(h.Mode).Perm()), ModTime: h.ModTime, Typeflag: h.Typeflag} //nolint:gosec // G115: only the permission bits are kept
	switch h.Typeflag {
	case tar.TypeDir:
		if name == "." {
			return nil
		}
		out.Name += "/"
		return tw.WriteHeader(&out)
	case tar.TypeSymlink:
		if path.IsAbs(h.Linkname) || !filepath.IsLocal(path.Join(path.Dir(name), h.Linkname)) { //nolint:gosec // G305: nothing is unpacked here
			return p.leave(name, 0, "It is a link to somewhere outside the work folder.")
		}
		p.links[name], out.Linkname = true, h.Linkname
		return tw.WriteHeader(&out)
	case tar.TypeReg:
	default:
		return nil // the agent sends nothing else
	}
	if p.done.Load()+h.Size > p.max {
		return p.tooLarge()
	}
	p.done.Add(h.Size)
	if why := typeRefusal(name, p.rules); why != "" {
		return p.leave(name, h.Size, why)
	}
	if limit := int64(p.rules.MaxFileMB) << 20; limit > 0 && h.Size > limit {
		return p.leave(name, h.Size, fmt.Sprintf("It is larger than %d MB.", p.rules.MaxFileMB))
	}
	if err := held.Truncate(0); err != nil {
		return err
	}
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(io.NewOffsetWriter(held, 0), sum), body); err != nil {
		if _, full := errors.AsType[*fs.PathError](err); full {
			return err
		}
		return unsent{err}
	}
	found, err := look(name, h.Size)
	if why, ok := errors.AsType[uncheckable](err); ok {
		return p.leave(name, h.Size, string(why))
	}
	if err != nil {
		return err
	}
	p.findings = append(p.findings, found...)
	p.findings = p.findings[:min(len(p.findings), maxFindings)]
	out.Size = h.Size
	if err := tw.WriteHeader(&out); err != nil {
		return err
	}
	if _, err := io.Copy(tw, io.NewSectionReader(held, 0, h.Size)); err != nil {
		return err
	}
	p.Files++
	p.Bytes += h.Size
	return p.names.Encode(Manifested{Path: name, Size: h.Size, SHA256: hex.EncodeToString(sum.Sum(nil))})
}

func (p *packer) leave(name string, size int64, why string) error {
	if p.LeftOut++; p.LeftOut <= maxLeftOut {
		p.LeftOutFirst = append(p.LeftOutFirst, Blocked{File: name, Reason: why})
	}
	return p.names.Encode(Manifested{Path: name, Size: size, LeftOut: why})
}

// Manifest lists up to limit files of an export, or only those left out, from
// after, where the page before ended. next is 0 at the end.
func (s *Service) Manifest(_ context.Context, req Request, after int64, limit int, leftOut bool) (page []Manifested, next int64, err error) {
	if req.Kind != Work || req.Checks.Work == nil {
		return nil, 0, &Problem{Code: "not_found", Message: "This request has no list of files."}
	}
	if !req.Staged {
		return nil, 0, &Problem{Code: "unstaged", Message: "The files of this request have been deleted, and the list with them."}
	}
	f, err := os.Open(filepath.Join(s.Dir, req.ID, manifestFile)) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return nil, 0, fmt.Errorf("downloads: open a manifest: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	before := []byte{'\n'}
	if after > 0 && after <= info.Size() {
		if _, err := f.ReadAt(before, after-1); err != nil {
			return nil, 0, err
		}
	}
	if after < 0 || after > info.Size() || before[0] != '\n' {
		return nil, 0, invalid("after", "Go on from where a page ended.")
	}
	page = []Manifested{}
	r := bufio.NewReader(io.NewSectionReader(f, after, info.Size()-after))
	for at := after; ; {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return page, 0, nil
		}
		if err != nil {
			return nil, 0, err
		}
		var m Manifested
		if err := json.Unmarshal(line, &m); err != nil {
			return nil, 0, fmt.Errorf("downloads: read a manifest: %w", err)
		}
		if leftOut && m.LeftOut == "" {
			at += int64(len(line))
			continue
		}
		if len(page) == limit {
			return page, at, nil
		}
		page, at = append(page, m), at+int64(len(line))
	}
}

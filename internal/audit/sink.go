package audit

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Sink copies new events to a JSONL file for a SIEM to pick up (spec §21,
// AUDIT_LOG_FILE). Each line is the stored row without its sealed personal
// fields, so erasing a person (§21.1) leaves no readable copy behind. At the
// first write of a new UTC day the file is renamed with the old day's date.
// One Iglu instance writes one file: two writing the same path would copy
// every event twice.
type Sink struct {
	log  *Log
	path string
	Now  func() time.Time
	last int64  // the last event copied; -1 until read from the files
	day  string // the UTC day the open file belongs to
	f    *os.File
}

// NewSink returns a Sink that appends to path.
func NewSink(l *Log, path string) *Sink { return &Sink{log: l, path: path, Now: time.Now, last: -1} }

// sinkLine is one event in the file.
type sinkLine struct {
	ID          int64           `json:"id"`
	TS          time.Time       `json:"ts"`
	ActorUserID string          `json:"actor_user_id,omitempty"`
	ActorRoles  []string        `json:"actor_roles"`
	Provider    string          `json:"auth_provider,omitempty"`
	SessionID   string          `json:"session_id,omitempty"`
	Action      string          `json:"action"`
	TargetType  string          `json:"target_type,omitempty"`
	TargetID    string          `json:"target_id,omitempty"`
	Outcome     string          `json:"outcome"`
	RequestID   string          `json:"request_id,omitempty"`
	Details     json.RawMessage `json:"details"`
	PrevHash    string          `json:"prev_hash"`
	Hash        string          `json:"hash"`
}

// Run copies new events every interval until ctx ends.
func (s *Sink) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	defer func() {
		if s.f != nil {
			_ = s.f.Close()
		}
	}()
	for {
		if _, err := s.Flush(ctx); err != nil && ctx.Err() == nil {
			slog.Error("audit file sink failed; it will try again", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Flush copies every event newer than the file's last and says how many.
func (s *Sink) Flush(ctx context.Context) (int, error) {
	if s.last < 0 {
		last, err := s.resume()
		if err != nil {
			return 0, err
		}
		s.last = last
	}
	const page = 1000
	copied := 0
	for {
		rows, err := store.New(s.log.pool).AuditChainPage(ctx, store.AuditChainPageParams{AfterID: s.last, PageSize: page})
		if err != nil {
			return copied, fmt.Errorf("audit sink: read: %w", err)
		}
		if len(rows) == 0 {
			return copied, nil
		}
		if err := s.open(); err != nil {
			return copied, err
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		for _, r := range rows {
			line := sinkLine{
				ID: r.ID, TS: r.Ts.Time.UTC(), ActorRoles: r.ActorRoles, Provider: r.AuthProvider, SessionID: r.SessionID,
				Action: r.Action, TargetType: r.TargetType, TargetID: r.TargetID, Outcome: r.Outcome, RequestID: r.RequestID,
				Details: r.DetailsJson, PrevHash: hex.EncodeToString(r.PrevHash), Hash: hex.EncodeToString(r.Hash),
			}
			if r.ActorUserID.Valid {
				line.ActorUserID = r.ActorUserID.String()
			}
			if err := enc.Encode(line); err != nil {
				return copied, fmt.Errorf("audit sink: encode event %d: %w", r.ID, err)
			}
		}
		// One write per page, synced before moving on, so a crash repeats at most the page in flight.
		if _, err := s.f.Write(buf.Bytes()); err != nil {
			return copied, fmt.Errorf("audit sink: write: %w", err)
		}
		if err := s.f.Sync(); err != nil {
			return copied, fmt.Errorf("audit sink: sync: %w", err)
		}
		s.last = rows[len(rows)-1].ID
		copied += len(rows)
		if len(rows) < page {
			return copied, nil
		}
	}
}

// open opens today's file, first moving a file from an earlier day aside.
func (s *Sink) open() error {
	today := s.Now().UTC().Format(time.DateOnly)
	if s.f != nil && s.day == today {
		return nil
	}
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
	if info, err := os.Stat(s.path); err == nil && info.Size() > 0 {
		day := s.day
		if day == "" {
			day = info.ModTime().UTC().Format(time.DateOnly)
		}
		if day != today {
			if err := os.Rename(s.path, s.dated(day)); err != nil {
				return fmt.Errorf("audit sink: rotate: %w", err)
			}
		}
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) // #nosec G304 -- the operator's AUDIT_LOG_FILE
	if err != nil {
		return fmt.Errorf("audit sink: open: %w", err)
	}
	s.f, s.day = f, today
	return nil
}

// dated is the name a file takes when its day is over: audit.jsonl → audit-2026-12-18.jsonl.
func (s *Sink) dated(day string) string {
	ext := filepath.Ext(s.path)
	return strings.TrimSuffix(s.path, ext) + "-" + day + ext
}

// resume finds the last event already copied: the last line of today's file,
// or of the newest dated one. With no file at all, the whole log is copied.
func (s *Sink) resume() (int64, error) {
	ext := filepath.Ext(s.path)
	dated, err := filepath.Glob(strings.TrimSuffix(s.path, ext) + "-[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]" + ext)
	if err != nil {
		return 0, fmt.Errorf("audit sink: %w", err)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dated)))
	for _, path := range append([]string{s.path}, dated...) {
		id, err := lastID(path)
		if err != nil {
			return 0, err
		}
		if id > 0 {
			return id, nil
		}
	}
	return 0, nil
}

// lastID reads the ID on the last line of a file; 0 when it is missing or empty.
func lastID(path string) (int64, error) {
	f, err := os.Open(path) // #nosec G304 -- the operator's AUDIT_LOG_FILE and its dated copies
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("audit sink: %w", err)
	}
	defer func() { _ = f.Close() }()
	const tail = 64 << 10 // far longer than any one line
	info, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("audit sink: %w", err)
	}
	start := max(info.Size()-tail, 0)
	buf := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(buf, start); err != nil && !errors.Is(err, io.EOF) {
		return 0, fmt.Errorf("audit sink: %w", err)
	}
	// A line cut short by a crash is skipped: its event is copied again.
	parts := bytes.Split(bytes.TrimRight(buf, "\n"), []byte("\n"))
	for i := len(parts) - 1; i >= 0; i-- {
		var line struct {
			ID int64 `json:"id"`
		}
		if json.Unmarshal(parts[i], &line) == nil && line.ID > 0 {
			return line.ID, nil
		}
	}
	return 0, nil
}

// CheckDaily verifies the chain unless that was already done today (UTC),
// and records the result as audit.verify. It says whether it ran.
func (l *Log) CheckDaily(ctx context.Context) (bool, error) {
	ran, _, err := l.checkDaily(ctx)
	return ran, err
}

func (l *Log) checkDaily(ctx context.Context) (bool, Verification, error) {
	now := l.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	done, err := l.Find(ctx, Filter{ActionPrefix: "audit.verify", From: &midnight}, 0, 1)
	if err != nil || len(done) > 0 {
		return false, Verification{}, err
	}
	v, err := l.Verify(ctx)
	if err != nil {
		return false, v, err
	}
	e := Event{Action: "audit.verify", Outcome: Success, Details: map[string]any{"checked": v.Checked}}
	if v.BrokenAt != 0 {
		e = Event{Action: "audit.verify", Outcome: Failure, Details: map[string]any{"broken_at": v.BrokenAt}}
		slog.Error("the audit chain is broken: events from here on may have been changed", "broken_at", v.BrokenAt)
	}
	err = l.Write(ctx, e)
	// The alert goes out even if the result could not be recorded.
	if v.BrokenAt != 0 && l.Broken != nil {
		l.Broken(ctx, v.BrokenAt)
	}
	return true, v, err
}

// Retention says how long events are kept and where purged ones are archived
// (spec §21: AUDIT_RETENTION_DAYS, AUDIT_ARCHIVE_DIR). Without a folder nothing
// is purged.
type Retention struct {
	Days int
	Dir  string
}

// RunDaily checks the chain at about 03:00 UTC every day until ctx ends. The
// instance that checked then purges expired events, but only from a whole
// chain: a broken one is evidence and stays as it is.
func (l *Log) RunDaily(ctx context.Context, keep Retention) {
	for {
		now := l.Now().UTC()
		next := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
		if !next.After(now) {
			next = next.Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next.Sub(now)):
		}
		ran, v, err := l.checkDaily(ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("daily audit chain check failed", "error", err)
		}
		if err != nil || !ran || v.BrokenAt != 0 || keep.Dir == "" {
			continue
		}
		if n, err := l.Purge(ctx, keep.Days, keep.Dir); err != nil && ctx.Err() == nil {
			slog.Error("audit retention failed; it will try again tomorrow", "error", err)
		} else if n > 0 {
			slog.Info("audit events archived and purged", "count", n)
		}
	}
}

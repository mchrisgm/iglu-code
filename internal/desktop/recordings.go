package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// TendEvery is how often Tend runs, on one server.
const TendEvery = time.Minute

// Tend finishes what a server left behind that stopped with desktops open, and
// deletes the files of recordings that are gone.
func (s *Service) Tend(ctx context.Context) error {
	q := store.New(s.pool)
	ended, err := q.EndLostDesktopSessions(ctx)
	if err != nil {
		return fmt.Errorf("desktop: end lost: %w", err)
	}
	for _, d := range ended {
		if err := q.SizeDesktopSession(ctx, store.SizeDesktopSessionParams{ID: d.ID, Bytes: sizeOf(d.File)}); err != nil {
			return err
		}
	}
	gone, err := q.DesktopFilesGone(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, file := range gone {
		if !ownRecording(file) {
			failed = append(failed, fmt.Errorf("desktop: %q is no recording", file))
			continue
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, err)
			continue
		}
		if err := q.ForgetDesktopFile(ctx, file); err != nil {
			return err
		}
	}
	return errors.Join(append(failed, s.sweep(ctx, q))...)
}

// ownRecording says whether a path has the form that prepare gives one: Tend
// deletes nothing else.
func ownRecording(file string) bool {
	_, err := uuid.Parse(filepath.Base(file))
	return err == nil && filepath.IsAbs(file) && filepath.Clean(file) == file && filepath.Base(filepath.Dir(file)) == recordings
}

// sweep deletes the drives of desktops that are closed.
func (s *Service) sweep(ctx context.Context, q *store.Queries) error {
	_, folder, err := s.Settings()
	if err != nil || folder == "" {
		return err
	}
	folder = filepath.Join(folder, drives)
	entries, err := os.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	left := map[pgtype.UUID]string{}
	var ids []pgtype.UUID
	for _, e := range entries {
		id, err := uuid.Parse(e.Name())
		if err != nil || !e.IsDir() || id.String() != e.Name() {
			continue // not Iglu's
		}
		key := pgtype.UUID{Bytes: id, Valid: true}
		left[key], ids = e.Name(), append(ids, key)
	}
	if len(ids) == 0 {
		return nil
	}
	open, err := q.OpenDesktops(ctx, ids)
	if err != nil {
		return err
	}
	for _, id := range open {
		delete(left, id)
	}
	var failed []error
	for _, name := range left {
		failed = append(failed, os.RemoveAll(filepath.Join(folder, name)))
	}
	return errors.Join(failed...)
}

// Invalid is why Iglu does not answer a query for recordings.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// cleanReason is a typed reason, trimmed.
func cleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if n := utf8.RuneCountInString(reason); !utf8.ValidString(reason) || n < 10 || n > 500 {
		return "", Invalid("Say why the recordings are needed, in 10 to 500 characters.")
	}
	return reason, nil
}

// Query is what a command auditor looks for, and why.
type Query struct {
	// User or Igloo, or both, by ID. User is the igloo's owner or whoever used it.
	User, Igloo string
	From, To    time.Time
	// Before is the ID of the last recording of the page before.
	Before string
	Limit  int
	Reason string
}

// List returns up to q.Limit recorded sessions, newest first, after recording
// the read as session_recording.list by by's actor. Without that record it
// returns none.
func (s *Service) List(ctx context.Context, q Query, by audit.Event) ([]store.DesktopSessionsRow, error) {
	reason, err := cleanReason(q.Reason)
	switch {
	case err != nil:
		return nil, err
	case q.User == "" && q.Igloo == "":
		return nil, Invalid("Choose a person or an igloo.")
	case !q.From.Before(q.To):
		return nil, Invalid("The start of the period must be before its end.")
	case q.Limit < 1 || q.Limit > 200:
		return nil, Invalid("Ask for between 1 and 200 recordings.")
	}
	p := store.DesktopSessionsParams{FromAt: at(q.From), ToAt: at(q.To), MaxRows: int32(q.Limit)} //nolint:gosec // checked above
	for text, into := range map[*string]*pgtype.UUID{&q.User: &p.UserID, &q.Igloo: &p.IglooID, &q.Before: &p.Before} {
		if *text != "" && into.Scan(*text) != nil {
			return nil, Invalid("An ID is not valid.")
		}
	}
	rows, err := store.New(s.pool).DesktopSessions(ctx, p)
	if err != nil {
		return nil, err
	}
	details := map[string]any{"reason": reason, "from": q.From.UTC(), "to": q.To.UTC(), "count": len(rows)}
	by.Action, by.TargetType, by.TargetID, by.Outcome, by.Details = "session_recording.list", "igloo", q.Igloo, audit.Success, details
	if q.User != "" {
		details["user"] = q.User
		if q.Igloo == "" {
			by.TargetType, by.TargetID = "user", q.User
		}
	}
	if err := s.Log(ctx, by); err != nil {
		return nil, fmt.Errorf("the read was not audited: %w", err)
	}
	return rows, nil
}

// Recording is one that Play opened. The caller closes Body.
type Recording struct {
	Body io.ReadCloser
	Size int64
}

// Play opens the recording of a session that ended, after recording the read as
// session_recording.read by by's actor.
func (s *Service) Play(ctx context.Context, id, reason string, by audit.Event) (Recording, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return Recording{}, err
	}
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Recording{}, ErrNotFound
	}
	row, err := store.New(s.pool).DesktopSession(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Recording{}, ErrNotFound
	}
	if err != nil {
		return Recording{}, err
	}
	if !row.EndedAt.Valid {
		return Recording{}, Invalid("This session is still open. Its recording can be played once it has ended.")
	}
	f, err := os.Open(row.File)
	if errors.Is(err, fs.ErrNotExist) {
		slog.ErrorContext(ctx, "a recording's file is missing", "event", "desktop.recording_missing", "id", id, "file", row.File)
		return Recording{}, ErrNoFile
	}
	if err != nil {
		return Recording{}, err
	}
	info, err := f.Stat()
	if err == nil {
		by.Action, by.TargetType, by.TargetID, by.Outcome = "session_recording.read", "desktop_session", id, audit.Success
		by.Details = map[string]any{"reason": reason, "igloo_id": row.IglooID.String(), "owner": row.OwnerID.String(), "user": row.UserID.String(), "started": row.StartedAt.Time.UTC()}
		err = s.Log(ctx, by)
	}
	if err != nil {
		_ = f.Close()
		return Recording{}, err
	}
	return Recording{Body: f, Size: info.Size()}, nil
}

// ErrNoFile is a recording whose file is not in its folder any more.
var ErrNoFile = errors.New("desktop: the recording's file is missing")

// Held are a person's recorded desktops as a personal data export takes them
// (spec §21.1).
type Held struct {
	// Sessions is a JSON array, newest first. Files are the recordings, by
	// their name in the export.
	Sessions json.RawMessage
	Files    map[string]string
	// LeftOut says what is not there; empty when everything is.
	LeftOut string
}

const (
	// mostSessions and mostBytes bound one export.
	mostSessions = 10_000
	mostBytes    = 1 << 30
)

// ForExport returns the recordings of a person, after recording the read with
// why as by's actor. The caller has a command auditor's yes. A session of
// someone else's igloo, or one that someone else had in theirs, shows that
// other person too: it is listed without its recording.
func (s *Service) ForExport(ctx context.Context, subject string, why map[string]any, by audit.Event) (Held, error) {
	p := store.DesktopSessionsParams{FromAt: at(time.Unix(0, 0)), ToAt: at(s.Now()), MaxRows: mostSessions + 1}
	if err := p.UserID.Scan(subject); err != nil {
		return Held{}, ErrNotFound
	}
	rows, err := store.New(s.pool).DesktopSessions(ctx, p)
	if err != nil {
		return Held{}, err
	}
	h := Held{Files: map[string]string{}}
	var left []string
	if len(rows) > mostSessions {
		rows = rows[:mostSessions]
		left = append(left, fmt.Sprintf("sessions before %s are not listed", rows[mostSessions-1].StartedAt.Time.UTC().Format(time.RFC3339)))
	}
	type sitting struct {
		ID         string     `json:"id"`
		Igloo      string     `json:"igloo"`
		OwnIgloo   bool       `json:"own_igloo"`
		UsedByThem bool       `json:"used_by_them"`
		StartedAt  time.Time  `json:"started_at"`
		EndedAt    *time.Time `json:"ended_at"`
		File       string     `json:"file,omitempty"`
	}
	list, size := []sitting{}, int64(0)
	var others, big, gone int
	for _, r := range rows {
		x := sitting{ID: r.ID.String(), Igloo: r.IglooName, OwnIgloo: r.OwnerID == p.UserID, UsedByThem: r.UserID == p.UserID, StartedAt: r.StartedAt.Time.UTC()}
		if r.EndedAt.Valid {
			t := r.EndedAt.Time.UTC()
			x.EndedAt = &t
		}
		info, err := os.Stat(r.File)
		switch {
		case !x.OwnIgloo || !x.UsedByThem:
			others++
		case err != nil || !r.EndedAt.Valid:
			gone++
		case size+info.Size() > mostBytes:
			big++
		default:
			size += info.Size()
			x.File = "session_recordings/" + x.ID + ".guac"
			h.Files[x.File] = r.File
		}
		list = append(list, x)
	}
	for _, x := range []struct {
		n    int
		what string
	}{{others, "%d recordings also show another person"}, {big, "%d recordings did not fit; a command auditor can play them in Iglu"}, {gone, "%d recordings are still being made, or their files are missing"}} {
		if x.n > 0 {
			left = append(left, fmt.Sprintf(x.what, x.n))
		}
	}
	h.LeftOut = strings.Join(left, "; ")
	if h.Sessions, err = json.Marshal(list); err != nil {
		return Held{}, err
	}
	details := maps.Clone(why)
	details["count"] = len(h.Files)
	if h.LeftOut != "" {
		details["left_out"] = h.LeftOut
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome, by.Details = "session_recording.read", "user", subject, audit.Success, details
	if err := s.Log(ctx, by); err != nil {
		return Held{}, fmt.Errorf("the read was not audited: %w", err)
	}
	return h, nil
}

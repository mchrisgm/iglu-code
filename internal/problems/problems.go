// Package problems keeps what people report with Report a problem (spec
// §13.5), and gathers the diagnostics that go with a report. The person reads
// them before they send them, and the ticket gets the same text.
package problems

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// MaxOpen is how many open reports one person can have.
	MaxOpen = 20
	// In characters.
	maxDescription = 4000
	maxNote        = 1000
)

var (
	// ErrNotFound is a report that is not there, or not the caller's.
	ErrNotFound = errors.New("problems: no such report")
	// ErrTooMany refuses a report beside MaxOpen open ones.
	ErrTooMany = errors.New("problems: too many open reports")
	// ErrClosed is a report someone closed already.
	ErrClosed = errors.New("problems: the report is closed")
	// ErrText is a description or note that is empty or too long.
	ErrText = errors.New("problems: the text is empty or too long")
)

// Report is one report. Lists leave out its diagnostics.
type Report struct {
	ID, UserID, UserName string
	IglooID, IglooName   string // both empty when it is about no igloo
	Description          string
	Diagnostics          string
	Status               string // draft, open or closed
	CreatedAt            time.Time
	ClosedAt             *time.Time
	ClosedBy, ClosedNote string
}

// Service keeps the reports.
type Service struct {
	pool    *store.DB
	version string
}

// New returns a Service on pool for this version of Iglu.
func New(pool *pgxpool.Pool, version string) *Service {
	return &Service{pool: store.Route(pool), version: version}
}

// Start gathers the diagnostics and keeps them as the person's draft, in place
// of an earlier one. svc and ig are nil for a report about no igloo.
func (s *Service) Start(ctx context.Context, user, browser string, svc *igloos.Service, ig *igloos.Igloo) (Report, error) {
	q := store.New(s.pool)
	who, err := parse(user)
	if err != nil {
		return Report{}, err
	}
	open, err := q.OpenProblemsOf(ctx, who)
	if err != nil {
		return Report{}, fmt.Errorf("problems: count the open reports: %w", err)
	}
	if open >= MaxOpen {
		return Report{}, ErrTooMany
	}
	text, err := s.diagnose(ctx, browser, svc, ig)
	if err != nil {
		return Report{}, err
	}
	d := store.PutProblemDraftParams{UserID: who, Diagnostics: text}
	if ig != nil {
		d.IglooID, d.IglooName = ig.ID, ig.Name
	}
	id, err := q.PutProblemDraft(ctx, d)
	if err != nil {
		return Report{}, fmt.Errorf("problems: keep a draft: %w", err)
	}
	return s.Get(ctx, id.String())
}

// Send turns a person's draft into an open report.
func (s *Service) Send(ctx context.Context, user, id, description string) (Report, error) {
	description, err := words(description, maxDescription)
	if err != nil || description == "" {
		return Report{}, ErrText
	}
	who, err := parse(user)
	if err != nil {
		return Report{}, err
	}
	report, err := parse(id)
	if err != nil {
		return Report{}, err
	}
	n, err := store.New(s.pool).SendProblemReport(ctx, store.SendProblemReportParams{ID: report, UserID: who, Description: description})
	if err != nil {
		return Report{}, fmt.Errorf("problems: send a report: %w", err)
	}
	if n == 0 {
		return Report{}, ErrNotFound
	}
	return s.Get(ctx, id)
}

// Get reads one report with its diagnostics.
func (s *Service) Get(ctx context.Context, id string) (Report, error) {
	report, err := parse(id)
	if err != nil {
		return Report{}, err
	}
	row, err := store.New(s.pool).ProblemReport(ctx, report)
	if errors.Is(err, pgx.ErrNoRows) {
		return Report{}, ErrNotFound
	}
	if err != nil {
		return Report{}, fmt.Errorf("problems: read a report: %w", err)
	}
	p := row.ProblemReport
	r := of(store.ProblemReportsRow{ID: p.ID, UserID: p.UserID, IglooID: p.IglooID, IglooName: p.IglooName, Description: p.Description, Status: p.Status,
		SentAt: p.SentAt, ClosedAt: p.ClosedAt, ClosedNote: p.ClosedNote, UserName: row.UserName, CloserName: row.CloserName})
	r.Diagnostics = p.Diagnostics
	if !p.SentAt.Valid {
		r.CreatedAt = p.CreatedAt.Time
	}
	return r, nil
}

// Mine lists the last reports a person sent.
func (s *Service) Mine(ctx context.Context, user string) ([]Report, error) {
	who, err := parse(user)
	if err != nil {
		return nil, err
	}
	return s.list(ctx, store.ProblemReportsParams{UserID: who, Most: 50})
}

// In lists everyone's last reports in a status, open or closed.
func (s *Service) In(ctx context.Context, status string, most int32) ([]Report, error) {
	return s.list(ctx, store.ProblemReportsParams{Status: pgtype.Text{String: status, Valid: true}, Most: most})
}

func (s *Service) list(ctx context.Context, which store.ProblemReportsParams) ([]Report, error) {
	rows, err := store.New(s.pool).ProblemReports(ctx, which)
	if err != nil {
		return nil, fmt.Errorf("problems: list the reports: %w", err)
	}
	out := make([]Report, len(rows))
	for i, r := range rows {
		out[i] = of(r)
	}
	return out, nil
}

// Close ends an open report with a note to its author. by is empty when its
// ticket was closed.
func (s *Service) Close(ctx context.Context, id, by, note string) (Report, error) {
	note, err := words(note, maxNote)
	if err != nil {
		return Report{}, err
	}
	report, err := parse(id)
	if err != nil {
		return Report{}, err
	}
	d := store.CloseProblemReportParams{ID: report, ClosedNote: note}
	if by != "" {
		if d.ClosedBy, err = parse(by); err != nil {
			return Report{}, err
		}
	}
	n, err := store.New(s.pool).CloseProblemReport(ctx, d)
	if err != nil {
		return Report{}, fmt.Errorf("problems: close a report: %w", err)
	}
	r, err := s.Get(ctx, id)
	if err == nil && n == 0 {
		err = ErrClosed
	}
	return r, err
}

func of(r store.ProblemReportsRow) Report {
	out := Report{ID: r.ID.String(), UserID: r.UserID.String(), UserName: r.UserName, IglooName: r.IglooName, Description: r.Description,
		Status: r.Status, CreatedAt: r.SentAt.Time, ClosedBy: r.CloserName, ClosedNote: r.ClosedNote}
	if r.IglooID.Valid {
		out.IglooID = r.IglooID.String()
	}
	if r.ClosedAt.Valid {
		out.ClosedAt = &r.ClosedAt.Time
	}
	return out
}

func words(s string, most int) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > most || strings.ContainsRune(s, 0) {
		return "", ErrText
	}
	return s, nil
}

func parse(id string) (out pgtype.UUID, err error) {
	if out.Scan(id) != nil {
		return out, ErrNotFound
	}
	return out, nil
}

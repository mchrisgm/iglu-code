// Package accessrequests keeps access requests and the temporary grants an
// approval creates (spec §5.5). A person asks for one policy field's value
// for some days; the owners of their groups decide first, and helpdesk
// (access_requests.decide) once two business days pass or when no one else
// owns any of their groups. A grant ends by itself.
package accessrequests

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Request is one access request as its requester sees it.
type Request struct {
	ID string
	// UserID is who asked.
	UserID        string
	Field         string
	Value         json.RawMessage
	Justification string
	Days          int
	// Status is pending, approved, denied or withdrawn.
	Status    string
	Note      string
	CreatedAt time.Time
	DecidedAt *time.Time
	// DecidedBy names who decided; empty while pending, after a withdrawal
	// or when unknown.
	DecidedBy string
	// GrantExpiresAt is when the grant an approval made ends.
	GrantExpiresAt *time.Time
}

// Pending is an open request in a decider's queue.
type Pending struct {
	ID, UserID, User string
	Field            string
	Value            json.RawMessage
	Justification    string
	Days             int
	CreatedAt        time.Time
	// Escalated is true once helpdesk may decide it: two business days have
	// passed, or no one but the requester owns any of their groups.
	Escalated bool
}

// Draft is a request as someone makes it.
type Draft struct {
	Field         string
	Value         json.RawMessage
	Justification string
	Days          int
}

// Decider is who is deciding, and what lets them.
type Decider struct {
	UserID string
	// Owner is true when owning groups counts for them: like an admin role,
	// only in a session signed in with the company sign-in.
	Owner bool
	// Holds says whether access_requests.decide reaches the requester.
	Holds func(ctx context.Context, requesterID string) (bool, error)
	// Across, if set, says whether an information barrier stands between
	// them and the requester (spec §5.9): such a request is never theirs.
	Across func(ctx context.Context, requesterID string) (bool, error)
	// Ticket says that it was decided in a ticketing tool, which chooses who
	// may (spec §13.5), so nothing above but UserID counts. UserID is "" for
	// someone Iglu does not know.
	Ticket bool
}

// Problem is a refusal the caller can show: a code for programs, a sentence
// for people, and the part of the draft it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "accessrequests: " + p.Code + ": " + p.Message }

var (
	errNotFound  = &Problem{Code: "not_found", Message: "There is no open request with that id for you."}
	errDuplicate = &Problem{Code: "duplicate", Field: "field", Message: "You already have an open request for this. Withdraw it to ask again."}
	errOwn       = &Problem{Code: "own_request", Message: "You cannot decide your own request."}
	errForbidden = &Problem{Code: "forbidden", Message: "Denied: you do not own any of this person's groups, and no role lets you decide their requests."}
	errAcross    = &Problem{Code: "forbidden", Message: "An information barrier stands between you and this person, so their request is not yours to decide."}
	errNotRouted = &Problem{Code: "not_routed", Message: "This request is with the owners of the person's groups for two business days first."}
	errDecided   = &Problem{Code: "decided", Message: "Someone has already decided this request."}
)

// Service reads and changes access requests.
type Service struct {
	pool *store.DB
	// MaxDays is the longest a grant may last (access_requests.max_days).
	MaxDays func() int
	// Now is the clock escalation is measured with.
	Now func() time.Time
}

// New returns a Service on pool, allowing 30 days until MaxDays is set.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: store.Route(pool), MaxDays: func() int { return 30 }, Now: time.Now}
}

// Create stores a request from userID.
func (s *Service) Create(ctx context.Context, userID string, d Draft) (Request, error) {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return Request{}, fmt.Errorf("accessrequests: user id: %w", err)
	}
	justification, err := s.check(d)
	if err != nil {
		return Request{}, err
	}
	id, err := store.New(s.pool).InsertAccessRequest(ctx, store.InsertAccessRequestParams{UserID: user, Field: d.Field, Value: d.Value,
		Justification: justification, Days: int32(d.Days)}) //nolint:gosec // G115: checked against MaxDays, at most 365
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return Request{}, errDuplicate
	}
	if err != nil {
		return Request{}, fmt.Errorf("accessrequests: %w", err)
	}
	return s.one(ctx, user, id.String())
}

// check returns the draft's trimmed justification, or the first thing wrong
// with the draft.
func (s *Service) check(d Draft) (string, error) {
	def, ok := registry.Lookup(d.Field)
	if !ok || !Requestable(def) {
		return "", &Problem{Code: "invalid_field", Field: "field", Message: fmt.Sprintf("%q is not something a person can request.", d.Field)}
	}
	if err := def.Validate(d.Value); err != nil {
		return "", &Problem{Code: "invalid_field", Field: "value", Message: fmt.Sprintf("%s: %s.", def.Label, err)}
	}
	justification := strings.TrimSpace(d.Justification)
	if justification == "" || utf8.RuneCountInString(justification) > 1000 {
		return "", &Problem{Code: "invalid", Field: "justification", Message: "Say why you need it, in 1 to 1000 characters."}
	}
	if most := min(s.MaxDays(), 365); d.Days < 1 || d.Days > most {
		return "", &Problem{Code: "invalid", Field: "days", Message: fmt.Sprintf("Ask for 1 to %d days.", most)}
	}
	return justification, nil
}

// Requestable says whether a person may ask for a field: one an override
// could set them, which opens something. Preferences, a data source's rules
// (asked for through data access requests, spec §8) and requirements are not.
func Requestable(def registry.Definition) bool {
	if !slices.Contains(def.Scopes, registry.ScopeUserOverride) {
		return false
	}
	switch def.Merge {
	case registry.MergePreference, registry.MergeRules, registry.MergeStrictest:
		return false
	}
	if len(def.Fields) > 0 {
		return slices.ContainsFunc(def.Fields, requestablePart)
	}
	return true
}

func requestablePart(p registry.Definition) bool {
	return p.Merge != registry.MergePreference && p.Merge != registry.MergeRules && p.Merge != registry.MergeStrictest
}

// Mine returns userID's requests, newest first.
func (s *Service) Mine(ctx context.Context, userID string) ([]Request, error) {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return nil, fmt.Errorf("accessrequests: user id: %w", err)
	}
	rows, err := store.New(s.pool).AccessRequestsOf(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("accessrequests: %w", err)
	}
	out := make([]Request, len(rows))
	for i, r := range rows {
		out[i] = Request{ID: r.ID.String(), UserID: userID, Field: r.Field, Value: r.Value, Justification: r.Justification, Days: int(r.Days), Status: r.Status,
			Note: r.Note, CreatedAt: r.CreatedAt.Time, DecidedBy: r.DecidedBy, DecidedAt: when(r.DecidedAt), GrantExpiresAt: when(r.GrantExpiresAt)}
	}
	return out, nil
}

func when(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

func (s *Service) one(ctx context.Context, user pgtype.UUID, id string) (Request, error) {
	all, err := s.Mine(ctx, user.String())
	if err != nil {
		return Request{}, err
	}
	for _, r := range all {
		if r.ID == id {
			return r, nil
		}
	}
	return Request{}, errNotFound
}

// Withdraw closes userID's own open request.
func (s *Service) Withdraw(ctx context.Context, userID, id string) error {
	var user, request pgtype.UUID
	if user.Scan(userID) != nil || request.Scan(id) != nil {
		return errNotFound
	}
	n, err := store.New(s.pool).WithdrawAccessRequest(ctx, store.WithdrawAccessRequestParams{ID: request, UserID: user})
	if err != nil {
		return fmt.Errorf("accessrequests: %w", err)
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// Pending returns the open requests d may decide now, oldest first.
func (s *Service) Pending(ctx context.Context, d Decider) ([]Pending, error) {
	return s.pending(ctx, store.New(s.pool), d, pgtype.UUID{})
}

// pending lists open requests (only id's when it is valid) and keeps those
// d may decide. A request d may not decide yet is left out without a word.
//
// shortcut: every open request is read and filtered here, which is fine for
// hundreds; move the routing into SQL if queues grow to many thousands.
func (s *Service) pending(ctx context.Context, q *store.Queries, d Decider, id pgtype.UUID) ([]Pending, error) {
	var decider pgtype.UUID
	if err := decider.Scan(d.UserID); err != nil {
		return nil, fmt.Errorf("accessrequests: decider id: %w", err)
	}
	rows, err := q.PendingAccessRequests(ctx, store.PendingAccessRequestsParams{Decider: decider, ID: id})
	if err != nil {
		return nil, fmt.Errorf("accessrequests: %w", err)
	}
	now := s.Now()
	out := []Pending{}
	for _, r := range rows {
		p := Pending{ID: r.ID.String(), UserID: r.UserID.String(), User: r.UserName, Field: r.Field, Value: r.Value, Justification: r.Justification,
			Days: int(r.Days), CreatedAt: r.CreatedAt.Time, Escalated: !r.HasOwner || !now.Before(EscalatesAt(r.CreatedAt.Time))}
		may := d.Owner && r.DeciderOwns
		if !may && p.Escalated {
			if may, err = d.Holds(ctx, p.UserID); err != nil {
				return nil, err
			}
		}
		if may && d.Across != nil {
			across, err := d.Across(ctx, p.UserID)
			if err != nil {
				return nil, err
			}
			may = !across
		}
		if may {
			out = append(out, p)
		}
	}
	return out, nil
}

// Decide approves or denies an open request as d. An approval creates the
// temporary grant in the same transaction. It returns the request as its
// requester now sees it.
func (s *Service) Decide(ctx context.Context, id string, d Decider, approve bool, note string) (Request, error) {
	var request, decider pgtype.UUID
	if request.Scan(id) != nil {
		return Request{}, errNotFound
	}
	if err := decider.Scan(d.UserID); err != nil && !d.Ticket {
		return Request{}, fmt.Errorf("accessrequests: decider id: %w", err)
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 500 {
		return Request{}, &Problem{Code: "invalid", Field: "note", Message: "Keep the note to 500 characters."}
	}
	var requester pgtype.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := s.mayDecide(ctx, q, tx, request, d); err != nil {
			return err
		}
		status := "denied"
		if approve {
			status = "approved"
		}
		n, err := q.DecideAccessRequest(ctx, store.DecideAccessRequestParams{Status: status, DecidedBy: decider, Note: note, ID: request})
		if err != nil {
			return err
		}
		if n == 0 {
			return errDecided // decided by someone else since it was read
		}
		if approve {
			if err := q.InsertGrant(ctx, store.InsertGrantParams{GrantedBy: decider, RequestID: request}); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `SELECT user_id FROM access_requests WHERE id = $1`, request).Scan(&requester)
	})
	var p *Problem
	if errors.As(err, &p) {
		return Request{}, err
	}
	if err != nil {
		return Request{}, fmt.Errorf("accessrequests: %w", err)
	}
	return s.one(ctx, requester, id)
}

// mayDecide refuses unless d may decide the request now. The request row is
// locked, so two deciders cannot both act on it.
func (s *Service) mayDecide(ctx context.Context, q *store.Queries, tx pgx.Tx, request pgtype.UUID, d Decider) error {
	var requester pgtype.UUID
	var status string
	err := tx.QueryRow(ctx, `SELECT user_id, status FROM access_requests WHERE id = $1 FOR UPDATE`, request).Scan(&requester, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNotFound
	case err != nil:
		return err
	case status != "pending":
		return errDecided
	case requester.String() == d.UserID:
		return errOwn // separation of duties (spec §33)
	case d.Ticket:
		return nil
	}
	open, err := s.pending(ctx, q, d, request)
	if err != nil {
		return err
	}
	if len(open) == 1 {
		return nil
	}
	if d.Across != nil {
		if across, err := d.Across(ctx, requester.String()); err != nil {
			return err
		} else if across {
			return errAcross
		}
	}
	// Say why: a decider helpdesk would reach later is told to wait.
	held, err := d.Holds(ctx, requester.String())
	if err != nil {
		return err
	}
	if held {
		return errNotRouted
	}
	return errForbidden
}

// EscalatesAt is when a request made at t goes to helpdesk: two business
// days later, counted from the next Monday for one made at a weekend.
//
// shortcut: Saturdays and Sundays are the only days off; public holidays
// count as business days. Add a calendar setting if a firm asks for one.
func EscalatesAt(t time.Time) time.Time {
	weekend := func(t time.Time) bool { return t.Weekday() == time.Saturday || t.Weekday() == time.Sunday }
	if weekend(t) {
		y, m, d := t.Date()
		t = time.Date(y, m, d, 0, 0, 0, 0, t.Location())
		for weekend(t) {
			t = t.AddDate(0, 0, 1)
		}
	}
	for n := 0; n < 2; {
		t = t.AddDate(0, 0, 1)
		if !weekend(t) {
			n++
		}
	}
	return t
}

// Summary names a field and a value in words, as the screens do:
// "Docker: On", "Cores per igloo: 8".
func Summary(field string, value json.RawMessage) string {
	label := field
	if d, ok := registry.Lookup(field); ok && d.Label != "" {
		label = d.Label
	}
	words := string(value)
	var v any
	if json.Unmarshal(value, &v) == nil {
		switch v := v.(type) {
		case bool:
			words = map[bool]string{true: "On", false: "Off"}[v]
		case string:
			words = v
		}
	}
	return label + ": " + words
}

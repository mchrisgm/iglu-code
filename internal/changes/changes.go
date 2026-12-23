// Package changes keeps change requests (spec §13.1): a change to the control
// plane that waits for a second person, or that applied at once and is kept
// for the record. It stores and decides them; running the change itself is
// the API's work, which calls this package inside the same transaction.
package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// The statuses of spec §13.1. A request that applies goes from pending to
// applied in one step; approved is kept for the spec's list and for data
// from other systems.
const (
	Pending   = "pending"
	Applied   = "applied"
	Rejected  = "rejected"
	Expired   = "expired"
	Withdrawn = "withdrawn"
)

// Mode says how changes apply right now.
type Mode string

const (
	// FourEyes holds every governed change for a second person.
	FourEyes Mode = "four_eyes"
	// Off applies changes at once: admins.require_four_eyes is off.
	Off Mode = "off"
	// Bootstrap applies changes at once because fewer than two people have
	// ever been able to approve. It ends for good with the second approver.
	Bootstrap Mode = "bootstrap"
	// Emergency is a change an admin applied at once, with a reason, for a
	// second person to review within a day.
	Emergency Mode = "emergency"
)

// EmergencyReviewWithin is how long an emergency change may wait for its
// retrospective review before admins and approvers are alerted (§13.1).
const EmergencyReviewWithin = 24 * time.Hour

// MaxText is the longest reason or comment, in characters.
const MaxText = 1000

// Request is one change request.
type Request struct {
	ID string
	// AuthorID is empty once the author's account is gone.
	AuthorID, Author string
	AuthorProvider   string
	Kind, TargetID   string
	Operation        string
	Method, Path     string
	Body             json.RawMessage
	Before, After    json.RawMessage
	Reason           string
	// TicketRef is the ServiceNow change an emergency was made under, if
	// Iglu asks for one (spec §13.5).
	TicketRef string
	// Impact is the analysis made when it was proposed (Compare), or nil.
	Impact *Impact
	Status string
	Mode   Mode
	// StaleReason is not empty when the request can no longer apply as
	// written: the author withdraws it and proposes the change again.
	StaleReason     string
	CreatedAt       time.Time
	ExpiresAt       time.Time
	DecidedByID     string
	DecidedBy       string
	DecidedAt       *time.Time
	DecisionComment string
	AppliedAt       *time.Time
	ReviewedByID    string
	ReviewedBy      string
	ReviewedAt      *time.Time
	ReviewComment   string
}

// NeedsReview reports whether the request applied without a second person
// and still waits for one. Bootstrap changes wait once bootstrap mode is
// over, which the caller says.
func (r Request) NeedsReview(bootstrapOver bool) bool {
	return r.Status == Applied && r.ReviewedAt == nil && (r.Mode == Emergency || r.Mode == Bootstrap && bootstrapOver)
}

// Draft is a change request as the API makes it.
type Draft struct {
	AuthorID, AuthorProvider string
	Kind, TargetID           string
	Operation, Method, Path  string
	Body, Before, After      json.RawMessage
	Reason, TicketRef        string
	// Impact is what Compare found, or nil.
	Impact *Impact
	// Mode is how it applies. With FourEyes the request waits as pending;
	// with any other mode it is stored as already applied.
	Mode Mode
}

// Problem is a refusal the caller can show.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "changes: " + p.Code + ": " + p.Message }

var (
	// ErrNotFound means there is no such request.
	ErrNotFound = &Problem{Code: "not_found", Message: "There is no change request with that id."}
	errDecided  = &Problem{Code: "decided", Message: "This change request is no longer waiting: it was decided, withdrawn or has expired."}
	errOwn      = &Problem{Code: "own_change", Message: "You cannot approve or reject your own change. Another approver has to."}
	errNotOwn   = &Problem{Code: "forbidden", Message: "Denied: only its author can withdraw a change request."}
	errStale    = &Problem{Code: "stale", Message: "This change request is stale: what it changes has changed since. Its author has to withdraw it and propose the change again."}
)

// Service reads and writes change requests. It is safe for concurrent use.
type Service struct {
	db *store.DB
	// RequireFourEyes reads admins.require_four_eyes. Nil means on.
	RequireFourEyes func() bool
	// Approvers counts the people who can approve changes right now.
	Approvers func(ctx context.Context) (int, error)
	// ExpiryDays reads admins.change_request_expiry_days. Nil means 7.
	ExpiryDays func() int
	// Now is the clock. Nil means time.Now.
	Now func() time.Time
	// Sources feed the impact analysis of Snapshot.
	Sources Sources
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{db: store.Route(pool)} }

// Begin starts a transaction for a change to be tried or applied in; pass
// it on with store.WithTx.
func (s *Service) Begin(ctx context.Context) (pgx.Tx, error) { return s.db.Begin(ctx) }

// InTx runs fn with a context that carries one transaction (store.WithTx),
// committed when fn returns nil and rolled back otherwise.
func (s *Service) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return fn(store.WithTx(ctx, tx)) })
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Mode says how a governed change applies now. Bootstrap mode ends, for
// good, the first time two people can approve.
func (s *Service) Mode(ctx context.Context) (Mode, error) {
	if s.RequireFourEyes != nil && !s.RequireFourEyes() {
		return Off, nil
	}
	return s.FourEyesMode(ctx)
}

// FourEyesMode is Mode for a change that always needs a second person
// (config.import, spec §13.4), whatever admins.require_four_eyes says:
// FourEyes, or Bootstrap while fewer than two people can approve.
func (s *Service) FourEyesMode(ctx context.Context) (Mode, error) {
	q := store.New(s.db)
	ended, err := q.BootstrapEnded(ctx)
	if err != nil {
		return "", fmt.Errorf("changes: mode: %w", err)
	}
	if ended {
		return FourEyes, nil
	}
	n := 0
	if s.Approvers != nil {
		if n, err = s.Approvers(ctx); err != nil {
			return "", fmt.Errorf("changes: count approvers: %w", err)
		}
	}
	if n < 2 {
		return Bootstrap, nil
	}
	if err := q.EndBootstrap(ctx); err != nil {
		return "", fmt.Errorf("changes: end bootstrap mode: %w", err)
	}
	return FourEyes, nil
}

// CheckText trims a reason or comment and refuses one that is too long. A
// needed one that is empty is refused too.
func CheckText(what, text string, needed bool) (string, error) {
	text = strings.TrimSpace(text)
	switch {
	case needed && text == "":
		return "", &Problem{Code: "reason_required", Message: "Give " + what + "."}
	case utf8.RuneCountInString(text) > MaxText:
		return "", &Problem{Code: "invalid", Message: fmt.Sprintf("That is too long for %s: keep it to %d characters.", what, MaxText)}
	}
	return text, nil
}

// Create stores a request and returns it.
func (s *Service) Create(ctx context.Context, d Draft) (Request, error) {
	var author pgtype.UUID
	if err := author.Scan(d.AuthorID); err != nil {
		return Request{}, fmt.Errorf("changes: create: author id: %w", err)
	}
	days := 7
	if s.ExpiryDays != nil {
		days = s.ExpiryDays()
	}
	var impact []byte
	if d.Impact != nil {
		var err error
		if impact, err = json.Marshal(d.Impact); err != nil {
			return Request{}, fmt.Errorf("changes: create: impact: %w", err)
		}
	}
	status := Applied
	if d.Mode == FourEyes {
		status = Pending
	}
	id, err := store.New(s.db).InsertChangeRequest(ctx, store.InsertChangeRequestParams{
		AuthorID: author, AuthorProvider: d.AuthorProvider, Kind: d.Kind, TargetID: d.TargetID,
		Operation: d.Operation, Method: d.Method, Path: d.Path, Body: d.Body,
		BeforeJson: d.Before, AfterJson: d.After, Reason: d.Reason, ImpactJson: impact, Status: status, Mode: string(d.Mode), TicketRef: d.TicketRef,
		ExpiresAt: pgtype.Timestamptz{Time: s.now().AddDate(0, 0, days), Valid: true},
	})
	if err != nil {
		return Request{}, fmt.Errorf("changes: create: %w", err)
	}
	return s.Get(ctx, id.String())
}

// Get returns one request.
func (s *Service) Get(ctx context.Context, id string) (Request, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Request{}, ErrNotFound
	}
	row, err := store.New(s.db).ChangeRequest(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("changes: get: %w", err)
	}
	r := fromRow(row.ChangeRequest, row.AuthorName, row.DeciderName)
	r.ReviewedBy = row.ReviewerName
	return r, nil
}

// Filter narrows List. Empty fields do not narrow.
type Filter struct {
	Author    string // only this person's requests
	NotAuthor string // everyone's but this person's
	Status    string
	// NeedsReview lists only changes that wait for a retrospective review.
	NeedsReview bool
}

// List returns up to limit requests, newest first.
func (s *Service) List(ctx context.Context, f Filter, limit int) ([]Request, error) {
	p := store.ChangeRequestsParams{NeedsReview: f.NeedsReview, PageSize: int32(min(max(limit, 1), 200)), Status: pgtype.Text{String: f.Status, Valid: f.Status != ""}} //nolint:gosec // G115: bounded above
	_ = p.Author.Scan(f.Author)                                                                                                                                         // not an id: no narrowing
	_ = p.NotAuthor.Scan(f.NotAuthor)
	rows, err := store.New(s.db).ChangeRequests(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("changes: list: %w", err)
	}
	out := make([]Request, 0, len(rows))
	for _, row := range rows {
		r := fromRow(row.ChangeRequest, row.AuthorName, row.DeciderName)
		r.ReviewedBy = row.ReviewerName
		out = append(out, r)
	}
	return out, nil
}

// Open locks a pending request for deciderID to decide in the context's
// transaction, and refuses what the spec refuses: one's own request, one
// that is decided, expired or stale. The lock holds until that transaction
// ends, so a second decision waits and then finds it decided.
func (s *Service) Open(ctx context.Context, id, deciderID string) (Request, error) {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return Request{}, ErrNotFound
	}
	row, err := store.New(s.db).LockChangeRequest(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("changes: lock: %w", err)
	}
	r := fromRow(row, "", "")
	switch {
	case r.Status != Pending || !r.ExpiresAt.After(s.now()):
		return r, errDecided
	case r.AuthorID == deciderID:
		// Enforced here, on the server, whatever a screen offers (§13.1).
		return r, errOwn
	case r.StaleReason != "":
		return r, errStale
	}
	return r, nil
}

// Decide records deciderID's decision on a request Open returned: Applied
// with what the change made (after, and the new object's id for one that
// did not exist), or Rejected. It also marks the other open requests on the
// same object stale when the change applied.
func (s *Service) Decide(ctx context.Context, r Request, status, deciderID, comment, targetID string, after json.RawMessage) error {
	var rid, decider pgtype.UUID
	if err := rid.Scan(r.ID); err != nil {
		return fmt.Errorf("changes: decide: %w", err)
	}
	_ = decider.Scan(deciderID) // "" is someone in a ticketing tool whom Iglu does not know (§13.5)
	q := store.New(s.db)
	n, err := q.DecideChangeRequest(ctx, store.DecideChangeRequestParams{Status: status, DecidedBy: decider, DecisionComment: comment,
		TargetID: targetID, AfterJson: after, ID: rid})
	if err != nil {
		return fmt.Errorf("changes: decide: %w", err)
	}
	if n == 0 {
		return errDecided
	}
	if status != Applied {
		return nil
	}
	return s.Supersede(ctx, r.Kind, r.TargetID, r.ID)
}

// Supersede marks the open requests on an object that has just changed as
// stale, except the one that changed it (§13.1).
func (s *Service) Supersede(ctx context.Context, kind, targetID, except string) error {
	var keep pgtype.UUID
	_ = keep.Scan(except) // none to keep: the zero id matches no request
	_, err := store.New(s.db).MarkOtherChangeRequestsStale(ctx, store.MarkOtherChangeRequestsStaleParams{Kind: kind, TargetID: targetID, Keep: keep,
		StaleReason: "Another change to the same object was applied after this one was proposed."})
	if err != nil {
		return fmt.Errorf("changes: mark stale: %w", err)
	}
	return nil
}

// MarkStale records why a pending request can no longer apply.
func (s *Service) MarkStale(ctx context.Context, id, reason string) error {
	var uid pgtype.UUID
	if err := uid.Scan(id); err != nil {
		return ErrNotFound
	}
	if r := []rune(reason); len(r) > MaxText {
		reason = string(r[:MaxText])
	}
	if err := store.New(s.db).MarkChangeRequestStale(ctx, store.MarkChangeRequestStaleParams{ID: uid, StaleReason: reason}); err != nil {
		return fmt.Errorf("changes: mark stale: %w", err)
	}
	return nil
}

// Withdraw takes back the author's own pending request.
func (s *Service) Withdraw(ctx context.Context, id, authorID string) error {
	r, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if r.AuthorID != authorID {
		return errNotOwn
	}
	var rid, author pgtype.UUID
	if err := errors.Join(rid.Scan(id), author.Scan(authorID)); err != nil {
		return ErrNotFound
	}
	n, err := store.New(s.db).WithdrawChangeRequest(ctx, store.WithdrawChangeRequestParams{ID: rid, AuthorID: author})
	if err != nil {
		return fmt.Errorf("changes: withdraw: %w", err)
	}
	if n == 0 {
		return errDecided
	}
	return nil
}

// Expire marks the pending requests past their time as expired and returns
// them, for their authors to be told.
func (s *Service) Expire(ctx context.Context) ([]Request, error) {
	rows, err := store.New(s.db).ExpireChangeRequests(ctx, pgtype.Timestamptz{Time: s.now(), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("changes: expire: %w", err)
	}
	out := make([]Request, 0, len(rows))
	for _, row := range rows {
		r := Request{ID: row.ID.String(), Kind: row.Kind, Status: Expired}
		if row.AuthorID.Valid {
			r.AuthorID = row.AuthorID.String()
		}
		out = append(out, r)
	}
	return out, nil
}

// Author says who a request's author is now: their name, whether their
// account is active, and their Microsoft sign-in name.
func (s *Service) Author(ctx context.Context, authorID string) (name, status, microsoftLogin string, err error) {
	var uid pgtype.UUID
	if err := uid.Scan(authorID); err != nil {
		return "", "", "", ErrNotFound
	}
	row, err := store.New(s.db).ChangeAuthor(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", fmt.Errorf("changes: author: %w", err)
	}
	return row.DisplayName, row.Status, row.MicrosoftLogin, nil
}

func fromRow(c store.ChangeRequest, author, decider string) Request {
	r := Request{
		ID: c.ID.String(), Author: author, AuthorProvider: c.AuthorProvider, Kind: c.Kind, TargetID: c.TargetID,
		Operation: c.Operation, Method: c.Method, Path: c.Path, Body: c.Body, Before: c.BeforeJson, After: c.AfterJson,
		Reason: c.Reason, TicketRef: c.TicketRef, Status: c.Status, Mode: Mode(c.Mode), StaleReason: c.StaleReason,
		CreatedAt: c.CreatedAt.Time, ExpiresAt: c.ExpiresAt.Time, DecidedBy: decider, DecisionComment: c.DecisionComment,
	}
	if c.AuthorID.Valid {
		r.AuthorID = c.AuthorID.String()
	}
	if c.DecidedBy.Valid {
		r.DecidedByID = c.DecidedBy.String()
	}
	if c.DecidedAt.Valid {
		r.DecidedAt = &c.DecidedAt.Time
	}
	if c.AppliedAt.Valid {
		r.AppliedAt = &c.AppliedAt.Time
	}
	if c.ReviewedBy.Valid {
		r.ReviewedByID = c.ReviewedBy.String()
	}
	if c.ReviewedAt.Valid {
		r.ReviewedAt = &c.ReviewedAt.Time
	}
	r.ReviewComment = c.ReviewComment
	if len(c.ImpactJson) > 0 {
		var impact Impact
		if json.Unmarshal(c.ImpactJson, &impact) == nil {
			r.Impact = &impact
		}
	}
	return r
}

// BootstrapOver reports whether bootstrap mode has ended.
func (s *Service) BootstrapOver(ctx context.Context) (bool, error) {
	ended, err := store.New(s.db).BootstrapEnded(ctx)
	if err != nil {
		return false, fmt.Errorf("changes: bootstrap: %w", err)
	}
	return ended, nil
}

// State is where change approval stands.
type State struct {
	Mode Mode
	// Approvers is how many people can approve right now.
	Approvers int
	// BootstrapOver is true once two people could approve, ever.
	BootstrapOver bool
	// AwaitingReview counts the changes that applied without a second
	// person and wait for one.
	AwaitingReview int
}

// State reports where change approval stands, for the admin warnings.
func (s *Service) State(ctx context.Context) (State, error) {
	mode, err := s.Mode(ctx)
	if err != nil {
		return State{}, err
	}
	st := State{Mode: mode}
	if s.Approvers != nil {
		if st.Approvers, err = s.Approvers(ctx); err != nil {
			return State{}, fmt.Errorf("changes: count approvers: %w", err)
		}
	}
	if st.BootstrapOver, err = store.New(s.db).BootstrapEnded(ctx); err != nil {
		return State{}, fmt.Errorf("changes: state: %w", err)
	}
	waiting, err := s.List(ctx, Filter{NeedsReview: true}, 200)
	if err != nil {
		return State{}, err
	}
	st.AwaitingReview = len(waiting)
	return st, nil
}

var errNotReviewable = &Problem{Code: "decided", Message: "This change does not wait for a review: only emergency and bootstrap changes do, once."}

// Review records a second person's retrospective approval of a change that
// applied without one. Nobody reviews their own change.
func (s *Service) Review(ctx context.Context, id, reviewerID, comment string) error {
	r, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if r.AuthorID == reviewerID {
		return &Problem{Code: "own_change", Message: "You cannot review your own change. Another approver has to."}
	}
	ended, err := store.New(s.db).BootstrapEnded(ctx)
	if err != nil {
		return fmt.Errorf("changes: review: %w", err)
	}
	if !r.NeedsReview(ended) {
		return errNotReviewable
	}
	var rid, reviewer pgtype.UUID
	if err := errors.Join(rid.Scan(id), reviewer.Scan(reviewerID)); err != nil {
		return fmt.Errorf("changes: review: %w", err)
	}
	n, err := store.New(s.db).ReviewChangeRequest(ctx, store.ReviewChangeRequestParams{ID: rid, ReviewedBy: reviewer, ReviewComment: comment})
	if err != nil {
		return fmt.Errorf("changes: review: %w", err)
	}
	if n == 0 {
		return errNotReviewable
	}
	return nil
}

// Overdue lists the emergency changes nobody reviewed within a day.
func (s *Service) Overdue(ctx context.Context) ([]Request, error) {
	rows, err := store.New(s.db).UnreviewedEmergencies(ctx, pgtype.Timestamptz{Time: s.now().Add(-EmergencyReviewWithin), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("changes: overdue: %w", err)
	}
	out := make([]Request, 0, len(rows))
	for _, row := range rows {
		r := Request{ID: row.ID.String(), Kind: row.Kind, Status: Applied, Mode: Emergency}
		if row.AuthorID.Valid {
			r.AuthorID = row.AuthorID.String()
		}
		if row.AppliedAt.Valid {
			r.AppliedAt = &row.AppliedAt.Time
		}
		out = append(out, r)
	}
	return out, nil
}

// Stamp names r as the change request behind what it set, where the data
// model keeps that (D-009): settings and ceilings, and a role assignment it
// gave. Run it in the transaction that applied the change.
func (s *Service) Stamp(ctx context.Context, r Request) error {
	var id pgtype.UUID
	if err := id.Scan(r.ID); err != nil {
		return fmt.Errorf("changes: stamp: %w", err)
	}
	q := store.New(s.db)
	switch {
	case r.Kind == "settings":
		var in struct {
			Changes []struct {
				Key     string `json:"key"`
				Ceiling bool   `json:"ceiling"`
			} `json:"changes"`
		}
		if err := json.Unmarshal(r.Body, &in); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
		var values, ceilings []string
		for _, c := range in.Changes {
			if c.Ceiling {
				ceilings = append(ceilings, c.Key)
			} else {
				values = append(values, c.Key)
			}
		}
		if err := errors.Join(q.StampSettings(ctx, store.StampSettingsParams{ChangeRequestID: id, Keys: values}),
			q.StampCeilings(ctx, store.StampCeilingsParams{ChangeRequestID: id, Keys: ceilings})); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "config_import":
		imp, err := importOf(r)
		if err != nil {
			return err
		}
		if err := q.ApplyConfigImport(ctx, store.ApplyConfigImportParams{ChangeRequestID: id, MappingJson: r.Body, ID: imp}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "group_quota" && r.TargetID != "":
		if err := q.StampGroupQuota(ctx, store.StampGroupQuotaParams{ChangeRequestID: id, GroupID: r.TargetID}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "budget" && r.TargetID != "":
		if err := q.StampGroupBudget(ctx, store.StampGroupBudgetParams{ChangeRequestID: id, GroupID: r.TargetID}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "runtime_version":
		// The path is …/runtimes/{lang}/{version}/status; the target names only the language.
		parts := strings.Split(r.Path, "/")
		if len(parts) < 4 {
			break
		}
		version, err := url.PathUnescape(parts[len(parts)-2])
		if err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
		if err := q.StampRuntime(ctx, store.StampRuntimeParams{ChangeRequestID: id, Lang: parts[len(parts)-3], Version: version}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "usage_rates" && r.Method == "POST" && r.TargetID != "":
		if err := q.StampUsageRates(ctx, store.StampUsageRatesParams{ChangeRequestID: id, ID: r.TargetID}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	case r.Kind == "role_assignment" && r.Method == "POST" && r.TargetID != "":
		if err := q.StampRoleAssignment(ctx, store.StampRoleAssignmentParams{ChangeRequestID: id, ID: r.TargetID}); err != nil {
			return fmt.Errorf("changes: stamp: %w", err)
		}
	}
	return nil
}

// importOf is the configuration import a request applies, from its body.
func importOf(r Request) (pgtype.UUID, error) {
	var in struct {
		ImportID string `json:"import_id"`
	}
	var id pgtype.UUID
	if err := json.Unmarshal(r.Body, &in); err != nil {
		return id, fmt.Errorf("changes: import: %w", err)
	}
	if err := id.Scan(in.ImportID); err != nil {
		return id, fmt.Errorf("changes: import: %w", err)
	}
	return id, nil
}

// StampProposed marks what a request proposes as waiting for it: so far a
// configuration import (spec §13.4).
func (s *Service) StampProposed(ctx context.Context, r Request) error {
	if r.Kind != "config_import" {
		return nil
	}
	imp, err := importOf(r)
	if err != nil {
		return err
	}
	var id pgtype.UUID
	if err := id.Scan(r.ID); err != nil {
		return fmt.Errorf("changes: stamp: %w", err)
	}
	if err := store.New(s.db).ProposeConfigImport(ctx, store.ProposeConfigImportParams{ChangeRequestID: id, MappingJson: r.Body, ID: imp}); err != nil {
		return fmt.Errorf("changes: stamp: %w", err)
	}
	return nil
}

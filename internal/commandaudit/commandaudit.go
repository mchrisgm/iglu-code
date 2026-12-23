// Package commandaudit keeps the commands typed in igloos' terminals while
// command audit is on, and shows them to command auditors, each read audited
// first (spec §12.13). The igloos' agents report them, already redacted.
package commandaudit

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxPerHour bounds what one igloo may send: its owner can have root in it,
// and could otherwise fill Iglu's database.
const MaxPerHour = 10_000

var (
	// ErrOff is a report from an igloo whose commands are not recorded.
	ErrOff = errors.New("command audit is off for this igloo")
	// ErrTooMany is a report over MaxPerHour.
	ErrTooMany = errors.New("this igloo sent too many commands in the last hour")
)

// Invalid is why Iglu does not take a report or a query.
type Invalid string

func (e Invalid) Error() string { return string(e) }

// Igloos is what the service needs of the igloos.
type Igloos interface {
	Get(ctx context.Context, id string) (store.Igloo, error)
	// CommandAudit says whether an igloo's commands are recorded.
	CommandAudit(ctx context.Context, ig store.Igloo) (bool, error)
}

// Service stores and reads command events.
type Service struct {
	pool *store.DB
	log  *audit.Log
	// Igloos is needed to Take reports.
	Igloos Igloos
	// Rules reads the redaction rules (audit.command_redaction).
	Rules func() ([]string, error)
	// maxExport is how many bytes of commands an export or a bundle holds.
	maxExport int
}

// New returns a Service on pool that audits reads to log.
func New(pool *pgxpool.Pool, log *audit.Log, rules func() ([]string, error)) *Service {
	return &Service{pool: store.Route(pool), log: log, Rules: rules, maxExport: 50 << 20}
}

// Take stores what an igloo's agent reports. The owner may have root in the
// igloo, so the report is checked like any other input; what it says of the
// igloo's own commands cannot be.
func (s *Service) Take(ctx context.Context, igloo string, b agentapi.CommandEvents) error {
	ig, err := s.Igloos.Get(ctx, igloo)
	if err != nil {
		return err
	}
	on, err := s.Igloos.CommandAudit(ctx, ig)
	if err != nil {
		return err
	}
	if !on {
		return ErrOff
	}
	rules, err := s.Rules()
	if err != nil {
		return err
	}
	redact, err := agentapi.NewRedactor(rules)
	if err != nil {
		return err
	}
	p := store.AddCommandEventsParams{IglooID: ig.ID, IglooName: ig.Name, UserID: ig.OwnerID}
	if len(b.Events) > agentapi.MaxCommandEvents {
		return Invalid("A report holds at most 200 commands.")
	}
	for _, e := range b.Events {
		id, err := uuid.Parse(e.ID)
		if err != nil || e.At.IsZero() || e.ExitCode < 0 || e.ExitCode > 255 || e.Command == "" || !storable(e.TTY) || !storable(e.Dir) || !storable(e.Command) {
			return Invalid("A command has an id, a time, an exit code from 0 to 255 and up to 4,096 characters of text.")
		}
		var by pgtype.UUID // null, or no id: the owner
		_ = by.Scan(e.SessionUser)
		p.TypedBy = append(p.TypedBy, by)
		p.Ids = append(p.Ids, pgtype.UUID{Bytes: id, Valid: true})
		p.Ats = append(p.Ats, pgtype.Timestamptz{Time: e.At, Valid: true})
		p.Ttys, p.Cwds, p.Commands = append(p.Ttys, e.TTY), append(p.Cwds, redact.Redact(e.Dir)), append(p.Commands, redact.Redact(e.Command))
		p.ExitCodes = append(p.ExitCodes, int16(e.ExitCode)) //nolint:gosec // checked above
	}
	q := store.New(s.pool)
	n, err := q.CommandsReceived(ctx, store.CommandsReceivedParams{IglooID: ig.ID, Since: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}})
	if err != nil {
		return err
	}
	if n+int64(len(p.Ids)) > MaxPerHour {
		slog.WarnContext(ctx, "an igloo sends too many commands", "event", "command_audit.too_many", "igloo_id", igloo, "last_hour", n)
		return ErrTooMany
	}
	if b.Lost > 0 {
		if err := s.log.Write(ctx, audit.Event{Action: "igloo.commands_lost", TargetType: "igloo", TargetID: igloo, Outcome: audit.Failure,
			Details: map[string]any{"count": b.Lost, "owner": ig.OwnerID.String()}}); err != nil {
			return err
		}
	}
	if len(p.Ids) == 0 {
		return nil
	}
	_, err = q.AddCommandEvents(ctx, p)
	return err
}

// storable reports text of at most agentapi.MaxCommandLine characters without
// control characters but tabs and line breaks.
func storable(text string) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= agentapi.MaxCommandLine &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' })
}

// cleanReason is a typed reason, trimmed.
func cleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if n := utf8.RuneCountInString(reason); n < 10 || n > 500 || !storable(reason) {
		return "", Invalid("Say why the commands are needed, in 10 to 500 characters.")
	}
	return reason, nil
}

// Query is what a command auditor reads and why.
type Query struct {
	// User or Igloo, or both, by ID.
	User, Igloo string
	From, To    time.Time
	// Before is the ID of the last command of the page before.
	Before string
	Limit  int
	Reason string
}

// Read returns up to q.Limit commands, newest first, after recording the read
// as command_audit.read by by's actor. Without that record it returns none.
func (s *Service) Read(ctx context.Context, q Query, by audit.Event) ([]store.CommandEventsRow, error) {
	reason, err := cleanReason(q.Reason)
	switch {
	case err != nil:
		return nil, err
	case q.User == "" && q.Igloo == "":
		return nil, Invalid("Choose a person or an igloo.")
	case !q.From.Before(q.To):
		return nil, Invalid("The start of the period must be before its end.")
	case q.Limit < 1 || q.Limit > 200:
		return nil, Invalid("Ask for between 1 and 200 commands.")
	}
	p := store.CommandEventsParams{FromAt: pgtype.Timestamptz{Time: q.From, Valid: true}, ToAt: pgtype.Timestamptz{Time: q.To, Valid: true}, MaxRows: int32(q.Limit)} //nolint:gosec // checked above
	details := map[string]any{"reason": reason, "from": q.From.UTC(), "to": q.To.UTC()}
	for text, into := range map[*string]*pgtype.UUID{&q.User: &p.UserID, &q.Igloo: &p.IglooID, &q.Before: &p.Before} {
		if *text != "" && into.Scan(*text) != nil {
			return nil, Invalid("An ID is not valid.")
		}
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome, by.Details = "command_audit.read", "igloo", q.Igloo, audit.Success, details
	if q.User != "" {
		details["user"] = q.User
		if q.Igloo == "" {
			by.TargetType, by.TargetID = "user", q.User
		}
	}
	rows, err := store.New(s.pool).CommandEvents(ctx, p)
	if err != nil {
		return nil, err
	}
	details["count"] = len(rows)
	if q.Before != "" {
		details["before"] = q.Before
	}
	if err := s.log.Write(ctx, by); err != nil {
		return nil, fmt.Errorf("the read was not audited: %w", err)
	}
	return rows, nil
}

// IglooList lists igloos with recorded commands, by name: a person's when given.
func (s *Service) IglooList(ctx context.Context, user, q string) ([]store.CommandIgloosRow, error) {
	p := store.CommandIgloosParams{Q: q}
	if user != "" && p.UserID.Scan(user) != nil {
		return nil, ErrNotFound
	}
	return store.New(s.pool).CommandIgloos(ctx, p)
}

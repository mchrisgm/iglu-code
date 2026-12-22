package commandaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ApprovalLife is how long a command auditor's yes to an export lasts.
const ApprovalLife = 7 * 24 * time.Hour

var (
	// ErrNotFound is a person or a request that does not exist.
	ErrNotFound = errors.New("no such person or request")
	// ErrConflict is a request that cannot be made or decided as it stands.
	ErrConflict = errors.New("not possible for this request")
)

// Ask records that an officer wants a person's commands in one export of
// their data (spec §21.1). A command auditor decides.
func (s *Service) Ask(ctx context.Context, subject, officer, reason string) (store.CommandExportsRow, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return store.CommandExportsRow{}, err
	}
	if subject == officer {
		return store.CommandExportsRow{}, fmt.Errorf("your own export never holds commands: %w", ErrConflict)
	}
	p := store.AskCommandExportParams{Reason: reason}
	if err := errors.Join(p.SubjectID.Scan(subject), p.RequestedBy.Scan(officer)); err != nil {
		return store.CommandExportsRow{}, ErrNotFound
	}
	id, err := store.New(s.pool).AskCommandExport(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		if open, err := s.Requests(ctx, subject, officer); err != nil || len(open) == 0 {
			return store.CommandExportsRow{}, errors.Join(err, ErrNotFound)
		}
		return store.CommandExportsRow{}, fmt.Errorf("already asked and waiting: %w", ErrConflict)
	}
	if err != nil {
		return store.CommandExportsRow{}, err
	}
	return s.request(ctx, id)
}

// Requests lists the requests waiting, then the newest decided: of one
// person and one officer when they are given.
func (s *Service) Requests(ctx context.Context, subject, officer string) ([]store.CommandExportsRow, error) {
	var p store.CommandExportsParams
	for text, into := range map[string]*pgtype.UUID{subject: &p.SubjectID, officer: &p.RequestedBy} {
		if text != "" && into.Scan(text) != nil {
			return nil, ErrNotFound
		}
	}
	return store.New(s.pool).CommandExports(ctx, p)
}

func (s *Service) request(ctx context.Context, id pgtype.UUID) (store.CommandExportsRow, error) {
	rows, err := store.New(s.pool).CommandExports(ctx, store.CommandExportsParams{ID: id})
	if err == nil && len(rows) == 0 {
		err = ErrNotFound
	}
	if err != nil {
		return store.CommandExportsRow{}, err
	}
	return rows[0], nil
}

// Decide records a command auditor's answer to a request. Neither the officer
// who asked nor the person it is about may give it.
func (s *Service) Decide(ctx context.Context, request, by string, approve bool, comment string) (store.CommandExportsRow, error) {
	comment = strings.TrimSpace(comment)
	if utf8.RuneCountInString(comment) > 500 || !storable(comment) {
		return store.CommandExportsRow{}, Invalid("A comment has up to 500 characters.")
	}
	p := store.DecideCommandExportParams{Approved: pgtype.Bool{Bool: approve, Valid: true}, Comment: comment}
	if err := errors.Join(p.ID.Scan(request), p.By.Scan(by)); err != nil {
		return store.CommandExportsRow{}, ErrNotFound
	}
	n, err := store.New(s.pool).DecideCommandExport(ctx, p)
	if err != nil {
		return store.CommandExportsRow{}, err
	}
	r, err := s.request(ctx, p.ID)
	if err == nil && n == 0 {
		err = ErrConflict
	}
	return r, err
}

// ForExport returns a person's commands for the officer's export of their
// data, if a command auditor agreed to it within ApprovalLife; else nil. The
// read is audited as by's actor. use spends the yes, once the export exists.
func (s *Service) ForExport(ctx context.Context, subject, officer string, by audit.Event) (commands json.RawMessage, use func(context.Context) error, err error) {
	rows, err := s.Requests(ctx, subject, officer)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		if !r.Approved.Bool || r.UsedAt.Valid || time.Since(r.DecidedAt.Time) > ApprovalLife {
			continue
		}
		raw, err := s.all(ctx, store.AllCommandEventsParams{UserID: r.SubjectID}, by, "user", subject,
			map[string]any{"reason": r.Reason, "for": "personal data export", "request": r.ID.String(), "approved_by": r.DecidedBy.String()})
		return raw, func(ctx context.Context) error {
			n, err := store.New(s.pool).UseCommandExport(ctx, r.ID)
			if err == nil && n == 0 {
				err = ErrConflict // another export was faster
			}
			return err
		}, err
	}
	return nil, nil, nil
}

// Evidence returns every command kept of an igloo for its forensic bundle
// (spec §15.2), after auditing the read as by's actor. The caller has checked
// that they are a command auditor.
func (s *Service) Evidence(ctx context.Context, igloo pgtype.UUID, reason string, by audit.Event) (json.RawMessage, error) {
	return s.all(ctx, store.AllCommandEventsParams{IglooID: igloo}, by, "igloo", igloo.String(), map[string]any{"reason": reason, "for": "forensic bundle"})
}

func (s *Service) all(ctx context.Context, p store.AllCommandEventsParams, by audit.Event, targetType, target string, details map[string]any) (json.RawMessage, error) {
	got, err := store.New(s.pool).AllCommandEvents(ctx, p)
	if err != nil {
		return nil, err
	}
	details["count"] = got.Total
	by.Action, by.TargetType, by.TargetID, by.Outcome, by.Details = "command_audit.read", targetType, target, audit.Success, details
	if err := s.log.Write(ctx, by); err != nil {
		return nil, fmt.Errorf("the read was not audited: %w", err)
	}
	return got.Commands, nil
}

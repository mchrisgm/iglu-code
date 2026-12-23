package commandaudit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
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
	p := store.AskCommandExportParams{Reason: reason, ValidSince: pgtype.Timestamptz{Time: time.Now().Add(-ApprovalLife), Valid: true}}
	if err := errors.Join(p.SubjectID.Scan(subject), p.RequestedBy.Scan(officer)); err != nil {
		return store.CommandExportsRow{}, ErrNotFound
	}
	id, err := store.New(s.pool).AskCommandExport(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		if open, err := s.Requests(ctx, subject, officer); err != nil || len(open) == 0 {
			return store.CommandExportsRow{}, errors.Join(err, ErrNotFound)
		}
		return store.CommandExportsRow{}, fmt.Errorf("already asked: %w", ErrConflict)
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

// Held is commands as evidence or in an export: a JSON array, oldest first.
type Held struct {
	Commands json.RawMessage
	// LeftOut names what did not fit; empty when nothing was left out.
	LeftOut string
	// Why is what the audit log says of the read.
	Why map[string]any
}

// ForExport returns a person's commands for the officer's export of their
// data, and use, which spends the yes once the export exists. Both are nil
// unless a command auditor agreed within ApprovalLife. The read is audited as
// by's actor.
func (s *Service) ForExport(ctx context.Context, subject, officer string, by audit.Event) (h Held, use func(context.Context) error, err error) {
	rows, err := s.Requests(ctx, subject, officer)
	if err != nil {
		return Held{}, nil, err
	}
	for _, r := range rows {
		if !r.Approved.Bool || r.UsedAt.Valid || time.Since(r.DecidedAt.Time) > ApprovalLife {
			continue
		}
		h, err := s.all(ctx, store.CommandEventsParams{UserID: r.SubjectID}, by, "user", subject,
			map[string]any{"reason": r.Reason, "for": "personal data export", "request": r.ID.String(), "approved_by": r.DecidedBy.String()})
		return h, func(ctx context.Context) error {
			n, err := store.New(s.pool).UseCommandExport(ctx, r.ID)
			if err == nil && n == 0 {
				err = ErrConflict // another export was faster
			}
			return err
		}, err
	}
	return Held{}, nil, nil
}

// Evidence returns the commands kept of an igloo for its forensic bundle
// (spec §15.2), after auditing the read as by's actor. The caller has checked
// that they are a command auditor.
func (s *Service) Evidence(ctx context.Context, igloo pgtype.UUID, reason string, by audit.Event) (Held, error) {
	return s.all(ctx, store.CommandEventsParams{IglooID: igloo}, by, "igloo", igloo.String(), map[string]any{"reason": reason, "for": "forensic bundle"})
}

func (s *Service) all(ctx context.Context, p store.CommandEventsParams, by audit.Event, targetType, target string, details map[string]any) (Held, error) {
	kept, before, err := s.newest(ctx, p)
	if err != nil {
		return Held{}, err
	}
	h := Held{Why: maps.Clone(details)}
	if h.Commands, err = json.Marshal(kept); err != nil {
		return Held{}, err
	}
	details["count"] = len(kept)
	if !before.IsZero() {
		h.LeftOut = fmt.Sprintf("commands typed before %s: only the newest %d MB are here; a command auditor can still read the others in Iglu", before.UTC().Format(time.RFC3339), s.maxExport>>20)
		details["left_out"] = h.LeftOut
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome, by.Details = "command_audit.read", targetType, target, audit.Success, details
	if err := s.log.Write(ctx, by); err != nil {
		return Held{}, fmt.Errorf("the read was not audited: %w", err)
	}
	return h, nil
}

// newest reads the newest commands that fit in maxExport, oldest first, so
// that nobody can stop an export by typing. before is the time of the oldest
// when others were left out.
func (s *Service) newest(ctx context.Context, p store.CommandEventsParams) (kept []json.RawMessage, before time.Time, err error) {
	p.FromAt, p.ToAt = pgtype.Timestamptz{InfinityModifier: pgtype.NegativeInfinity, Valid: true}, pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}
	p.MaxRows = 1000
	kept = []json.RawMessage{}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// One snapshot: a page starts at the last row of the page before, which
		// retention may remove.
		if _, err := tx.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY"); err != nil {
			return err
		}
		var oldest time.Time
		for size := 0; ; {
			rows, err := store.New(tx).CommandEvents(ctx, p)
			if err != nil {
				return err
			}
			for _, r := range rows {
				raw, err := json.Marshal(map[string]any{"at": r.At.Time.UTC(), "igloo_id": r.IglooID.String(), "igloo": r.IglooName, "terminal": r.Tty, "folder": r.Cwd,
					"exit_code": r.ExitCode, "command": r.Command})
				if err != nil {
					return err
				}
				if size += len(raw); size > s.maxExport && len(kept) > 0 {
					before = oldest
					return nil
				}
				kept, oldest, p.Before = append(kept, raw), r.At.Time, r.ID
			}
			if len(rows) < int(p.MaxRows) {
				return nil
			}
		}
	})
	slices.Reverse(kept)
	return kept, before, err
}

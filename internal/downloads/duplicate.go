package downloads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// What a request is for.
const (
	Files = "files"
	// Duplicate is leave to duplicate the igloo once (spec §25.1), which the
	// approvers of downloads give. It names no files.
	Duplicate = "duplicate"
)

// duplicateFor is how long an approval to duplicate an igloo may wait to be used.
const duplicateFor = 7 * 24 * time.Hour

// AskDuplicate asks the approvers of the requester's downloads, with the
// owners of the groups that put duplicating under approval, for leave to
// duplicate an igloo once (spec §25.1).
func (s *Service) AskDuplicate(ctx context.Context, ask Ask) (Request, error) {
	ask.Justification = strings.TrimSpace(ask.Justification)
	switch {
	case s.Policy == nil:
		return Request{}, &Problem{Code: "unavailable", Message: "Iglu cannot read the approval rules yet."}
	case ask.Justification == "":
		return Request{}, invalid("justification", "Say why you need a second igloo like this one.")
	case len(ask.Justification) > 2000:
		return Request{}, invalid("justification", "Keep the reason to 2,000 characters.")
	}
	rules, granting, err := s.Policy(ctx, ask.RequesterID, "features.duplicate")
	if err != nil {
		return Request{}, fmt.Errorf("downloads: rules: %w", err)
	}
	groups := groupIDs(granting)
	approvers, err := s.approvers(ctx, ask.RequesterID, rules, groups)
	if err != nil {
		return Request{}, err
	}
	if len(approvers) == 0 {
		return Request{}, &Problem{Code: "no_approvers", Message: "No one can approve this: your policy names approvers who are not in Iglu. Ask an admin to check the download approval settings."}
	}
	rulesJSON, _ := json.Marshal(rules)
	id := pgtype.UUID{Bytes: uuid.New(), Valid: true}
	err = s.inTx(ctx, func(q *store.Queries) error {
		if err := q.LockOwnerIgloos(ctx, ask.RequesterID); err != nil { // so that two at once cannot both ask
			return err
		}
		if open, err := duplicateLeave(ctx, q, ask.IglooID, ask.RequesterID, s.Now()); err != nil {
			return err
		} else if open != nil {
			return &Problem{Code: "already_asked", Message: map[string]string{"pending": "You have asked already. Someone still has to decide.",
				"approved": "You have an approval for this already."}[open.Status]}
		}
		if _, err := q.InsertDownloadRequest(ctx, store.InsertDownloadRequestParams{
			ID: id, Kind: Duplicate, Status: "pending", IglooID: pgUUID(ask.IglooID), IglooName: ask.IglooName, RequesterID: pgUUID(ask.RequesterID), Justification: ask.Justification,
			Files: []byte("[]"), Checks: []byte(`{"findings":[]}`), Rules: rulesJSON, GroupIds: groups, ApprovalsNeeded: 1,
			ExpiresAt: pgtype.Timestamptz{Time: s.Now().Add(s.TTL()), Valid: true},
		}); err != nil {
			return err
		}
		return q.AddDownloadApprovers(ctx, store.AddDownloadApproversParams{RequestID: id, UserIds: approvers})
	})
	if err != nil {
		if _, ok := errors.AsType[*Problem](err); ok {
			return Request{}, err
		}
		return Request{}, fmt.Errorf("downloads: store the request: %w", err)
	}
	req, err := s.Get(ctx, id.String())
	if err == nil {
		s.tellApprovers(ctx, req, approvers)
	}
	return req, err
}

// DuplicateLeave is a person's request to duplicate an igloo that still
// counts: waiting for a decision, or approved and not used. Nil when there is
// none.
func (s *Service) DuplicateLeave(ctx context.Context, igloo, user string) (*Request, error) {
	return duplicateLeave(ctx, store.New(s.pool), igloo, user, s.Now())
}

func duplicateLeave(ctx context.Context, q *store.Queries, igloo, user string, now time.Time) (*Request, error) {
	row, err := q.DuplicateRequest(ctx, store.DuplicateRequestParams{IglooID: pgUUID(igloo), RequesterID: pgUUID(user), Now: pgtype.Timestamptz{Time: now, Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("downloads: leave to duplicate: %w", err)
	}
	req := requestOf(row.DownloadRequest, row.RequesterName)
	return &req, nil
}

func groupIDs(granting []string) []pgtype.UUID {
	out := []pgtype.UUID{}
	for _, g := range granting {
		if id := pgUUID(g); id.Valid {
			out = append(out, id)
		}
	}
	return out
}

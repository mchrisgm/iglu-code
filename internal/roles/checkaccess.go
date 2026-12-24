package roles

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// CheckAccess answers "may this person do this, and why?" (spec §4.1), as
// it would be in a session of theirs signed in with the company sign-in right now.
// targetUserID names the person the action would touch; empty asks about
// the whole organisation.
func (s *Service) CheckAccess(ctx context.Context, userID string, permission Permission, targetUserID string) (Decision, error) {
	if !slices.ContainsFunc(Catalogue(), func(i Info) bool { return i.Name == permission }) {
		return Decision{}, &Problem{"invalid", fmt.Sprintf("There is no permission named %q.", permission)}
	}
	q := store.New(s.pool)
	person := func(id, missing string) (store.PersonForAccessRow, error) {
		var key pgtype.UUID
		if err := key.Scan(id); err != nil {
			return store.PersonForAccessRow{}, &Problem{"not_found", missing}
		}
		row, err := q.PersonForAccess(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return row, &Problem{"not_found", missing}
		}
		if err != nil {
			return row, fmt.Errorf("roles: check access: %w", err)
		}
		return row, nil
	}
	who, err := person(userID, "There is no such person.")
	if err != nil {
		return Decision{}, err
	}
	var on Resource
	if targetUserID != "" {
		if _, err := person(targetUserID, "The person the action is for does not exist."); err != nil {
			return Decision{}, err
		}
		// What the real request is checked against.
		if on, err = s.ResourceOf(ctx, targetUserID); err != nil {
			return Decision{}, err
		}
	}
	if who.Status != "active" {
		return Decision{Why: "Denied: this person is suspended and cannot sign in."}, nil
	}
	// Without a company account no session of theirs can hold a role.
	held, err := s.Effective(ctx, userID, who.Company)
	if err != nil {
		return Decision{}, err
	}
	return held.Authorize(permission, on), nil
}

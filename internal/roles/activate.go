package roles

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

	"github.com/mchrisgm/iglu-code/internal/store"
)

// EligibleRole is a role its holder can switch on for a few hours (spec
// §4.1, eligible assignments).
type EligibleRole struct {
	AssignmentID string
	RoleID       string
	RoleName     string
	Scope        Scope
	// MaxHours is the longest one activation can last now.
	MaxHours int
	// ExpiresAt is when the assignment itself ends; nil for no end.
	ExpiresAt *time.Time
	// ActiveUntil is the end of the running activation; nil when it is off.
	ActiveUntil *time.Time
}

// activationLimit is the longest any activation can last, in hours.
func (s *Service) activationLimit() int {
	if s.ActivationLimit == nil {
		return 4
	}
	return s.ActivationLimit()
}

func hoursText(n int) string {
	if n == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", n)
}

// Eligible lists the roles the person can activate in this session, by role
// name. Roles count only in a Microsoft session and for an account inside
// the admin account rule, so anyone else is offered none.
func (s *Service) Eligible(ctx context.Context, userID string, microsoft bool) ([]EligibleRole, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("roles: eligible roles: user id: %w", err)
	}
	if !microsoft {
		return nil, nil
	}
	return s.eligible(ctx, store.New(s.pool), id)
}

func (s *Service) eligible(ctx context.Context, q *store.Queries, user pgtype.UUID) ([]EligibleRole, error) {
	rows, err := q.EligibleForUser(ctx, store.EligibleForUserParams{UserID: user, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("roles: eligible roles: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	login, err := q.MicrosoftLogin(ctx, user)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("roles: eligible roles: %w", err)
	}
	if !s.matchesAccountRule(ctx, login) {
		return nil, nil
	}
	limit := s.activationLimit()
	out := make([]EligibleRole, len(rows))
	for i, r := range rows {
		e := EligibleRole{AssignmentID: r.ID.String(), RoleID: r.RoleID.String(), RoleName: r.RoleName, MaxHours: min(int(r.MaxActivationHours), limit)}
		if err := json.Unmarshal(r.ScopeJson, &e.Scope); err != nil {
			e.Scope = Scope{} // covers nothing, as in Effective
		}
		if r.ExpiresAt.Valid {
			e.ExpiresAt = &r.ExpiresAt.Time
		}
		if r.ActiveUntil.Valid {
			e.ActiveUntil = &r.ActiveUntil.Time
		}
		out[i] = e
	}
	return out, nil
}

// Activate switches one of the person's eligible roles on for hours (0: as
// long as allowed), with the reason they give (spec §4.1). It ends by
// itself, and no later than the assignment does.
func (s *Service) Activate(ctx context.Context, userID string, microsoft bool, assignmentID, reason string, hours int) (EligibleRole, error) {
	var user pgtype.UUID
	if err := user.Scan(userID); err != nil {
		return EligibleRole{}, fmt.Errorf("roles: activate: user id: %w", err)
	}
	if !microsoft {
		return EligibleRole{}, &Problem{"escalation", "Denied: roles count only when you are signed in with Microsoft. Sign in with Microsoft to activate this role."}
	}
	reason = strings.TrimSpace(reason)
	switch {
	case reason == "":
		return EligibleRole{}, &Problem{"invalid", "Give a reason for activating the role."}
	case utf8.RuneCountInString(reason) > 500:
		return EligibleRole{}, &Problem{"invalid", "A reason is at most 500 characters."}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return EligibleRole{}, fmt.Errorf("roles: activate: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	// One at a time, so two requests cannot both find the role off.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return EligibleRole{}, fmt.Errorf("roles: activate: %w", err)
	}
	q := store.New(tx)
	list, err := s.eligible(ctx, q, user)
	if err != nil {
		return EligibleRole{}, err
	}
	var role *EligibleRole
	for i := range list {
		if list[i].AssignmentID == strings.ToLower(assignmentID) {
			role = &list[i]
		}
	}
	switch {
	case role == nil:
		return EligibleRole{}, &Problem{"not_found", "There is no role with that id for you to activate."}
	case role.ActiveUntil != nil:
		return EligibleRole{}, &Problem{"active", "This role is already active. It ends by itself; you can activate it again after that."}
	case hours == 0:
		hours = role.MaxHours
	case hours < 1 || hours > role.MaxHours:
		return EligibleRole{}, &Problem{"invalid", "This role can be active for at most " + hoursText(role.MaxHours) + " at a time."}
	}
	now := s.now()
	until := now.Add(time.Duration(hours) * time.Hour)
	if role.ExpiresAt != nil && role.ExpiresAt.Before(until) {
		until = *role.ExpiresAt
	}
	var assignment pgtype.UUID
	if err := assignment.Scan(role.AssignmentID); err != nil {
		return EligibleRole{}, fmt.Errorf("roles: activate: %w", err)
	}
	err = q.CreateActivation(ctx, store.CreateActivationParams{
		AssignmentID: assignment, UserID: user, Reason: reason,
		ActivatedAt: pgtype.Timestamptz{Time: now, Valid: true}, ExpiresAt: pgtype.Timestamptz{Time: until, Valid: true},
	})
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return EligibleRole{}, fmt.Errorf("roles: activate: %w", err)
	}
	role.ActiveUntil = &until
	return *role, nil
}

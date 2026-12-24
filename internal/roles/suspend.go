package roles

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

var errNoPerson = &Problem{"not_found", "There is no such person."}

// Suspend suspends a person by hand on behalf of actorID and ends their
// sessions (spec §4). It refuses to take away one of the last admins.
// Their igloos and download requests are dealt with by the passes that see
// them suspended, whoever suspended them (D-035).
func (s *Service) Suspend(ctx context.Context, actorID, userID string) error {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return errNoPerson
	}
	if actorID == userID {
		return &Problem{"conflict", "You cannot suspend yourself. Ask another admin."}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("roles: suspend: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	// One at a time, so two changes cannot each leave "enough" admins.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return fmt.Errorf("roles: suspend: %w", err)
	}
	q := store.New(tx)
	glass, err := q.IsBreakGlassUser(ctx, id)
	if err != nil {
		return fmt.Errorf("roles: suspend: %w", err)
	}
	if glass {
		return &Problem{"conflict", "The break-glass account cannot be suspended: it is the emergency way in."}
	}
	admins, err := s.admins(ctx, q, pgtype.UUID{})
	if err != nil {
		return err
	}
	if minimum := s.minAdmins(); admins[id] && len(admins)-1 < minimum {
		return &Problem{"min_admins", fmt.Sprintf("Iglu needs at least %d people with the admin role (MIN_ADMINS), and this would leave %d. Give the admin role to someone else first.", minimum, len(admins)-1)}
	}
	found, err := q.SuspendUserByHand(ctx, id)
	if err == nil && found == 0 {
		return wasMerged(ctx, q, id)
	}
	if err == nil {
		_, err = q.DeleteUserSessions(ctx, id)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("roles: suspend: %w", err)
	}
	return nil
}

// KeepAdmins runs change, which takes people out of a group, inside tx. It
// refuses when the group gave the admin role to one of the last admins (spec
// §4.1), and the caller then rolls tx back.
func (s *Service) KeepAdmins(ctx context.Context, tx pgx.Tx, change func() error) error {
	// One at a time, so two changes cannot each leave "enough" admins.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return fmt.Errorf("roles: keep admins: %w", err)
	}
	q := store.New(tx)
	before, err := s.admins(ctx, q, pgtype.UUID{})
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	after, err := s.admins(ctx, q, pgtype.UUID{})
	if err != nil {
		return err
	}
	if minimum := s.minAdmins(); len(after) < minimum && len(after) < len(before) {
		return &Problem{"min_admins", fmt.Sprintf("Iglu needs at least %d people with the admin role (MIN_ADMINS), and this would leave %d. Give the admin role to someone else first.", minimum, len(after))}
	}
	return nil
}

// Reinstate lets a person suspended by hand back in (spec §4). Someone a
// sign-in provider stopped vouching for comes back by signing in, and someone
// the SCIM directory says has left when it has them again, also when they were
// suspended by hand as well: still then says which of the two keeps them out,
// "provider" or "directory".
func (s *Service) Reinstate(ctx context.Context, userID string) (still string, err error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return "", errNoPerson
	}
	q := store.New(s.pool)
	still, err = q.ReinstateUserByHand(ctx, id)
	if err == nil {
		return still, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("roles: reinstate: %w", err)
	}
	if err := wasMerged(ctx, q, id); !errors.Is(err, errNoPerson) {
		return "", err
	}
	person, err := q.PersonForAccess(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errNoPerson
	}
	if err != nil {
		return "", fmt.Errorf("roles: reinstate: %w", err)
	}
	switch {
	case person.Status == "active":
		return "", nil
	case person.SuspendedReason == "directory":
		return "", &Problem{"conflict", "The identity provider says by SCIM that they left, so Iglu suspended them. They come back when it has them as active again."}
	}
	return "", &Problem{"conflict", "Their sign-in provider stopped vouching for them, so Iglu suspended them. They come back when they can sign in with it again."}
}

// ResourceOf is the part of the organisation a person belongs to, for a
// permission check on something done to them. Nobody belongs to no part.
func (s *Service) ResourceOf(ctx context.Context, userID string) (Resource, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return Resource{}, nil
	}
	person, err := store.New(s.pool).PersonForAccess(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Resource{}, fmt.Errorf("roles: resource of a person: %w", err)
	}
	q := store.New(s.pool)
	in, err := q.MemberGroupsOf(ctx, id)
	if err != nil {
		return Resource{}, fmt.Errorf("roles: resource of a person: %w", err)
	}
	above, err := q.GroupsAbove(ctx, uuids(in))
	if err != nil {
		return Resource{}, fmt.Errorf("roles: resource of a person: %w", err)
	}
	return Resource{CostCentre: person.CostCentre, GroupIDs: in, Above: above}, nil
}

// GroupResource is an Iglu group, for a permission check on something done
// to it: its cost centre, itself and the groups above it.
func (s *Service) GroupResource(ctx context.Context, id, costCentre string) (Resource, error) {
	above, err := store.New(s.pool).GroupsAbove(ctx, uuids([]string{id}))
	if err != nil {
		return Resource{}, fmt.Errorf("roles: resource of a group: %w", err)
	}
	return Resource{CostCentre: costCentre, GroupIDs: []string{id}, Above: above}, nil
}

// uuids parses ids, leaving out what is not one.
func uuids(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var key pgtype.UUID
		if key.Scan(id) == nil {
			out = append(out, key)
		}
	}
	return out
}

// wasMerged explains why a person cannot be suspended or reinstated: they
// were merged into someone else, or there is no such person.
func wasMerged(ctx context.Context, q *store.Queries, id pgtype.UUID) error {
	into, err := q.UserMergedInto(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errNoPerson
	case err != nil:
		return fmt.Errorf("roles: %w", err)
	case into.Valid:
		return &Problem{"conflict", "They were merged into someone else, who is the one to suspend or reinstate."}
	}
	return errNoPerson
}

// CompanyAccount reports whether a person can use the company sign-in,
// without which no session of theirs holds a role.
func (s *Service) CompanyAccount(ctx context.Context, userID string) (bool, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return false, &Problem{"not_found", "There is no such person."}
	}
	person, err := store.New(s.pool).PersonForAccess(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, &Problem{"not_found", "There is no such person."}
	}
	if err != nil {
		return false, fmt.Errorf("roles: person: %w", err)
	}
	return person.Company, nil
}

package pending

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Found is a member account the firm's directory holds for an email.
type Found struct {
	// OID is the Entra object ID, or SCIMRecord of the record.
	OID, Name, Department string
	// Known says that the person uses Iglu already.
	Known bool
}

// SCIMRecord is a record of the SCIM directory as an invitation keeps it, in
// the place of an Entra object ID (extension spec §36.6).
func SCIMRecord(id string) string { return "scim:" + id }

// Directory finds a member account by email (spec §4.2): in Entra by user
// principal name, primary mail or any of its proxy addresses, where a guest
// account is never found, or an active record of the SCIM directory.
type Directory interface {
	// Find looks email up as inviter, or as Iglu where the app is allowed
	// to read the directory itself. ok is false when nobody has it.
	Find(ctx context.Context, inviter, email string) (f Found, ok bool, err error)
}

// Lookup results as stored.
const (
	LookupFound    = "found"
	LookupNotFound = "not_found"
	LookupFailed   = "failed"
)

// ErrSignedIn means the directory account already signs in to Iglu, so
// there is nothing to set up in advance: add the person directly.
var ErrSignedIn = &Problem{Code: "exists", Message: "This person already uses Iglu. Add them to groups or give them roles directly.", Field: "email"}

// ErrTaken means another open invitation is already waiting for the
// directory account the email belongs to.
var ErrTaken = &Problem{Code: "taken", Message: "Another invitation is already waiting for this person's directory account.", Field: "email"}

// Look asks dir about email for the record id (empty for a new one). An
// account that already belongs to an Iglu user is ErrSignedIn, and one
// another open record holds is ErrTaken. A directory that fails is reported
// as LookupFailed, not as an error: the daily retry tries again.
func (s *Service) Look(ctx context.Context, dir Directory, id, inviter, email string) (Found, string, error) {
	if dir == nil {
		return Found{}, LookupFailed, nil
	}
	f, ok, err := dir.Find(ctx, inviter, email)
	switch {
	case err != nil:
		return Found{}, LookupFailed, nil //nolint:nilerr // a failed lookup is a result, retried daily
	case !ok:
		return Found{}, LookupNotFound, nil
	}
	user, err := store.New(s.pool).IdentityUser(ctx, store.IdentityUserParams{Provider: "microsoft", Subject: f.OID})
	if err != nil {
		return Found{}, "", fmt.Errorf("pending: lookup: %w", err)
	}
	if user.Valid || f.Known {
		return Found{}, "", ErrSignedIn
	}
	var other pgtype.UUID
	_ = other.Scan(id) // empty: a new record, which no record is
	taken, err := store.New(s.pool).OpenPendingWithOID(ctx, store.OpenPendingWithOIDParams{Oid: pgtype.Text{String: f.OID, Valid: true}, Other: other})
	if err != nil {
		return Found{}, "", fmt.Errorf("pending: lookup: %w", err)
	}
	if taken {
		return Found{}, "", ErrTaken
	}
	return f, LookupFound, nil
}

// Record stores a lookup's result on an open record. An account another
// open record already holds is refused.
func (s *Service) Record(ctx context.Context, id string, f Found, result string) error {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return ErrNotFound
	}
	err := store.New(s.pool).RecordPendingLookup(ctx, store.RecordPendingLookupParams{ID: uid, Result: result, Oid: f.OID, DisplayName: f.Name, Department: f.Department})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return ErrTaken
	}
	if err != nil {
		return fmt.Errorf("pending: record lookup: %w", err)
	}
	return nil
}

// UserWithEmail is whether someone who already uses Iglu has email.
func (s *Service) UserWithEmail(ctx context.Context, email string) (bool, error) {
	taken, err := store.New(s.pool).UserWithEmail(ctx, email)
	if err != nil {
		return false, fmt.Errorf("pending: email in use: %w", err)
	}
	return taken, nil
}

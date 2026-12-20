// Package overrides keeps user overrides: policy-field values set for one
// person, with a reason and an optional end (spec §5.1). They come after
// every policy in the merge, so they can loosen a restriction for that
// person; the global ceilings still cap them.
package overrides

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Override is one person's override as it is stored.
type Override struct {
	UserID, User string
	// Fields holds only the fields the override sets, by registry key.
	Fields    map[string]json.RawMessage
	Reason    string
	ExpiresAt *time.Time
	Version   int
	// UpdatedBy names who made the last change; empty when unknown.
	UpdatedBy string
	UpdatedAt time.Time
}

// Draft is an override as someone wants it to be.
type Draft struct {
	Fields    map[string]json.RawMessage
	Reason    string
	ExpiresAt *time.Time
}

// Problem is a refusal the caller can show: a code for programs, a sentence
// for people, and the part of the draft it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "overrides: " + p.Code + ": " + p.Message }

var (
	errNotFound = &Problem{Code: "not_found", Message: "This person has no override."}
	errNoUser   = &Problem{Code: "user_not_found", Message: "There is no person with that id."}
	errConflict = &Problem{Code: "conflict", Message: "Someone else changed this override. Reload it and make your change again."}
)

// Service reads and changes overrides.
type Service struct{ pool *store.DB }

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

// List returns every override, by the person's name, ended ones included
// until someone removes them.
func (s *Service) List(ctx context.Context) ([]Override, error) {
	rows, err := store.New(s.pool).ListOverrides(ctx)
	if err != nil {
		return nil, fmt.Errorf("overrides: %w", err)
	}
	out := make([]Override, len(rows))
	for i, r := range rows {
		o := Override{UserID: r.UserID.String(), User: r.UserName, Reason: r.Reason, Version: int(r.Version), UpdatedBy: r.UpdatedBy, UpdatedAt: r.UpdatedAt.Time}
		if err := json.Unmarshal(r.Fields, &o.Fields); err != nil {
			return nil, fmt.Errorf("overrides: %w", err)
		}
		if r.ExpiresAt.Valid {
			end := r.ExpiresAt.Time
			o.ExpiresAt = &end
		}
		out[i] = o
	}
	return out, nil
}

// Get returns one person's override.
func (s *Service) Get(ctx context.Context, userID string) (Override, error) {
	all, err := s.List(ctx)
	if err != nil {
		return Override{}, err
	}
	for _, o := range all {
		if o.UserID == userID {
			return o, nil
		}
	}
	return Override{}, errNotFound
}

// Put gives a person an override (version 0) or replaces theirs, from the
// version the caller read. by is the id of who makes the change.
func (s *Service) Put(ctx context.Context, userID string, version int, d Draft, by string) (Override, error) {
	var user pgtype.UUID
	if user.Scan(userID) != nil {
		return Override{}, errNoUser
	}
	reason, fields, err := check(d, time.Now())
	if err != nil {
		return Override{}, err
	}
	var author pgtype.UUID
	_ = author.Scan(by) // no author when by is empty
	var end pgtype.Timestamptz
	if d.ExpiresAt != nil {
		end = pgtype.Timestamptz{Time: *d.ExpiresAt, Valid: true}
	}
	q := store.New(s.pool)
	var n int64
	if version == 0 {
		n, err = q.InsertOverride(ctx, store.InsertOverrideParams{UserID: user, Fields: fields, Reason: reason, ExpiresAt: end, UpdatedBy: author})
	} else {
		n, err = q.UpdateOverride(ctx, store.UpdateOverrideParams{UserID: user, Fields: fields, Reason: reason, ExpiresAt: end, UpdatedBy: author,
			ReadVersion: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" { // no such person
		return Override{}, errNoUser
	}
	if err != nil {
		return Override{}, fmt.Errorf("overrides: %w", err)
	}
	if n == 0 { // one exists already, or it changed since it was read
		return Override{}, errConflict
	}
	return s.Get(ctx, userID)
}

// Delete removes a person's override.
func (s *Service) Delete(ctx context.Context, userID string) error {
	var user pgtype.UUID
	if user.Scan(userID) != nil {
		return errNotFound
	}
	n, err := store.New(s.pool).DeleteOverride(ctx, user)
	if err != nil {
		return fmt.Errorf("overrides: %w", err)
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// check returns the draft's trimmed reason and its fields as stored JSON, or
// the first thing wrong with it.
func check(d Draft, now time.Time) (string, []byte, error) {
	reason := strings.TrimSpace(d.Reason)
	switch {
	case len(d.Fields) == 0:
		return "", nil, &Problem{Code: "invalid", Field: "fields", Message: "An override sets at least one field."}
	case reason == "" || utf8.RuneCountInString(reason) > 500:
		return "", nil, &Problem{Code: "invalid", Field: "reason", Message: "Give a reason of 1 to 500 characters."}
	case d.ExpiresAt != nil && !d.ExpiresAt.After(now):
		return "", nil, &Problem{Code: "invalid", Field: "expires_at", Message: "Choose an end in the future, or no end."}
	}
	keys := make([]string, 0, len(d.Fields))
	for key := range d.Fields {
		keys = append(keys, key)
	}
	slices.Sort(keys) // the same draft always gets the same answer
	for _, key := range keys {
		def, ok := registry.Lookup(key)
		if !ok || !slices.Contains(def.Scopes, registry.ScopeUserOverride) {
			return "", nil, &Problem{Code: "invalid_field", Field: key, Message: fmt.Sprintf("%s is not something an override can set.", key)}
		}
		if err := def.Validate(d.Fields[key]); err != nil {
			return "", nil, &Problem{Code: "invalid_field", Field: key, Message: fmt.Sprintf("%s: %s.", def.Label, err)}
		}
	}
	raw, err := json.Marshal(d.Fields)
	if err != nil {
		return "", nil, fmt.Errorf("overrides: %w", err)
	}
	return reason, raw, nil
}

// Package ops holds the operational controls of spec §15: freezes, the
// emergency stop and quarantine.
package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The scopes of a freeze.
const (
	ScopeAll       = "all"
	ScopeGroups    = "groups"
	ScopeTemplates = "templates"
)

// MessageMax is the longest message a freeze can show.
const MessageMax = 280

// ErrNoFreeze means there is no open freeze with the id.
var ErrNoFreeze = errors.New("ops: no such freeze")

// Freeze stops igloos in its scope from being created, started or resumed
// while running ones carry on (spec §15.1).
type Freeze struct {
	ID    string
	Scope string
	// Targets are group ids or template ids, by scope.
	Targets  []string
	Message  string
	ETA      *time.Time
	StartsAt time.Time
	Reason   string
	// StopID names the emergency stop that left this freeze on, if one did.
	StopID    string
	CreatedAt time.Time
}

// InForce reports whether the freeze applies at now; before its start it is
// only scheduled.
func (f Freeze) InForce(now time.Time) bool { return !now.Before(f.StartsAt) }

// Check validates a freeze as it would be stored, and returns the field at
// fault with a sentence. It trims the message and drops repeated targets.
func (f *Freeze) Check(now time.Time) (field, problem string) {
	f.Message = strings.TrimSpace(f.Message)
	f.Targets = slices.Compact(slices.Sorted(slices.Values(f.Targets)))
	switch {
	case f.Scope != ScopeAll && f.Scope != ScopeGroups && f.Scope != ScopeTemplates:
		return "scope", "The scope is all, groups or templates."
	case (f.Scope == ScopeAll) != (len(f.Targets) == 0):
		return "targets", "Choose groups or templates for a scoped freeze, and none for all."
	case f.Message == "" || utf8.RuneCountInString(f.Message) > MessageMax || strings.ContainsFunc(f.Message, unicode.IsControl):
		return "message", "Give a message of one line, at most 280 characters. Everyone sees it."
	case f.ETA != nil && !f.ETA.After(now):
		return "eta", "The expected end must be in the future."
	case f.ETA != nil && !f.ETA.After(f.StartsAt):
		return "eta", "The expected end must be after the start."
	}
	return "", ""
}

// Service reads and changes the operational controls.
type Service struct {
	pool *store.DB
	Now  func() time.Time
	// Audit records emergency stops.
	Audit *audit.Log
	// ServerID is this server's among those that run (spec §15.3), for a stop
	// it works; empty in the host tool.
	ServerID string
	// Halt does one igloo's part of an emergency stop and waits for it
	// (igloos.Service.Halt); false means there was nothing to do.
	Halt func(ctx context.Context, id, mode string, by audit.Event) (bool, error)
	// Tagged, if set, lists the container ids that carry a Proxmox tag, for
	// a stop by tag.
	Tagged func(ctx context.Context, tag string) ([]int32, error)
	// Settings, if set, gives global settings; unset, their defaults apply.
	Settings interface {
		Decode(key string, into any) error
	}
	// Notices, if set, tells owners their igloos are being stopped.
	Notices interface {
		Send(ctx context.Context, users []string, n notify.Notice) (int, error)
	}
}

// New returns the service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool), Now: time.Now} }

// Freezes lists the open freezes, in force or scheduled, earliest first.
func (s *Service) Freezes(ctx context.Context) ([]Freeze, error) {
	rows, err := store.New(s.pool).OpenFreezes(ctx)
	if err != nil {
		return nil, fmt.Errorf("ops: %w", err)
	}
	out := make([]Freeze, len(rows))
	for i, r := range rows {
		out[i] = Freeze{ID: r.ID.String(), Scope: r.Scope, Targets: r.Targets, Message: r.Message, StartsAt: r.StartsAt.Time, Reason: r.Reason, CreatedAt: r.CreatedAt.Time}
		if r.Eta.Valid {
			out[i].ETA = &r.Eta.Time
		}
		if r.StopID.Valid {
			out[i].StopID = r.StopID.String()
		}
	}
	return out, nil
}

// Freeze stores a checked freeze. by is the admin's user id, or empty for
// the host tool.
func (s *Service) Freeze(ctx context.Context, f Freeze, by string) (Freeze, error) {
	arg := store.InsertFreezeParams{Scope: f.Scope, Targets: f.Targets, Message: f.Message, StartsAt: pgtype.Timestamptz{Time: f.StartsAt, Valid: true}, Reason: f.Reason}
	if arg.Targets == nil {
		arg.Targets = []string{}
	}
	if f.ETA != nil {
		arg.Eta = pgtype.Timestamptz{Time: *f.ETA, Valid: true}
	}
	_ = arg.StopID.Scan(f.StopID) // none when empty
	_ = arg.CreatedBy.Scan(by)    // none when empty
	row, err := store.New(s.pool).InsertFreeze(ctx, arg)
	if err != nil {
		return Freeze{}, fmt.Errorf("ops: %w", err)
	}
	f.ID, f.CreatedAt = row.ID.String(), row.CreatedAt.Time
	return f, nil
}

// Lift ends an open freeze, in force or scheduled.
func (s *Service) Lift(ctx context.Context, id, by string) error {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return ErrNoFreeze
	}
	arg := store.LiftFreezeParams{ID: uid}
	_ = arg.LiftedBy.Scan(by)
	n, err := store.New(s.pool).LiftFreeze(ctx, arg)
	switch {
	case err != nil:
		return fmt.Errorf("ops: %w", err)
	case n == 0:
		return ErrNoFreeze
	}
	return nil
}

// Frozen returns the message of the first freeze in force that covers an
// owner's igloo made from template, or "" when none does: one for all, one
// for a group the owner belongs to (directly or through a parent), or one
// for the template or for the official one that a team template came from.
func (s *Service) Frozen(ctx context.Context, owner pgtype.UUID, template string) (string, error) {
	all, err := s.Freezes(ctx)
	if err != nil {
		return "", err
	}
	var groups, below []string
	now := s.Now()
	for _, f := range all {
		if !f.InForce(now) {
			continue
		}
		switch f.Scope {
		case ScopeAll:
			return f.Message, nil
		case ScopeTemplates:
			if below == nil { // a team template is held with the official one below it
				if below, err = store.New(s.pool).BaseTemplates(ctx, template); err != nil {
					return "", fmt.Errorf("ops: %w", err)
				}
				below = append(below, template)
			}
			if slices.ContainsFunc(below, func(t string) bool { return slices.Contains(f.Targets, t) }) {
				return f.Message, nil
			}
		case ScopeUsers:
			if slices.Contains(f.Targets, owner.String()) {
				return f.Message, nil
			}
		case ScopeGroups:
			if groups == nil {
				if groups, err = s.groupsOf(ctx, owner); err != nil {
					return "", err
				}
			}
			for _, g := range f.Targets {
				if slices.Contains(groups, g) {
					return f.Message, nil
				}
			}
		}
	}
	return "", nil
}

// groupsOf lists the groups a person is in, directly or through a group
// below, never nil.
func (s *Service) groupsOf(ctx context.Context, person pgtype.UUID) ([]string, error) {
	q := store.New(s.pool)
	direct, err := q.MemberGroupsOf(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("ops: %w", err)
	}
	ids := make([]pgtype.UUID, len(direct))
	for i, g := range direct {
		_ = ids[i].Scan(g)
	}
	above, err := q.GroupsAbove(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("ops: %w", err)
	}
	return append(append([]string{}, direct...), above...), nil
}

// Known reports whether every target names a group or template, by scope.
func (s *Service) Known(ctx context.Context, scope string, targets []string) (bool, error) {
	q := store.New(s.pool)
	var found []string
	var err error
	switch scope {
	case ScopeGroups:
		ids := make([]pgtype.UUID, len(targets))
		for i, t := range targets {
			if ids[i].Scan(t) != nil {
				return false, nil
			}
		}
		found, err = q.ExistingGroups(ctx, ids)
	case ScopeTemplates:
		found, err = q.ExistingTemplates(ctx, targets)
	}
	if err != nil {
		return false, fmt.Errorf("ops: %w", err)
	}
	return len(found) == len(targets), nil
}

package status

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ErrNoOverride is Clear's answer when the component has no override.
var ErrNoOverride = errors.New("status: no override for that component")

// Store keeps admins' overrides.
type Store struct{ pool *store.DB }

// NewStore returns a Store on pool.
func NewStore(pool *pgxpool.Pool) *Store { return &Store{pool: store.Route(pool)} }

// Overrides returns the overrides in force; it is a Sources.Overrides.
func (s *Store) Overrides(ctx context.Context) ([]Override, error) {
	rows, err := store.New(s.pool).StatusOverrides(ctx)
	if err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	out := make([]Override, len(rows))
	for i, r := range rows {
		out[i] = Override{Component: r.Component, State: State(r.State), Message: r.Message, ExpiresAt: r.ExpiresAt.Time}
	}
	return out, nil
}

// Set puts an override in force, replacing the component's last one. by is
// the admin's user id.
func (s *Store) Set(ctx context.Context, o Override, by string) error {
	arg := store.SetStatusOverrideParams{Component: o.Component, State: string(o.State), Message: o.Message}
	if !o.ExpiresAt.IsZero() {
		arg.ExpiresAt = pgtype.Timestamptz{Time: o.ExpiresAt, Valid: true}
	}
	_ = arg.SetBy.Scan(by) // unknown when by is not an id
	if err := store.New(s.pool).SetStatusOverride(ctx, arg); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	return nil
}

// Clear removes a component's override.
func (s *Store) Clear(ctx context.Context, component string) error {
	n, err := store.New(s.pool).ClearStatusOverride(ctx, component)
	switch {
	case err != nil:
		return fmt.Errorf("status: %w", err)
	case n == 0:
		return ErrNoOverride
	}
	return nil
}

// Forget drops the last worked-out page, so a change shows at once.
func (p *Page) Forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last.UpdatedAt = time.Time{}
}

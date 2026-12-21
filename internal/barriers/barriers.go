// Package barriers keeps information barriers (spec §5.9): two sides of
// groups that may not meet, the crossings compliance approves, and the
// attempts barriers stop.
package barriers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Modes a barrier can have.
const (
	Block            = "block"
	CrossingRequired = "crossing_required"
)

// maxGroups is how many groups one side may list.
const maxGroups = 50

// Ref names a group.
type Ref struct{ ID, Name string }

// Barrier is a barrier as stored.
type Barrier struct {
	ID, Name, Description, Mode string
	Owner, OwnerName            string // Owner is a user id; empty once that user is deleted
	Enabled                     bool
	SideA, SideB                []Ref
	Version                     int
	UpdatedAt                   time.Time
}

// Draft is a barrier as someone wants it to be; sides hold group ids.
type Draft struct {
	Name, Description, Mode, Owner string
	Enabled                        bool
	SideA, SideB                   []string
}

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "barriers: " + p.Code + ": " + p.Message }

var errNotFound = &Problem{Code: "not_found", Message: "There is no barrier with that id."}

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

// Service reads and changes barriers, and checks people against them.
type Service struct {
	pool   *store.DB
	groups *groups.Service
}

// New returns a Service on pool, finding people's groups with g. Writes
// join the request's transaction when there is one, so a proposed change
// waits for approval (D-201).
func New(pool *pgxpool.Pool, g *groups.Service) *Service {
	return &Service{pool: store.Route(pool), groups: g}
}

// List returns every barrier by name.
func (s *Service) List(ctx context.Context) ([]Barrier, error) {
	q := store.New(s.pool)
	rows, err := q.Barriers(ctx)
	if err != nil {
		return nil, fmt.Errorf("barriers: list: %w", err)
	}
	out := make([]Barrier, len(rows))
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		out[i], ids[i] = barrierOf(store.BarrierRow(r)), r.ID
	}
	return out, s.addSides(ctx, q, out, ids)
}

// Get returns one barrier.
func (s *Service) Get(ctx context.Context, id string) (Barrier, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Barrier{}, errNotFound
	}
	q := store.New(s.pool)
	r, err := q.Barrier(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Barrier{}, errNotFound
	}
	if err != nil {
		return Barrier{}, fmt.Errorf("barriers: get: %w", err)
	}
	out := []Barrier{barrierOf(r)}
	return out[0], s.addSides(ctx, q, out, []pgtype.UUID{key})
}

func (s *Service) addSides(ctx context.Context, q *store.Queries, out []Barrier, ids []pgtype.UUID) error {
	rows, err := q.BarrierSides(ctx, ids)
	if err != nil {
		return fmt.Errorf("barriers: sides: %w", err)
	}
	at := map[string]*Barrier{}
	for i := range out {
		out[i].SideA, out[i].SideB = []Ref{}, []Ref{}
		at[out[i].ID] = &out[i]
	}
	for _, r := range rows {
		b, ref := at[r.BarrierID.String()], Ref{ID: r.GroupID.String(), Name: r.GroupName}
		if r.Side == "a" {
			b.SideA = append(b.SideA, ref)
		} else {
			b.SideB = append(b.SideB, ref)
		}
	}
	return nil
}

// Create stores a new barrier.
func (s *Service) Create(ctx context.Context, d Draft) (Barrier, error) {
	p, a, b, err := check(d)
	if err != nil {
		return Barrier{}, err
	}
	var id pgtype.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if id, err = q.InsertBarrier(ctx, p); err != nil {
			return err
		}
		return writeSides(ctx, q, id, a, b)
	})
	if err != nil {
		return Barrier{}, writeError(err, p.Name)
	}
	return s.Get(ctx, id.String())
}

// Change replaces a barrier with d, at the version the caller read.
func (s *Service) Change(ctx context.Context, id string, version int, d Draft) (Barrier, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Barrier{}, err
	}
	p, a, b, err := check(d)
	if err != nil {
		return Barrier{}, err
	}
	var key pgtype.UUID
	_ = key.Scan(id) // Get read it
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		_, err := q.UpdateBarrier(ctx, store.UpdateBarrierParams{ID: key, Name: p.Name, Description: p.Description, Mode: p.Mode,
			OwnerID: p.OwnerID, Enabled: p.Enabled, Version: int32(version)}) //nolint:gosec // G115: a version the caller read back
		if err != nil {
			return err
		}
		if err := q.DeleteBarrierSides(ctx, key); err != nil {
			return err
		}
		return writeSides(ctx, q, key, a, b)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Barrier{}, &Problem{Code: "conflict", Message: "Someone else changed this barrier. Reload it and make your change again."}
	}
	if err != nil {
		return Barrier{}, writeError(err, p.Name)
	}
	return s.Get(ctx, id)
}

func writeSides(ctx context.Context, q *store.Queries, id pgtype.UUID, a, b []pgtype.UUID) error {
	if err := q.InsertBarrierSides(ctx, store.InsertBarrierSidesParams{BarrierID: id, Side: "a", Groups: a}); err != nil {
		return err
	}
	return q.InsertBarrierSides(ctx, store.InsertBarrierSidesParams{BarrierID: id, Side: "b", Groups: b})
}

// check trims d and checks every field, in the order a form shows them.
func check(d Draft) (store.InsertBarrierParams, []pgtype.UUID, []pgtype.UUID, error) {
	p := store.InsertBarrierParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description), Mode: d.Mode, Enabled: d.Enabled}
	if p.Name == "" || len(p.Name) > 100 {
		return p, nil, nil, invalid("name", "Give the barrier a name of up to 100 characters.")
	}
	if len(p.Description) > 500 {
		return p, nil, nil, invalid("description", "Keep the description to 500 characters.")
	}
	if p.Mode != Block && p.Mode != CrossingRequired {
		return p, nil, nil, invalid("mode", "Choose block, or crossing_required to allow approved crossings.")
	}
	if err := p.OwnerID.Scan(d.Owner); err != nil {
		return p, nil, nil, invalid("owner", "Choose the person who owns the barrier.")
	}
	a, err := groupIDs("side_a", d.SideA)
	if err != nil {
		return p, nil, nil, err
	}
	b, err := groupIDs("side_b", d.SideB)
	if err != nil {
		return p, nil, nil, err
	}
	for _, g := range a {
		if slices.Contains(b, g) {
			return p, nil, nil, invalid("side_b", "A group cannot be on both sides of a barrier.")
		}
	}
	return p, a, b, nil
}

func groupIDs(field string, ids []string) ([]pgtype.UUID, error) {
	if len(ids) == 0 || len(ids) > maxGroups {
		return nil, invalid(field, fmt.Sprintf("Put 1 to %d groups on each side.", maxGroups))
	}
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var g pgtype.UUID
		if g.Scan(id) != nil {
			return nil, invalid(field, fmt.Sprintf("%q is not a group id.", id))
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

func writeError(err error, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch {
		case pg.Code == "23505":
			return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a barrier named %q.", name), Field: "name"}
		case pg.Code == "23503" && pg.ConstraintName == "barrier_sides_group_id_fkey":
			return invalid("side_a", "One of the groups does not exist. Reload the groups and choose again.")
		case pg.Code == "23503":
			return invalid("owner", "Choose the person who owns the barrier.")
		}
	}
	return fmt.Errorf("barriers: write: %w", err)
}

func barrierOf(r store.BarrierRow) Barrier {
	b := Barrier{ID: r.ID.String(), Name: r.Name, Description: r.Description, Mode: r.Mode, OwnerName: r.OwnerName,
		Enabled: r.Enabled, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
	if r.OwnerID.Valid {
		b.Owner = r.OwnerID.String()
	}
	return b
}

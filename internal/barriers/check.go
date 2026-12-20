package barriers

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Purposes a check is made for, as recorded with a stopped attempt.
const (
	Inspect    = "inspect"    // an admin reading or acting on someone's igloo
	Approve    = "approve"    // routing a request to an approver
	Find       = "find"       // finding a person in a picker
	Membership = "membership" // adding a person to a group
)

// Stop is the barrier that keeps two people apart.
type Stop struct{ BarrierID, Name, Mode string }

// sides is which sides of each barrier a person is on.
type sides map[string]map[string]bool

// sidesOf works out a person's sides from every group they count as a
// member of (spec §5.9: nested and linked membership included).
func (s *Service) sidesOf(ctx context.Context, rows []store.EnabledBarrierSidesRow, user string) (sides, error) {
	held, err := s.groups.Of(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("barriers: groups of %s: %w", user, err)
	}
	in := map[string]bool{}
	for _, g := range held {
		in[g.ID] = true
	}
	out := sides{}
	for _, r := range rows {
		if in[r.GroupID.String()] {
			b := r.BarrierID.String()
			if out[b] == nil {
				out[b] = map[string]bool{}
			}
			out[b][r.Side] = true
		}
	}
	return out, nil
}

// across says whether a and b are on opposite sides. Someone on both
// sides is across from everyone on either (spec §5.9: they share with
// neither).
func across(a, b map[string]bool) bool {
	return a["a"] && b["b"] || a["b"] && b["a"]
}

// Check reports the barrier, if any, that keeps actor from other: in block
// mode always, in crossing_required mode unless an approved crossing
// between them is in force. It returns nil when they may meet.
//
// shortcut: sides are worked out from the database on every call (a few
// queries per person); add the LISTEN/NOTIFY-invalidated cache of spec
// §18 if pickers or lists show it in profiles.
func (s *Service) Check(ctx context.Context, actor, other string) (*Stop, error) {
	return s.between(ctx, actor, other, true)
}

// between is Check; crossings counts approved crossings, or not, to find
// the barrier a crossing would be for.
func (s *Service) between(ctx context.Context, actor, other string, crossings bool) (*Stop, error) {
	if actor == other {
		return nil, nil
	}
	q := store.New(s.pool)
	rows, err := q.EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	mine, err := s.sidesOf(ctx, rows, actor)
	if err != nil || len(mine) == 0 {
		return nil, err
	}
	theirs, err := s.sidesOf(ctx, rows, other)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, r := range rows {
		b := r.BarrierID.String()
		if seen[b] || !across(mine[b], theirs[b]) {
			continue
		}
		seen[b] = true
		if crossings && r.Mode == CrossingRequired {
			ok, err := q.ActiveCrossing(ctx, store.ActiveCrossingParams{BarrierID: r.BarrierID, A: actor, B: other})
			if err != nil {
				return nil, fmt.Errorf("barriers: crossing: %w", err)
			}
			if ok {
				continue
			}
		}
		return &Stop{BarrierID: b, Name: r.Name, Mode: r.Mode}, nil
	}
	return nil, nil
}

// Stopped records an attempt a barrier stopped, for the barriers page and
// the anomaly rule.
func (s *Service) Stopped(ctx context.Context, stop *Stop, actor, other, purpose string) error {
	var b, a, o pgtype.UUID
	_ = b.Scan(stop.BarrierID)
	_ = a.Scan(actor) // an unparsable id is stored as null
	_ = o.Scan(other)
	if err := store.New(s.pool).InsertBarrierEvent(ctx, store.InsertBarrierEventParams{BarrierID: b, ActorID: a, OtherID: o, Purpose: purpose}); err != nil {
		return fmt.Errorf("barriers: record stop: %w", err)
	}
	return nil
}

// Conflict is a person whom joining groups would put on both sides of a
// barrier (spec §5.9).
type Conflict struct{ User, BarrierID, Barrier string }

// Conflicts lists the people that adding to the group would put on both
// sides of a barrier they are not already on both sides of.
func (s *Service) Conflicts(ctx context.Context, group string, users []string) ([]Conflict, error) {
	rows, err := store.New(s.pool).EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	above, err := s.groups.Above(ctx, group)
	if err != nil {
		return nil, err
	}
	joins := sides{}
	names := map[string]string{}
	for _, r := range rows {
		b := r.BarrierID.String()
		names[b] = r.Name
		if slices.Contains(above, r.GroupID.String()) {
			if joins[b] == nil {
				joins[b] = map[string]bool{}
			}
			joins[b][r.Side] = true
		}
	}
	if len(joins) == 0 {
		return nil, nil
	}
	var out []Conflict
	for _, user := range users {
		now, err := s.sidesOf(ctx, rows, user)
		if err != nil {
			return nil, err
		}
		for _, b := range slices.Sorted(maps.Keys(joins)) {
			before := now[b]
			both := (before["a"] || joins[b]["a"]) && (before["b"] || joins[b]["b"])
			if both && (!before["a"] || !before["b"]) {
				out = append(out, Conflict{User: user, BarrierID: b, Barrier: names[b]})
			}
		}
	}
	return out, nil
}

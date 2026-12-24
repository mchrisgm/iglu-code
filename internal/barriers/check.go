package barriers

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Purposes a check is made for, as recorded with a stopped attempt.
const (
	Inspect    = "inspect"    // an admin reading or acting on someone's igloo
	Approve    = "approve"    // routing a request to an approver
	Find       = "find"       // finding a person in a picker
	Membership = "membership" // adding a person to a group
	SiteView   = "site_view"  // opening a person's hosted site
	SiteShare  = "site_share" // naming a person in a site's audience
	Share      = "share"      // sharing an igloo's files with a person
	ShareView  = "share_view" // opening the files a person shares
	Transfer   = "transfer"   // giving an igloo to a person

	Collaborate = "collaborate" // joining a person's igloo, or asking them into it
)

// Stop is the barrier that keeps two people apart.
type Stop struct{ BarrierID, Name, Mode string }

// Resource is something of one person's that another may cross a barrier to
// reach without the barrier opening between the two (spec §5.9: "with whom
// or which resource"). Kind is igloo, site or project; a data source is
// never one, since no crossing opens it.
type Resource struct{ Kind, ID string }

// Kinds of resource a crossing may name.
const (
	Igloo   = "igloo"
	Site    = "site"
	Project = "project"
)

func (r Resource) key() string { return r.Kind + ":" + r.ID }

func keys(on []Resource) []string {
	out := make([]string, len(on))
	for i, r := range on {
		out[i] = r.key()
	}
	return out
}

// sides is which sides of each barrier a person is on.
type sides map[string]map[string]bool

// sidesOf works out a person's sides from every group they count as a
// member of (spec §5.9: nested and linked membership included).
func (s *Service) sidesOf(ctx context.Context, rows []store.EnabledBarrierSidesRow, user string) (sides, error) {
	held, err := s.groups.Of(ctx, user)
	if err != nil {
		return nil, fmt.Errorf("barriers: groups of %s: %w", user, err)
	}
	in := make([]string, len(held))
	for i, g := range held {
		in[i] = g.ID
	}
	return sidesIn(rows, in), nil
}

// sidesIn is the sides held through any of groups.
func sidesIn(rows []store.EnabledBarrierSidesRow, groups []string) sides {
	out := sides{}
	for _, r := range rows {
		if slices.Contains(groups, r.GroupID.String()) {
			b := r.BarrierID.String()
			if out[b] == nil {
				out[b] = map[string]bool{}
			}
			out[b][r.Side] = true
		}
	}
	return out
}

// OtherSide returns those of groups, naming what carries a side such as a
// data source, that an enabled barrier keeps user from (spec §5.9). A group
// is on its own side and on those of the groups above it. Neither an
// approved crossing nor barriers.exempt counts: the spec says never. A group
// that does not exist is on no side.
//
// shortcut: every group is loaded once for each of groups; load them once
// if many sources carry different sides.
func (s *Service) OtherSide(ctx context.Context, user string, groups []string) (map[string]bool, error) {
	if len(groups) == 0 {
		return nil, nil
	}
	rows, err := store.New(s.pool).EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	mine, err := s.sidesOf(ctx, rows, user)
	if err != nil || len(mine) == 0 {
		return nil, err
	}
	out := map[string]bool{}
	for _, g := range groups {
		above, err := s.groups.Above(ctx, g)
		if err != nil {
			return nil, err
		}
		for b, theirs := range sidesIn(rows, above) {
			if across(mine[b], theirs) {
				out[g] = true
			}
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
// between them, or to one of the resources being reached, is in force. It
// returns nil when they may meet.
//
// shortcut: sides are worked out from the database on every call (a few
// queries per person); add the LISTEN/NOTIFY-invalidated cache of spec
// §18 if pickers or lists show it in profiles.
func (s *Service) Check(ctx context.Context, actor, other string, on ...Resource) (*Stop, error) {
	return s.between(ctx, actor, other, func(b pgtype.UUID) (bool, error) {
		return store.New(s.pool).ActiveCrossing(ctx, store.ActiveCrossingParams{BarrierID: b, A: actor, B: other, Resources: keys(on)})
	})
}

// between is the first barrier between the two that passed does not let by,
// asked only of barriers that can be crossed; nil lets none by.
func (s *Service) between(ctx context.Context, actor, other string, passed func(barrier pgtype.UUID) (bool, error)) (*Stop, error) {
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
		if passed != nil && r.Mode == CrossingRequired {
			ok, err := passed(r.BarrierID)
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

// HasSideFrom reports whether an enabled barrier has user on a side because of
// the Entra groups or GitHub teams of their account of provider.
func (s *Service) HasSideFrom(ctx context.Context, user, provider string) (bool, error) {
	var person pgtype.UUID
	if err := person.Scan(user); err != nil {
		return false, fmt.Errorf("barriers: user %q: %w", user, err)
	}
	q := store.New(s.pool)
	rows, err := q.EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return false, err
	}
	linked, err := q.GroupsLinkedThrough(ctx, store.GroupsLinkedThroughParams{UserID: person, Provider: provider})
	if err != nil {
		return false, err
	}
	for _, g := range linked {
		above, err := s.groups.Above(ctx, g.String())
		if err != nil {
			return false, err
		}
		if len(sidesIn(rows, above)) > 0 {
			return true, nil
		}
	}
	return false, nil
}

// Stopped records an attempt a barrier stopped, for the barriers page and
// the anomaly rule.
//
// It returns how many attempts of actor were stopped in the last day,
// this one included, for the anomaly rule.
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
func (s *Service) Conflicts(ctx context.Context, users []string, into ...string) ([]Conflict, error) {
	rows, err := store.New(s.pool).EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var above []string
	for _, group := range into {
		up, err := s.groups.Above(ctx, group)
		if err != nil {
			return nil, err
		}
		above = append(above, up...)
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

// Event is an attempt a barrier stopped.
type Event struct {
	ID                 int64
	BarrierID, Barrier string
	Actor, ActorName   string
	Other, OtherName   string
	Purpose            string
	At                 time.Time
}

// Events lists the attempts stopped since since, newest first, of one
// barrier or, with barrier empty, of all.
func (s *Service) Events(ctx context.Context, barrier string, since time.Time) ([]Event, error) {
	arg := store.BarrierEventsParams{Since: pgtype.Timestamptz{Time: since, Valid: true}}
	if barrier != "" && arg.Barrier.Scan(barrier) != nil {
		return []Event{}, nil
	}
	rows, err := store.New(s.pool).BarrierEvents(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("barriers: events: %w", err)
	}
	out := make([]Event, len(rows))
	for i, r := range rows {
		out[i] = Event{ID: r.ID, Barrier: r.BarrierName, ActorName: r.ActorName, OtherName: r.OtherName, Purpose: r.Purpose, At: r.CreatedAt.Time}
		if r.BarrierID.Valid {
			out[i].BarrierID = r.BarrierID.String()
		}
		if r.ActorID.Valid {
			out[i].Actor = r.ActorID.String()
		}
		if r.OtherID.Valid {
			out[i].Other = r.OtherID.String()
		}
	}
	return out, nil
}

// Members are the people on each side of a barrier, and those on both.
type Members struct{ SideA, SideB, Both []groups.Ref }

// MembersOf lists who is on each side of b, by name: members of its groups,
// of the groups below them and through their links.
func (s *Service) MembersOf(ctx context.Context, b Barrier) (Members, error) {
	side := func(refs []Ref) (map[string]groups.Ref, error) {
		out := map[string]groups.Ref{}
		for _, g := range refs {
			members, err := s.groups.Members(ctx, g.ID)
			if err != nil {
				return nil, err
			}
			for _, m := range members {
				out[m.User.ID] = m.User
			}
		}
		return out, nil
	}
	a, err := side(b.SideA)
	if err != nil {
		return Members{}, err
	}
	bb, err := side(b.SideB)
	if err != nil {
		return Members{}, err
	}
	out := Members{SideA: []groups.Ref{}, SideB: []groups.Ref{}, Both: []groups.Ref{}}
	for id, r := range a {
		if _, ok := bb[id]; ok {
			out.Both = append(out.Both, r)
		}
		out.SideA = append(out.SideA, r)
	}
	for _, r := range bb {
		out.SideB = append(out.SideB, r)
	}
	byName := func(x, y groups.Ref) int { return strings.Compare(x.Name, y.Name) }
	slices.SortFunc(out.SideA, byName)
	slices.SortFunc(out.SideB, byName)
	slices.SortFunc(out.Both, byName)
	return out, nil
}

// Barred lists the people a barrier keeps actor from (spec §5.9), for
// leaving them out of what actor can find: everyone on the far side of a
// barrier in force, unless an approved crossing joins them for a
// crossing_required one.
//
// shortcut: members of every far-side group are listed on each call; cache
// them with the sides (see Check) if search shows it in profiles.
func (s *Service) Barred(ctx context.Context, actor string) ([]string, error) {
	q := store.New(s.pool)
	rows, err := q.EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	mine, err := s.sidesOf(ctx, rows, actor)
	if err != nil || len(mine) == 0 {
		return nil, err
	}
	seen := map[string]bool{actor: true}
	var out []string
	for _, r := range rows {
		if !across(mine[r.BarrierID.String()], map[string]bool{r.Side: true}) {
			continue
		}
		members, err := s.groups.Members(ctx, r.GroupID.String())
		if err != nil {
			return nil, fmt.Errorf("barriers: members of %s: %w", r.GroupID.String(), err)
		}
		for _, m := range members {
			if seen[m.User.ID] {
				continue
			}
			if r.Mode == CrossingRequired {
				ok, err := q.ActiveCrossing(ctx, store.ActiveCrossingParams{BarrierID: r.BarrierID, A: actor, B: m.User.ID, Resources: []string{}})
				if err != nil {
					return nil, fmt.Errorf("barriers: crossing: %w", err)
				}
				if ok {
					continue
				}
			}
			seen[m.User.ID] = true
			out = append(out, m.User.ID)
		}
	}
	return out, nil
}

// Opened are the resources approved crossings in force open to user, for
// keeping them in lists that leave out the people Barred names.
func (s *Service) Opened(ctx context.Context, user string) (map[Resource]bool, error) {
	var id pgtype.UUID
	if id.Scan(user) != nil {
		return nil, nil
	}
	rows, err := store.New(s.pool).OpenedResources(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("barriers: opened: %w", err)
	}
	out := make(map[Resource]bool, len(rows))
	for _, r := range rows {
		kind, id, _ := strings.Cut(r, ":")
		out[Resource{kind, id}] = true
	}
	return out, nil
}

// Splits names the barriers whose two sides joining all of groups would put
// one person on, as an invitation does before the person exists (spec
// §4.2: barriers are checked at invite time).
func (s *Service) Splits(ctx context.Context, groups []string) ([]string, error) {
	rows, err := store.New(s.pool).EnabledBarrierSides(ctx)
	if err != nil || len(rows) == 0 || len(groups) == 0 {
		return nil, err
	}
	in := map[string]bool{}
	for _, g := range groups {
		above, err := s.groups.Above(ctx, g)
		if err != nil {
			return nil, err
		}
		for _, a := range above {
			in[a] = true
		}
	}
	joins, names := sides{}, map[string]string{}
	for _, r := range rows {
		if in[r.GroupID.String()] {
			b := r.BarrierID.String()
			if joins[b] == nil {
				joins[b] = map[string]bool{}
			}
			joins[b][r.Side], names[b] = true, r.Name
		}
	}
	var out []string
	for _, b := range slices.Sorted(maps.Keys(joins)) {
		if joins[b]["a"] && joins[b]["b"] {
			out = append(out, names[b])
		}
	}
	return out, nil
}

package barriers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// DataSource is the kind of a suspension of data access. It is no crossing's
// resource: a barrier never lets a tagged source across (spec §5.9).
const DataSource = "data_source"

// Suspension is something shared before a barrier stood in the way, and the
// people the barrier now keeps it from. The checks at each door refuse them;
// this is the report of it.
type Suspension struct {
	Resource
	Name                    string
	Owners, People          []string // user ids
	OwnerNames, PeopleNames []string
	Since                   time.Time
}

// Suspended lists what a barrier suspends, newest first.
func (s *Service) Suspended(ctx context.Context, barrier string) ([]Suspension, error) {
	var id pgtype.UUID
	if id.Scan(barrier) != nil {
		return nil, nil
	}
	rows, err := store.New(s.pool).BarrierSuspensions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("barriers: suspensions: %w", err)
	}
	out := make([]Suspension, len(rows))
	for i, r := range rows {
		out[i] = Suspension{Resource: Resource{r.Kind, r.ObjectID.String()}, Name: r.Name, Owners: texts(r.Owners), People: texts(r.People),
			OwnerNames: r.OwnerNames, PeopleNames: r.PeopleNames, Since: r.FoundAt.Time}
	}
	return out, nil
}

// Suspend works out what b suspends now (spec §5.9: existing site audiences,
// collaborations and data access that cross it) and keeps the report. It
// returns what is new, with only the people newly kept from each thing.
// exempt are the holders of barriers.exempt, whom no barrier stops, except
// from a data source.
func (s *Service) Suspend(ctx context.Context, b Barrier, exempt []string) ([]Suspension, error) {
	var id pgtype.UUID
	if id.Scan(b.ID) != nil {
		return nil, errNotFound
	}
	var fresh []Suspension
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		enabled, err := q.LockBarrier(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // deleted meanwhile, and its report with it
		}
		if err != nil {
			return err
		}
		var now []Suspension
		if enabled {
			if now, err = s.crossing(ctx, q, id, b, exempt); err != nil {
				return err
			}
		}
		before, err := q.BarrierSuspensions(ctx, id)
		if err != nil {
			return err
		}
		had := map[Resource][]string{}
		for _, r := range before {
			had[Resource{r.Kind, r.ObjectID.String()}] = texts(r.People)
		}
		keep := []string{}
		for _, x := range now {
			keep = append(keep, x.key())
			var object pgtype.UUID
			if err := object.Scan(x.ID); err != nil {
				return err
			}
			if err := q.PutBarrierSuspension(ctx, store.PutBarrierSuspensionParams{BarrierID: id, Kind: x.Kind, ObjectID: object, Name: x.Name,
				Owners: ids(x.Owners), People: ids(x.People)}); err != nil {
				return err
			}
			x.People = slices.DeleteFunc(slices.Clone(x.People), func(p string) bool { return slices.Contains(had[x.Resource], p) })
			if len(x.People) > 0 {
				fresh = append(fresh, x)
			}
		}
		return q.DeleteBarrierSuspensions(ctx, store.DeleteBarrierSuspensionsParams{BarrierID: id, Keep: keep})
	})
	if err != nil {
		return nil, fmt.Errorf("barriers: suspend: %w", err)
	}
	return fresh, nil
}

// crossing lists what crosses b.
func (s *Service) crossing(ctx context.Context, q *store.Queries, id pgtype.UUID, b Barrier, exempt []string) ([]Suspension, error) {
	m, err := s.MembersOf(ctx, b)
	if err != nil {
		return nil, err
	}
	on := map[string]map[string]bool{} // person to the sides they are on
	add := func(side string, people []groups.Ref) {
		for _, p := range people {
			if on[p.ID] == nil {
				on[p.ID] = map[string]bool{}
			}
			on[p.ID][side] = true
		}
	}
	add("a", m.SideA)
	add("b", m.SideB)
	var everyone []string
	for p := range on {
		everyone = append(everyone, p)
	}
	slices.Sort(everyone)
	inForce, err := q.CrossingsInForce(ctx, id)
	if err != nil {
		return nil, err
	}
	open := map[[2]string]bool{} // person to the person or resource a crossing opens
	if b.Mode == CrossingRequired {
		for _, c := range inForce {
			var who counterpart
			_ = json.Unmarshal(c.CounterpartJson, &who) // Iglu writes it
			user := c.UserID.String()
			if who.Type == "resource" {
				open[[2]string{user, Resource{who.Kind, who.ID}.key()}] = true
			} else {
				open[[2]string{user, who.ID}], open[[2]string{who.ID, user}] = true, true
			}
		}
	}
	// kept are those of people b keeps from what owner has shared.
	kept := func(people []string, owner string, r Resource) []string {
		var out []string
		for _, p := range people {
			if p != owner && across(on[p], on[owner]) && !slices.Contains(exempt, p) && !open[[2]string{p, owner}] && !open[[2]string{p, r.key()}] {
				out = append(out, p)
			}
		}
		return out
	}
	var out []Suspension
	sites, err := q.SitesSharedBy(ctx, ids(everyone))
	if err != nil {
		return nil, err
	}
	inGroup := map[string][]string{}
	for _, site := range sites {
		owner, r := site.OwnerID.String(), Resource{Site, site.ID.String()}
		people := everyone // firm: anyone at the firm may open it
		if site.Exposure != "firm" {
			var audience struct{ Users, Groups []string }
			_ = json.Unmarshal(site.AudienceJson, &audience) // the hosting package writes it
			people = audience.Users
			for _, g := range audience.Groups {
				if _, ok := inGroup[g]; !ok {
					if inGroup[g], err = s.memberIDs(ctx, g); err != nil {
						return nil, err
					}
				}
				people = append(people, inGroup[g]...)
			}
		}
		if people = kept(unique(people), owner, r); len(people) > 0 {
			out = append(out, Suspension{Resource: r, Name: site.Name, Owners: []string{owner}, People: people})
		}
	}
	projects, err := q.ProjectsSharedBy(ctx, ids(everyone))
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		owner, r := p.OwnerID.String(), Resource{Project, p.ID.String()}
		if people := kept(unique(texts(p.Members)), owner, r); len(people) > 0 {
			out = append(out, Suspension{Resource: r, Name: p.Name, Owners: []string{owner}, People: people})
		}
	}
	shares, err := q.SharesBy(ctx, ids(everyone))
	if err != nil {
		return nil, err
	}
	igloos := map[string]*Suspension{} // an igloo can be shared and have guests
	keep := func(id, owner pgtype.UUID, name string, people []string) {
		if len(people) == 0 {
			return
		}
		if had := igloos[id.String()]; had != nil {
			had.People = unique(append(had.People, people...))
			return
		}
		igloos[id.String()] = &Suspension{Resource: Resource{Igloo, id.String()}, Name: name, Owners: []string{owner.String()}, People: people}
	}
	for _, ig := range shares {
		keep(ig.ID, ig.OwnerID, ig.Name, kept(unique(texts(ig.People)), ig.OwnerID.String(), Resource{Igloo, ig.ID.String()}))
	}
	sessions, err := q.CollabBy(ctx, ids(everyone))
	if err != nil {
		return nil, err
	}
	for _, ig := range sessions {
		guests, r := texts(ig.People), Resource{Igloo, ig.ID.String()}
		out := kept(guests, ig.OwnerID.String(), r)
		for i, g := range guests { // the first of two guests stays (spec §12.19)
			out = append(out, kept(guests[i+1:], g, r)...)
		}
		keep(ig.ID, ig.OwnerID, ig.Name, unique(out))
	}
	for _, id := range slices.Sorted(maps.Keys(igloos)) {
		out = append(out, *igloos[id])
	}
	sources, err := q.SidedDataSources(ctx)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		above, err := s.groups.Above(ctx, src.BarrierSide)
		if err != nil {
			return nil, err
		}
		in := func(refs []Ref) bool {
			return slices.ContainsFunc(refs, func(g Ref) bool { return slices.Contains(above, g.ID) })
		}
		theirs := map[string]bool{"a": in(b.SideA), "b": in(b.SideB)}
		// Neither a crossing nor barriers.exempt opens a source (OtherSide).
		people := slices.DeleteFunc(unique(texts(src.People)), func(p string) bool { return !across(on[p], theirs) })
		if len(people) > 0 {
			out = append(out, Suspension{Resource: Resource{DataSource, src.ID.String()}, Name: src.Name, Owners: texts(src.OwnerUserIds), People: people})
		}
	}
	return out, nil
}

// memberIDs are a group's members, none for a group deleted since.
func (s *Service) memberIDs(ctx context.Context, group string) ([]string, error) {
	members, err := s.groups.Members(ctx, group)
	if _, gone := errors.AsType[*groups.Problem](err); gone {
		return nil, nil
	}
	out := make([]string, len(members))
	for i, m := range members {
		out[i] = m.User.ID
	}
	return out, err
}

func unique(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func texts(in []pgtype.UUID) []string {
	out := make([]string, len(in))
	for i, id := range in {
		out[i] = id.String()
	}
	return out
}

func ids(in []string) []pgtype.UUID {
	out := make([]pgtype.UUID, len(in))
	for i, id := range in {
		_ = out[i].Scan(id) // Iglu's own ids
	}
	return out
}

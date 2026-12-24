package groups

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Link ties a group to a group at a sign-in provider: an Entra security
// group by its object id, or a GitHub team by its numeric id. Whoever holds
// that group is a member while they hold it (spec §5.1).
type Link struct{ Provider, Ref, Name string }

// Member is one person in a group, and every way they are in it.
type Member struct {
	User Ref
	// Direct members were added by hand. ExpiresAt and AddedBy describe that.
	Direct    bool
	ExpiresAt *time.Time
	AddedBy   string
	// Via lists the group's links the person comes through.
	Via []Link
	// Inherited lists the groups below this one the person belongs to.
	Inherited []Ref
}

// maxAtOnce is how many people one call may add, so a pasted list or a CSV
// file cannot grow without bound.
const maxAtOnce = 1000

var errUnknownMember = &Problem{"unknown_member", "One of these people is not a person in Iglu."}

// find loads every group and picks the one with the given id. A custom
// group is asked for when its members or links are to change.
func (s *Service) find(ctx context.Context, id string, custom bool) (map[string]*Group, *Group, pgtype.UUID, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return nil, nil, key, errNoGroup
	}
	all, err := load(ctx, store.New(s.pool))
	if err != nil {
		return nil, nil, key, err
	}
	g, ok := all[key.String()]
	switch {
	case !ok:
		return nil, nil, key, errNoGroup
	case custom && g.Builtin:
		return nil, nil, key, &Problem{"builtin", fmt.Sprintf("%s holds every person already. Its members and links cannot be changed.", g.Name)}
	}
	return all, g, key, nil
}

// AddMembers adds people to a group by hand, all of them or none. expiresAt
// is when their membership ends, nil for never. Someone who is a member
// already gets the new end. actor is the user id of whoever adds them.
func (s *Service) AddMembers(ctx context.Context, group, actor string, users []string, expiresAt *time.Time) error {
	if len(users) == 0 || len(users) > maxAtOnce {
		return &Problem{"invalid", fmt.Sprintf("Add 1 to %d people at a time.", maxAtOnce)}
	}
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return &Problem{"invalid", "A membership must end in the future."}
	}
	_, _, key, err := s.find(ctx, group, true)
	if err != nil {
		return err
	}
	people, ok := ids(users)
	if !ok {
		return errUnknownMember
	}
	q := store.New(s.pool)
	if n, err := q.CountUsersIn(ctx, people); err != nil {
		return fmt.Errorf("groups: %w", err)
	} else if int(n) != len(people) {
		return errUnknownMember
	}
	arg := store.UpsertGroupMembersParams{GroupID: key, Users: people}
	_ = arg.AddedBy.Scan(actor) // left NULL when the actor is not a person
	if expiresAt != nil {
		arg.ExpiresAt = pgtype.Timestamptz{Time: *expiresAt, Valid: true}
	}
	if err := q.UpsertGroupMembers(ctx, arg); err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	return nil
}

// RemoveMember takes away a membership that was added by hand.
func (s *Service) RemoveMember(ctx context.Context, group, user string) error {
	_, _, key, err := s.find(ctx, group, true)
	if err != nil {
		return err
	}
	var person pgtype.UUID
	_ = person.Scan(user) // an id that is none matches no row
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.leaving(ctx, tx, func() error {
			n, err := store.New(tx).DeleteGroupMember(ctx, store.DeleteGroupMemberParams{GroupID: key, UserID: person})
			if err != nil {
				return fmt.Errorf("groups: %w", err)
			}
			if n == 0 {
				return &Problem{"not_direct", "This person was not added to the group by hand. Someone who is a member through a linked group stays until the link is removed."}
			}
			return nil
		})
	})
}

// AddLink links a group to a sign-in provider's group. Linking the same
// one again only replaces its display name.
func (s *Service) AddLink(ctx context.Context, group string, l Link) error {
	name := strings.TrimSpace(l.Name)
	if utf8.RuneCountInString(name) > 200 || strings.ContainsFunc(name, unicode.IsControl) {
		return &Problem{"invalid", "A link's name is at most 200 characters on one line."}
	}
	ref := l.Ref
	switch l.Provider {
	case "microsoft":
		var id pgtype.UUID
		if id.Scan(ref) != nil {
			return &Problem{"invalid", "An Entra group is named by its object ID, such as 3f2c0a9e-6f0b-4c2e-9d1a-5b7e8c9d0a1b."}
		}
		ref = id.String() // one spelling, the one Entra uses
	case "github":
		// A team's slug can be renamed; its id cannot.
		if n, err := strconv.ParseUint(ref, 10, 63); err != nil || n == 0 || strconv.FormatUint(n, 10) != ref {
			return &Problem{"invalid", "A GitHub team is named by its numeric ID."}
		}
	case "oidc":
		// Compared exactly, so nothing is trimmed or folded (extension spec §35.3).
		if ref == "" || utf8.RuneCountInString(ref) > 256 || strings.ContainsFunc(ref, unicode.IsControl) {
			return &Problem{"invalid", "A group of the OpenID Connect provider is named exactly as its tokens name it, in at most 256 characters."}
		}
	default:
		return &Problem{"invalid", "A group can be linked to Microsoft (Entra) groups, GitHub teams and groups of the OpenID Connect provider."}
	}
	_, _, key, err := s.find(ctx, group, true)
	if err != nil {
		return err
	}
	err = store.New(s.pool).UpsertGroupLink(ctx, store.UpsertGroupLinkParams{GroupID: key, Provider: l.Provider, GroupRef: ref, DisplayName: name})
	if err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	return nil
}

// RemoveLink removes a link. The people who were members through it alone
// stop being members at once.
func (s *Service) RemoveLink(ctx context.Context, group, provider, ref string) error {
	_, _, key, err := s.find(ctx, group, true)
	if err != nil {
		return err
	}
	if provider == "microsoft" {
		ref = strings.ToLower(ref) // the one spelling AddLink stores
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return s.leaving(ctx, tx, func() error {
			n, err := store.New(tx).DeleteGroupLink(ctx, store.DeleteGroupLinkParams{GroupID: key, Provider: provider, GroupRef: ref})
			if err != nil {
				return fmt.Errorf("groups: %w", err)
			}
			if n == 0 {
				return &Problem{"not_found", "The group has no such link."}
			}
			return nil
		})
	})
}

// Links lists a group's links, by provider and id.
func (s *Service) Links(ctx context.Context, group string) ([]Link, error) {
	_, _, key, err := s.find(ctx, group, false)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).ListGroupLinks(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	out := make([]Link, 0, len(rows))
	for _, r := range rows {
		out = append(out, Link{Provider: r.Provider, Ref: r.GroupRef, Name: r.DisplayName})
	}
	return out, nil
}

// Members lists the people in a group by name: those added by hand, those
// who come through its links, and those who belong to a group below it.
// A built-in group holds every person, with nothing said about how.
func (s *Service) Members(ctx context.Context, group string) ([]Member, error) {
	all, g, key, err := s.find(ctx, group, false)
	if err != nil {
		return nil, err
	}
	q := store.New(s.pool)
	members := map[string]*Member{}
	member := func(id pgtype.UUID, name string) *Member {
		m, ok := members[id.String()]
		if !ok {
			m = &Member{User: Ref{ID: id.String(), Name: name}, Via: []Link{}, Inherited: []Ref{}}
			members[id.String()] = m
		}
		return m
	}
	if g.Builtin {
		users, err := q.ListUserNames(ctx)
		if err != nil {
			return nil, fmt.Errorf("groups: %w", err)
		}
		for _, u := range users {
			member(u.ID, u.DisplayName)
		}
	} else {
		// The group and every group below it.
		reach := []pgtype.UUID{key}
		seen := map[string]bool{g.ID: true}
		for todo := []string{g.ID}; len(todo) > 0; todo = todo[1:] {
			for _, child := range all[todo[0]].Children {
				if !seen[child.ID] {
					seen[child.ID] = true
					var id pgtype.UUID
					_ = id.Scan(child.ID) // a stored id
					reach = append(reach, id)
					todo = append(todo, child.ID)
				}
			}
		}
		below := func(m *Member, from pgtype.UUID) {
			if ref := (Ref{ID: from.String(), Name: all[from.String()].Name}); !slices.Contains(m.Inherited, ref) {
				m.Inherited = append(m.Inherited, ref)
			}
		}
		direct, err := q.ListDirectMembers(ctx, reach)
		if err != nil {
			return nil, fmt.Errorf("groups: %w", err)
		}
		for _, r := range direct {
			m := member(r.UserID, r.DisplayName)
			if r.GroupID != key {
				below(m, r.GroupID)
				continue
			}
			m.Direct, m.AddedBy = true, r.AddedBy
			if r.ExpiresAt.Valid {
				m.ExpiresAt = &r.ExpiresAt.Time
			}
		}
		linked, err := q.ListLinkedMembers(ctx, reach)
		if err != nil {
			return nil, fmt.Errorf("groups: %w", err)
		}
		for _, r := range linked {
			m := member(r.UserID, r.DisplayName)
			if r.GroupID != key {
				below(m, r.GroupID)
			} else {
				// Once per link: a person has one account at each provider.
				m.Via = append(m.Via, Link{Provider: r.Provider, Ref: r.GroupRef, Name: r.LinkName})
			}
		}
	}
	out := make([]Member, 0, len(members))
	for _, m := range members {
		slices.SortFunc(m.Via, func(a, b Link) int { return strings.Compare(a.Provider+a.Ref, b.Provider+b.Ref) })
		slices.SortFunc(m.Inherited, func(a, b Ref) int { return strings.Compare(a.Name, b.Name) })
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Member) int {
		if c := strings.Compare(strings.ToLower(a.User.Name), strings.ToLower(b.User.Name)); c != 0 {
			return c
		}
		return strings.Compare(a.User.ID, b.User.ID)
	})
	return out, nil
}

// Of lists every group a person counts as a member of: the built-in ones,
// those they belong to themselves, and every group above those (spec §5.3,
// step 1). The built-in groups come first, then by name.
func (s *Service) Of(ctx context.Context, user string) ([]Ref, error) {
	var person pgtype.UUID
	if person.Scan(user) != nil {
		return nil, errUnknownMember
	}
	q := store.New(s.pool)
	if n, err := q.CountUsersIn(ctx, []pgtype.UUID{person}); err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	} else if n == 0 {
		return nil, errUnknownMember
	}
	all, err := load(ctx, q)
	if err != nil {
		return nil, err
	}
	held, err := q.GroupsHeldBy(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	in := map[string]bool{}
	var todo []string
	for _, id := range held {
		todo = append(todo, id.String())
	}
	for ; len(todo) > 0; todo = todo[1:] {
		g, ok := all[todo[0]]
		if !ok || in[g.ID] { // a group made between the two reads is left for next time
			continue
		}
		in[g.ID] = true
		for _, parent := range g.Parents {
			todo = append(todo, parent.ID)
		}
	}
	var groups []Group
	for _, g := range all {
		if g.Builtin || in[g.ID] {
			groups = append(groups, *g)
		}
	}
	slices.SortFunc(groups, inOrder)
	out := make([]Ref, 0, len(groups))
	for _, g := range groups {
		out = append(out, Ref{ID: g.ID, Name: g.Name})
	}
	return out, nil
}

// Above lists a group and every group above it: the groups a person added to
// it counts as a member of. A group that does not exist gives none.
func (s *Service) Above(ctx context.Context, group string) ([]string, error) {
	all, err := load(ctx, store.New(s.pool))
	if err != nil {
		return nil, err
	}
	var out []string
	seen := map[string]bool{}
	for todo := []string{group}; len(todo) > 0; todo = todo[1:] {
		g, ok := all[todo[0]]
		if !ok || seen[g.ID] {
			continue
		}
		seen[g.ID] = true
		out = append(out, g.ID)
		for _, parent := range g.Parents {
			todo = append(todo, parent.ID)
		}
	}
	return out, nil
}

// MemberCounts is how many people Members lists for each group made by
// hand, from one read of every membership.
func (s *Service) MemberCounts(ctx context.Context) (map[string]int, error) {
	q := store.New(s.pool)
	all, err := load(ctx, q)
	if err != nil {
		return nil, err
	}
	var keys []pgtype.UUID
	for id, g := range all {
		var key pgtype.UUID
		if _ = key.Scan(id); !g.Builtin {
			keys = append(keys, key)
		}
	}
	direct, err := q.ListDirectMembers(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	linked, err := q.ListLinkedMembers(ctx, keys)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	own := map[string][]string{}
	for _, m := range direct {
		own[m.GroupID.String()] = append(own[m.GroupID.String()], m.UserID.String())
	}
	for _, m := range linked {
		own[m.GroupID.String()] = append(own[m.GroupID.String()], m.UserID.String())
	}
	out := map[string]int{}
	for id, g := range all {
		if g.Builtin {
			continue
		}
		// The group and every group below it, as in Members.
		people, seen := map[string]bool{}, map[string]bool{id: true}
		for todo := []string{id}; len(todo) > 0; todo = todo[1:] {
			for _, user := range own[todo[0]] {
				people[user] = true
			}
			for _, child := range all[todo[0]].Children {
				if !seen[child.ID] {
					seen[child.ID] = true
					todo = append(todo, child.ID)
				}
			}
		}
		out[id] = len(people)
	}
	return out, nil
}

// HoldersOf lists who holds a sign-in provider's group, by id: who a link to
// it would make members.
func (s *Service) HoldersOf(ctx context.Context, provider, ref string) ([]string, error) {
	ids, err := store.New(s.pool).HoldersOfExternalGroup(ctx, store.HoldersOfExternalGroupParams{Provider: provider, GroupID: ref})
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out, nil
}

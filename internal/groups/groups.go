// Package groups keeps Iglu's own groups: who owns them and how they nest
// (spec §5.1). Policies and role assignments made to a group reach its
// members and the members of every group below it.
package groups

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// MaxDepth is the longest chain of groups nesting may form (spec §5.1).
const MaxDepth = 5

// Group is one group as it is stored.
type Group struct {
	ID          string
	Name        string
	Description string
	CostCentre  string
	// Builtin groups ship with Iglu and cannot be changed or deleted.
	Builtin bool
	// Version goes up with every change.
	Version    int
	Owners     []Ref
	Parents    []Ref
	Children   []Ref
	Onboarding Onboarding
}

// Onboarding is how a group shapes its new members' first day (spec §4.2,
// §29.1).
type Onboarding struct {
	// DefaultPersona is developer, analyst or other; empty asks the person.
	DefaultPersona string
	WelcomeMessage string
	// Tutorials are the ids of tutorials pinned for members.
	Tutorials     []string
	TourMandatory bool
}

// Ref names a group or a person.
type Ref struct{ ID, Name string }

// Draft is a group as someone wants it to be. Owners are user ids and
// Parents are group ids.
type Draft struct {
	Name, Description, CostCentre string
	Owners, Parents               []string
	Onboarding                    Onboarding
}

// Problem is a refusal the caller can show: a code for programs and a
// sentence for people.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "groups: " + p.Code + ": " + p.Message }

// Service reads and changes groups.
type Service struct {
	pool *store.DB
	// KeepAdmins, when set, runs a change that can take people out of a
	// group, and refuses it when it leaves too few admins (spec §4.1).
	KeepAdmins func(ctx context.Context, tx pgx.Tx, change func() error) error
}

// leaving runs a change that can take people out of a group.
func (s *Service) leaving(ctx context.Context, tx pgx.Tx, change func() error) error {
	if s.KeepAdmins == nil {
		return change()
	}
	return s.KeepAdmins(ctx, tx, change)
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

// Everyone is the built-in group that holds every person (spec §5.1).
const Everyone = "Everyone"

// lock makes group changes, and servers starting together, go one after the
// other, so each check sees the groups it will join. The number is arbitrary
// and only has to be Iglu's own.
const lock = 0x1961_0002

// Sync writes the built-in groups to the database. A custom group that has
// a built-in group's name is refused.
func Sync(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("groups: sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lock); err != nil {
		return fmt.Errorf("groups: sync: %w", err)
	}
	_, err = store.New(tx).UpsertBuiltinGroup(ctx, store.UpsertBuiltinGroupParams{
		Name:        Everyone,
		Description: "Every person who can sign in to Iglu.",
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("groups: a custom group is named %q, which is the name of a built-in group; rename it", Everyone)
	}
	if err != nil {
		return fmt.Errorf("groups: sync: %w", err)
	}
	return tx.Commit(ctx)
}

// load reads every group, by id, with its owners, parents and children
// sorted by name. A group made between the reads is left for next time.
func load(ctx context.Context, q *store.Queries) (map[string]*Group, error) {
	rows, err := q.ListGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	all := make(map[string]*Group, len(rows))
	for _, r := range rows {
		all[r.ID.String()] = &Group{
			ID: r.ID.String(), Name: r.Name, Description: r.Description, CostCentre: r.CostCentre,
			Builtin: r.IsBuiltin, Version: int(r.Version),
			Owners: []Ref{}, Parents: []Ref{}, Children: []Ref{},
			Onboarding: Onboarding{DefaultPersona: r.DefaultPersona.String, WelcomeMessage: r.WelcomeMessage,
				Tutorials: r.OnboardingTutorials, TourMandatory: r.TourMandatory},
		}
	}
	owners, err := q.ListGroupOwners(ctx)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	for _, o := range owners {
		if g := all[o.GroupID.String()]; g != nil {
			g.Owners = append(g.Owners, Ref{ID: o.UserID.String(), Name: o.DisplayName})
		}
	}
	links, err := q.ListGroupParents(ctx)
	if err != nil {
		return nil, fmt.Errorf("groups: %w", err)
	}
	for _, l := range links {
		child, parent := all[l.GroupID.String()], all[l.ParentGroupID.String()]
		if child == nil || parent == nil {
			continue
		}
		child.Parents = append(child.Parents, Ref{ID: parent.ID, Name: parent.Name})
		parent.Children = append(parent.Children, Ref{ID: child.ID, Name: child.Name})
	}
	byName := func(a, b Ref) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID)) }
	for _, g := range all {
		slices.SortFunc(g.Owners, byName)
		slices.SortFunc(g.Parents, byName)
		slices.SortFunc(g.Children, byName)
	}
	return all, nil
}

// List returns every group: the built-in ones first, then by name.
func (s *Service) List(ctx context.Context) ([]Group, error) {
	all, err := load(ctx, store.New(s.pool))
	if err != nil {
		return nil, err
	}
	out := make([]Group, 0, len(all))
	for _, g := range all {
		out = append(out, *g)
	}
	slices.SortFunc(out, inOrder)
	return out, nil
}

// inOrder puts the built-in groups first, then goes by name whatever the case.
func inOrder(a, b Group) int {
	if a.Builtin != b.Builtin {
		if a.Builtin {
			return -1
		}
		return 1
	}
	return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

var (
	errNoGroup = &Problem{"not_found", "There is no group with that id."}
	errBuiltin = &Problem{"builtin", "Built-in groups cannot be changed or deleted."}
)

// Get returns one group.
func (s *Service) Get(ctx context.Context, id string) (Group, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Group{}, errNoGroup
	}
	all, err := load(ctx, store.New(s.pool))
	if err != nil {
		return Group{}, err
	}
	g, ok := all[key.String()]
	if !ok {
		return Group{}, errNoGroup
	}
	return *g, nil
}

// Create stores a new group.
func (s *Service) Create(ctx context.Context, d Draft) (Group, error) {
	return s.save(ctx, "", 0, d)
}

// Change replaces what a custom group is with d. version is the one the
// caller read, so a change made in between is not written over.
func (s *Service) Change(ctx context.Context, id string, version int, d Draft) (Group, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Group{}, errNoGroup
	}
	return s.save(ctx, key.String(), version, d)
}

// save checks d against the groups it will join and stores it: as a new
// group when id is empty, otherwise over the group with that id.
func (s *Service) save(ctx context.Context, id string, version int, d Draft) (Group, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Group{}, fmt.Errorf("groups: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lock); err != nil {
		return Group{}, fmt.Errorf("groups: %w", err)
	}
	q := store.New(tx)
	all, err := load(ctx, q)
	if err != nil {
		return Group{}, err
	}
	if id != "" {
		switch now, ok := all[id]; {
		case !ok:
			return Group{}, errNoGroup
		case now.Builtin:
			return Group{}, errBuiltin
		case now.Version != version:
			return Group{}, &Problem{"conflict", "Someone else changed this group. Reload it and make your change again."}
		}
	}

	name := strings.TrimSpace(d.Name)
	description, costCentre := strings.TrimSpace(d.Description), strings.TrimSpace(d.CostCentre)
	switch {
	case name == "" || utf8.RuneCountInString(name) > 80 || strings.ContainsFunc(name, unicode.IsControl):
		return Group{}, &Problem{"invalid", "A group's name is 1 to 80 characters on one line."}
	case utf8.RuneCountInString(description) > 500:
		return Group{}, &Problem{"invalid", "A group's description is at most 500 characters."}
	case utf8.RuneCountInString(costCentre) > 64 || strings.ContainsFunc(costCentre, unicode.IsControl):
		return Group{}, &Problem{"invalid", "A cost centre is at most 64 characters on one line."}
	}
	if err := onboarding(&d.Onboarding); err != nil {
		return Group{}, err
	}
	taken := &Problem{"name_taken", fmt.Sprintf("There is already a group named %q.", name)}
	for _, g := range all {
		if g.ID != id && strings.EqualFold(g.Name, name) {
			return Group{}, taken
		}
	}

	owners, ok := ids(d.Owners)
	if !ok {
		return Group{}, errUnknownOwner
	}
	if len(owners) == 0 {
		return Group{}, &Problem{"no_owner", "A group needs at least one owner."}
	}
	if n, err := q.CountUsersIn(ctx, owners); err != nil {
		return Group{}, fmt.Errorf("groups: %w", err)
	} else if int(n) != len(owners) {
		return Group{}, errUnknownOwner
	}

	parents, ok := ids(d.Parents)
	if !ok {
		return Group{}, errUnknownParent
	}
	for _, p := range parents {
		switch parent, ok := all[p.String()]; {
		case p.String() == id:
			return Group{}, &Problem{"cycle", "A group cannot be its own parent."}
		case !ok:
			return Group{}, errUnknownParent
		case parent.Builtin:
			return Group{}, &Problem{"builtin_parent", fmt.Sprintf("%s already holds every person, so a group cannot be nested under it.", parent.Name)}
		}
	}

	var key pgtype.UUID
	if id == "" {
		o := d.Onboarding
		key, err = q.CreateGroup(ctx, store.CreateGroupParams{Name: name, Description: description, CostCentre: costCentre,
			DefaultPersona: pgtype.Text{String: o.DefaultPersona, Valid: o.DefaultPersona != ""}, WelcomeMessage: o.WelcomeMessage,
			OnboardingTutorials: o.Tutorials, TourMandatory: o.TourMandatory})
	} else {
		_ = key.Scan(id) // a stored id
		o := d.Onboarding
		err = q.UpdateGroup(ctx, store.UpdateGroupParams{ID: key, Name: name, Description: description, CostCentre: costCentre,
			DefaultPersona: pgtype.Text{String: o.DefaultPersona, Valid: o.DefaultPersona != ""}, WelcomeMessage: o.WelcomeMessage,
			OnboardingTutorials: o.Tutorials, TourMandatory: o.TourMandatory})
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" { // the database folds case its own way
		return Group{}, taken
	}
	if err != nil {
		return Group{}, fmt.Errorf("groups: %w", err)
	}
	err = s.leaving(ctx, tx, func() error {
		for _, step := range []func() error{
			func() error { return q.DeleteGroupOwners(ctx, key) },
			func() error { return q.AddGroupOwners(ctx, store.AddGroupOwnersParams{GroupID: key, Users: owners}) },
			func() error { return q.DeleteGroupParents(ctx, key) },
			func() error {
				return q.AddGroupParents(ctx, store.AddGroupParentsParams{GroupID: key, Parents: parents})
			},
		} {
			if err := step(); err != nil {
				return fmt.Errorf("groups: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return Group{}, err
	}

	// The nesting is judged as stored, so the check and the answer cannot differ.
	all, err = load(ctx, q)
	if err != nil {
		return Group{}, err
	}
	if err := nesting(all, key.String()); err != nil {
		return Group{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Group{}, fmt.Errorf("groups: %w", err)
	}
	return *all[key.String()], nil
}

// tutorialID is the form of a tutorial's id in the learning catalogue.
var tutorialID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// onboarding checks o and tidies it in place.
// shortcut: pinned tutorials are checked by form, not against the learning
// catalogue; unknown ids show as skipped once the path is built (issue #307).
func onboarding(o *Onboarding) error {
	o.WelcomeMessage = strings.TrimSpace(o.WelcomeMessage)
	switch o.DefaultPersona {
	case "", "developer", "analyst", "other":
	default:
		return &Problem{"invalid", "The default persona is developer, analyst or other."}
	}
	if utf8.RuneCountInString(o.WelcomeMessage) > 1000 {
		return &Problem{"invalid", "A welcome message is at most 1000 characters."}
	}
	tutorials := []string{}
	for _, t := range o.Tutorials {
		if len(t) > 64 || !tutorialID.MatchString(t) {
			return &Problem{"invalid", fmt.Sprintf("%q is not a tutorial id.", t)}
		}
		if !slices.Contains(tutorials, t) {
			tutorials = append(tutorials, t)
		}
	}
	if len(tutorials) > 20 {
		return &Problem{"invalid", "Pin at most 20 tutorials."}
	}
	o.Tutorials = tutorials
	return nil
}

var (
	errUnknownOwner  = &Problem{"unknown_owner", "One of the owners is not a person in Iglu."}
	errUnknownParent = &Problem{"unknown_parent", "One of the parent groups does not exist."}
)

// ids parses raw as distinct uuids, and reports whether all of them are.
func ids(raw []string) ([]pgtype.UUID, bool) {
	out := []pgtype.UUID{}
	for _, r := range raw {
		var id pgtype.UUID
		if id.Scan(r) != nil {
			return nil, false
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, true
}

// nesting refuses a cycle through the group at id, which it names, and any
// chain of more than MaxDepth groups that passes through it.
func nesting(all map[string]*Group, id string) error {
	var up func(at string, path []string) (int, error)
	up = func(at string, path []string) (int, error) {
		if i := slices.Index(path, at); i >= 0 {
			var loop []string
			for _, k := range append(path[i:], at) {
				loop = append(loop, all[k].Name)
			}
			return 0, &Problem{"cycle", "Nesting would form a loop: " + strings.Join(loop, " → ") + "."}
		}
		deepest := 0
		for _, parent := range all[at].Parents {
			d, err := up(parent.ID, append(path, at))
			if err != nil {
				return 0, err
			}
			deepest = max(deepest, d)
		}
		return deepest + 1, nil
	}
	above, err := up(id, nil)
	if err != nil {
		return err
	}
	// No cycle passes through id, so the groups below it form no cycle either.
	var down func(at string) int
	down = func(at string) int {
		deepest := 0
		for _, child := range all[at].Children {
			deepest = max(deepest, down(child.ID))
		}
		return deepest + 1
	}
	if above+down(id)-1 > MaxDepth {
		return &Problem{"too_deep", fmt.Sprintf("Groups nest at most %d deep, and this would make a longer chain.", MaxDepth)}
	}
	return nil
}

// Delete removes a custom group that has no groups nested under it.
func (s *Service) Delete(ctx context.Context, id string) error {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return errNoGroup
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lock); err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	q := store.New(tx)
	all, err := load(ctx, q)
	if err != nil {
		return err
	}
	switch g, ok := all[key.String()]; {
	case !ok:
		return errNoGroup
	case g.Builtin:
		return errBuiltin
	case len(g.Children) > 0:
		return &Problem{"has_children", fmt.Sprintf("%s has groups nested under it. Move or delete them first.", g.Name)}
	}
	// An assignment names its group by id without a foreign key, so nothing
	// else would clear it.
	if n, err := q.CountRolesGivenToGroup(ctx, key); err != nil {
		return fmt.Errorf("groups: %w", err)
	} else if n > 0 {
		return &Problem{"has_roles", fmt.Sprintf("%s holds a role. Take its roles away first.", all[key.String()].Name)}
	}
	// Nor does a data source's barrier side, and a source without its side is
	// open to both sides of the barrier (§5.9).
	if n, err := q.CountDataSourcesSidedWithGroup(ctx, key); err != nil {
		return fmt.Errorf("groups: %w", err)
	} else if n > 0 {
		return &Problem{"is_side", fmt.Sprintf("%s is the barrier side of a data source. Give that source another side first.", all[key.String()].Name)}
	}
	// Nor does an anomaly rule, and one without its groups is about everyone.
	if rules, err := q.RulesNamingGroup(ctx, key); err != nil {
		return fmt.Errorf("groups: %w", err)
	} else if len(rules) > 0 {
		return &Problem{"in_rule", fmt.Sprintf("The anomaly rule %s names %s. Take it out of the rule first.", rules[0], all[key.String()].Name)}
	}
	err = s.leaving(ctx, tx, func() error { return q.DeleteGroup(ctx, key) }) // members inherit its parents' roles
	if err != nil {
		// A barrier's side names the group with a restricting foreign key (§5.9).
		if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.ConstraintName == "barrier_sides_group_id_fkey" {
			return &Problem{"in_barrier", fmt.Sprintf("%s is on a side of an information barrier. Take it out of the barrier first.", all[key.String()].Name)}
		}
		return fmt.Errorf("groups: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("groups: %w", err)
	}
	return nil
}

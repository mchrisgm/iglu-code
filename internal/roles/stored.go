package roles

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// syncLock is the advisory lock that makes servers starting together sync
// one after the other. The number is arbitrary and only has to be Iglu's own.
const syncLock = 0x1961_0001

// Sync writes the built-in roles to the database, so that stored roles can
// inherit from them and they can be assigned. Code is the truth for them:
// a built-in role that was changed in the database is put back. Custom roles
// are left alone, and one that has a built-in role's name is refused.
func Sync(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("roles: sync: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return fmt.Errorf("roles: sync: %w", err)
	}
	q := store.New(tx)
	builtin := BuiltIn()
	ids := map[string]pgtype.UUID{}
	for _, name := range builtinOrder {
		r := builtin[name]
		own, err := json.Marshal(r.Permissions)
		if err != nil {
			return fmt.Errorf("roles: sync: %w", err)
		}
		id, err := q.UpsertBuiltinRole(ctx, store.UpsertBuiltinRoleParams{Name: r.Name, Description: r.Description, PermissionsJson: own})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("roles: a custom role is named %q, which is the name of a built-in role; rename it", r.Name)
		}
		if err != nil {
			return fmt.Errorf("roles: sync %s: %w", r.Name, err)
		}
		ids[name] = id
	}
	for _, name := range builtinOrder {
		if err := q.DeleteRoleParents(ctx, ids[name]); err != nil {
			return fmt.Errorf("roles: sync %s: %w", name, err)
		}
		parents := make([]pgtype.UUID, 0, len(builtin[name].Parents))
		for _, parent := range builtin[name].Parents {
			parents = append(parents, ids[parent])
		}
		if err := q.AddRoleParents(ctx, store.AddRoleParentsParams{RoleID: ids[name], ParentIds: parents}); err != nil {
			return fmt.Errorf("roles: sync %s: %w", name, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("roles: sync: %w", err)
	}
	return nil
}

// Load reads every stored role, keyed by id.
func Load(ctx context.Context, q *store.Queries) (Set, error) {
	rows, err := q.ListRoles(ctx)
	if err != nil {
		return nil, fmt.Errorf("roles: load: %w", err)
	}
	set := Set{}
	for _, row := range rows {
		r := Role{Name: row.Name, Description: row.Description, Builtin: row.IsBuiltin, Version: int(row.Version)}
		if err := json.Unmarshal(row.PermissionsJson, &r.Permissions); err != nil {
			return nil, fmt.Errorf("roles: load %q: %w", row.Name, err)
		}
		set[row.ID.String()] = r
	}
	edges, err := q.ListRoleParents(ctx)
	if err != nil {
		return nil, fmt.Errorf("roles: load: %w", err)
	}
	for _, e := range edges {
		r, ok := set[e.RoleID.String()]
		if !ok {
			continue // created between the two reads; the next load has it whole
		}
		r.Parents = append(r.Parents, e.ParentRoleID.String())
		set[e.RoleID.String()] = r
	}
	return set, nil
}

// Listed is a stored role as an admin reads it: what it gives, and where
// each permission comes from.
type Listed struct {
	ID   string
	Role Role
	// Parents are the roles it inherits from directly, by name.
	Parents []Ref
	// Effective is everything the role gives, by permission.
	Effective []Held
}

// Ref names a role.
type Ref struct{ ID, Name string }

// Held is one permission a role gives. From names the roles that hold it as
// their own: the role itself, or roles it inherits from.
type Held struct {
	Permission Permission
	From       []string
}

// Roles lists every stored role: the built-in ones in the order of the
// spec's tree, then custom roles by name.
func (s *Service) Roles(ctx context.Context) ([]Listed, error) {
	set, err := Load(ctx, store.New(s.pool))
	if err != nil {
		return nil, err
	}
	out := make([]Listed, 0, len(set))
	for id, r := range set {
		l := Listed{ID: id, Role: r, Parents: []Ref{}, Effective: []Held{}}
		slices.Sort(l.Role.Permissions)
		for _, parent := range r.Parents {
			l.Parents = append(l.Parents, Ref{ID: parent, Name: set[parent].Name})
		}
		slices.SortFunc(l.Parents, func(a, b Ref) int { return strings.Compare(a.Name, b.Name) })
		for permission, from := range set.Effective(id) {
			l.Effective = append(l.Effective, Held{Permission: permission, From: from})
		}
		slices.SortFunc(l.Effective, func(a, b Held) int { return strings.Compare(string(a.Permission), string(b.Permission)) })
		out = append(out, l)
	}
	// place puts built-in roles first, in tree order.
	place := func(l Listed) int {
		if i := slices.Index(builtinOrder, l.Role.Name); l.Role.Builtin && i >= 0 {
			return i
		}
		return len(builtinOrder)
	}
	slices.SortFunc(out, func(a, b Listed) int {
		return cmp.Or(cmp.Compare(place(a), place(b)), strings.Compare(a.Role.Name, b.Role.Name))
	})
	return out, nil
}

// Draft is a custom role as someone wants it to be.
type Draft struct {
	Name        string
	Description string
	Permissions []Permission
	// Parents are the ids of the roles it inherits from.
	Parents []string
}

// Problem is a refusal the person can act on. Message is for showing. Code is
// "invalid" (the role breaks a rule), "conflict" (the name is taken),
// "escalation" (it would give what the person does not hold), "not_found",
// "builtin" (built-in roles do not change), "stale" (someone else changed
// the role first) or "in_use" (it cannot be deleted yet).
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "roles: " + p.Code + ": " + p.Message }

// Create stores a custom role on behalf of someone who holds actor.
func (s *Service) Create(ctx context.Context, actor Permissions, d Draft) (Listed, error) {
	return s.save(ctx, actor, "", func(Role) (Draft, error) { return d, nil })
}

// Change is what to replace in a custom role; nil keeps what is there.
// Version is the version the person was looking at.
type Change struct {
	Version     int
	Name        *string
	Description *string
	Permissions *[]Permission
	Parents     *[]string
}

// Change replaces parts of a custom role on behalf of someone who holds actor.
func (s *Service) Change(ctx context.Context, actor Permissions, id string, c Change) (Listed, error) {
	return s.save(ctx, actor, id, func(now Role) (Draft, error) {
		if c.Version != now.Version {
			return Draft{}, &Problem{"stale", "This role was changed after you opened it. Load it again and repeat your change."}
		}
		d := Draft{Name: now.Name, Description: now.Description, Permissions: now.Permissions, Parents: now.Parents}
		if c.Name != nil {
			d.Name = *c.Name
		}
		if c.Description != nil {
			d.Description = *c.Description
		}
		if c.Permissions != nil {
			d.Permissions = *c.Permissions
		}
		if c.Parents != nil {
			d.Parents = *c.Parents
		}
		return d, nil
	})
}

var (
	errNoRole  = &Problem{"not_found", "There is no role with that id."}
	errBuiltin = &Problem{"builtin", "Built-in roles cannot be changed or deleted. Make a custom role that inherits from it."}
)

// custom opens a transaction that holds the role lock, so the checks of a
// role change see the roles it will join, and loads every role. With an id
// it also finds that role and refuses unless it is a custom one. The caller
// rolls the transaction back.
func (s *Service) custom(ctx context.Context, id string) (pgx.Tx, Set, pgtype.UUID, error) {
	var key pgtype.UUID
	if id != "" && key.Scan(id) != nil {
		return nil, nil, key, errNoRole
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, key, fmt.Errorf("roles: %w", err)
	}
	set, err := func() (Set, error) {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
			return nil, fmt.Errorf("roles: %w", err)
		}
		set, err := Load(ctx, store.New(tx))
		if err != nil || id == "" {
			return set, err
		}
		switch now, ok := set[key.String()]; {
		case !ok:
			return nil, errNoRole
		case now.Builtin:
			return nil, errBuiltin
		}
		return set, nil
	}()
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, nil, key, err
	}
	return tx, set, key, nil
}

// save checks a custom role and stores it: as a new role when id is empty,
// otherwise over the role with that id. draft says what it should become,
// given what it is now.
func (s *Service) save(ctx context.Context, actor Permissions, id string, draft func(now Role) (Draft, error)) (Listed, error) {
	tx, set, key, err := s.custom(ctx, id)
	if err != nil {
		return Listed{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	d, err := draft(set[key.String()])
	if err != nil {
		return Listed{}, err
	}

	d.Name = strings.TrimSpace(d.Name)
	own, parentIDs, err := set.put(key.String(), d)
	if err != nil {
		return Listed{}, err
	}
	at := key.String()
	// Nobody can give what they do not hold (spec §4.1, anti-escalation). A
	// role has no scope of its own, so holding means holding globally.
	var missing []string
	for permission := range set.Effective(at) {
		if !actor.Authorize(permission, Resource{}).Allowed {
			missing = append(missing, string(permission))
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return Listed{}, &Problem{"escalation", "Denied: a role can give only what you hold yourself for the whole organisation. You do not hold: " + strings.Join(missing, ", ") + "."}
	}

	permissions, err := json.Marshal(own)
	if err != nil {
		return Listed{}, fmt.Errorf("roles: save: %w", err)
	}
	q := store.New(tx)
	if id == "" {
		key, err = q.CreateRole(ctx, store.CreateRoleParams{Name: d.Name, Description: d.Description, PermissionsJson: permissions})
	} else {
		err = q.UpdateRole(ctx, store.UpdateRoleParams{ID: key, Name: d.Name, Description: d.Description, PermissionsJson: permissions})
		if err == nil {
			err = q.DeleteRoleParents(ctx, key)
		}
	}
	if err == nil {
		err = q.AddRoleParents(ctx, store.AddRoleParentsParams{RoleID: key, ParentIds: parentIDs})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return Listed{}, fmt.Errorf("roles: save: %w", err)
	}
	listed, err := s.Roles(ctx)
	if err != nil {
		return Listed{}, err
	}
	for _, l := range listed {
		if l.ID == key.String() {
			return l, nil
		}
	}
	return Listed{}, errors.New("roles: save: the role is gone") // deleted in the same instant
}

// put checks a custom role as d wants it and puts it in the set at the key
// at, which is the empty string for a new role (no stored role has it). It
// returns the role's own permissions, tidied, and its parents' ids.
func (set Set) put(at string, d Draft) ([]Permission, []pgtype.UUID, error) {
	invalid := func(message string) error { return &Problem{"invalid", message} }
	switch {
	case !roleName.MatchString(d.Name):
		return nil, nil, invalid("A role's name is 2 to 63 lower-case letters, digits and underscores, and starts with a letter.")
	case utf8.RuneCountInString(d.Description) > 500:
		return nil, nil, invalid("A role's description is at most 500 characters.")
	}
	// Never nil: the column holds a JSON array, and nil would store null.
	own := slices.Compact(append([]Permission{}, slices.Sorted(slices.Values(d.Permissions))...))
	for _, p := range own {
		if _, ok := Lookup(p); !ok {
			return nil, nil, invalid(fmt.Sprintf("There is no permission %q.", p))
		}
	}
	var parents []string
	var parentIDs []pgtype.UUID
	for _, parent := range slices.Compact(slices.Sorted(slices.Values(d.Parents))) {
		var parentID pgtype.UUID
		if parentID.Scan(parent) != nil {
			return nil, nil, invalid("A role can only inherit from a role that exists.")
		}
		if _, ok := set[parentID.String()]; !ok {
			return nil, nil, invalid("A role can only inherit from a role that exists.")
		}
		parents, parentIDs = append(parents, parentID.String()), append(parentIDs, parentID)
	}
	for other, r := range set {
		if r.Name == d.Name && other != at {
			return nil, nil, &Problem{"conflict", fmt.Sprintf("A role named %q already exists.", d.Name)}
		}
	}
	set[at] = Role{Name: d.Name, Permissions: own, Parents: parents}
	if err := set.Validate(); err != nil {
		return nil, nil, invalid(strings.TrimPrefix(err.Error(), "roles: ") + ".")
	}
	return own, parentIDs, nil
}

// Delete removes a custom role that nothing uses: no role inherits from it
// and nobody is assigned it.
func (s *Service) Delete(ctx context.Context, id string) error {
	tx, set, key, err := s.custom(ctx, id)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	var children []string
	for _, r := range set {
		if slices.Contains(r.Parents, key.String()) {
			children = append(children, r.Name)
		}
	}
	if len(children) > 0 {
		slices.Sort(children)
		return &Problem{"in_use", "Other roles inherit from this one: " + strings.Join(children, ", ") + ". Change them first."}
	}
	q := store.New(tx)
	assignments, err := q.CountRoleAssignments(ctx, key)
	if err != nil {
		return fmt.Errorf("roles: delete: %w", err)
	}
	if assignments == 1 {
		return &Problem{"in_use", "This role has 1 assignment. Remove it first."}
	}
	if assignments > 0 {
		return &Problem{"in_use", fmt.Sprintf("This role has %d assignments. Remove them first.", assignments)}
	}
	if err = q.DeleteRole(ctx, key); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("roles: delete: %w", err)
	}
	return nil
}

var roleName = regexp.MustCompile(`^[a-z][a-z0-9_]{1,62}$`)

// GroupName is the name of the group of a Grant, empty when none is known.
func (s *Service) GroupName(ctx context.Context, principalType, id string) (string, error) {
	name, err := store.New(s.pool).PrincipalGroupName(ctx, store.PrincipalGroupNameParams{Kind: principalType, ID: id})
	if err != nil {
		return "", fmt.Errorf("roles: group name: %w", err)
	}
	return name, nil
}

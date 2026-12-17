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

// Draft is a custom role someone wants to create.
type Draft struct {
	Name        string
	Description string
	Permissions []Permission
	// Parents are the ids of the roles it inherits from.
	Parents []string
}

// Problem is a refusal the person can act on. Code is "invalid" (the draft
// breaks a rule), "conflict" (the name is taken) or "escalation" (it would
// give what the person does not hold). Message is for showing.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "roles: " + p.Code + ": " + p.Message }

// Create stores a custom role on behalf of someone who holds actor.
func (s *Service) Create(ctx context.Context, actor Permissions, d Draft) (Listed, error) {
	invalid := func(message string) (Listed, error) { return Listed{}, &Problem{"invalid", message} }
	d.Name = strings.TrimSpace(d.Name)
	switch {
	case !roleName.MatchString(d.Name):
		return invalid("A role's name is 2 to 63 lower-case letters, digits and underscores, and starts with a letter.")
	case utf8.RuneCountInString(d.Description) > 500:
		return invalid("A role's description is at most 500 characters.")
	}
	// Never nil: the column holds a JSON array, and nil would store null.
	own := slices.Compact(append([]Permission{}, slices.Sorted(slices.Values(d.Permissions))...))
	for _, p := range own {
		if _, ok := Lookup(p); !ok {
			return invalid(fmt.Sprintf("There is no permission %q.", p))
		}
	}
	var parents []string
	var parentIDs []pgtype.UUID
	for _, parent := range slices.Compact(slices.Sorted(slices.Values(d.Parents))) {
		var id pgtype.UUID
		if err := id.Scan(parent); err != nil {
			return invalid("A role can only inherit from a role that exists.")
		}
		parents, parentIDs = append(parents, id.String()), append(parentIDs, id)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Listed{}, fmt.Errorf("roles: create: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	// One role change at a time, so the checks below see what they will join.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return Listed{}, fmt.Errorf("roles: create: %w", err)
	}
	q := store.New(tx)
	set, err := Load(ctx, q)
	if err != nil {
		return Listed{}, err
	}
	for _, r := range set {
		if r.Name == d.Name {
			return Listed{}, &Problem{"conflict", fmt.Sprintf("A role named %q already exists.", d.Name)}
		}
	}
	for _, parent := range parents {
		if _, ok := set[parent]; !ok {
			return invalid("A role can only inherit from a role that exists.")
		}
	}
	const draft = "" // no stored role has this key
	set[draft] = Role{Name: d.Name, Permissions: own, Parents: parents}
	if err := set.Validate(); err != nil {
		return invalid(strings.TrimPrefix(err.Error(), "roles: ") + ".")
	}
	// Nobody can give what they do not hold (spec §4.1, anti-escalation). A
	// role has no scope of its own, so holding means holding globally.
	var missing []string
	for permission := range set.Effective(draft) {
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
		return Listed{}, fmt.Errorf("roles: create: %w", err)
	}
	id, err := q.CreateRole(ctx, store.CreateRoleParams{Name: d.Name, Description: d.Description, PermissionsJson: permissions})
	if err == nil {
		err = q.AddRoleParents(ctx, store.AddRoleParentsParams{RoleID: id, ParentIds: parentIDs})
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return Listed{}, fmt.Errorf("roles: create: %w", err)
	}
	listed, err := s.Roles(ctx)
	if err != nil {
		return Listed{}, err
	}
	for _, l := range listed {
		if l.ID == id.String() {
			return l, nil
		}
	}
	return Listed{}, errors.New("roles: create: the new role is gone") // deleted in the same instant
}

var roleName = regexp.MustCompile(`^[a-z][a-z0-9_]{1,62}$`)

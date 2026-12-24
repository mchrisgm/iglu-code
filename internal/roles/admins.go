package roles

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Admin is a person who holds a role, as the admin directory lists them
// (spec §4.1).
type Admin struct {
	UserID string
	Name   string
	// Login is the sign-in name of their company account.
	Login string
	// Providers are the providers of their active accounts.
	Providers []string
	Roles     []AdminRole
}

// AdminRole is one way a person holds a role.
type AdminRole struct {
	// AssignmentID is empty for the emergency admin list.
	AssignmentID string
	RoleID       string
	RoleName     string
	// Inherits names the roles this one inherits from, however far up.
	Inherits      []string
	PrincipalType string
	PrincipalID   string
	Scope         Scope
	ExpiresAt     *time.Time
	// Eligible roles count only until ActiveUntil; nil means not activated.
	Eligible    bool
	ActiveUntil *time.Time
	// InEffect is false when the admin account rule switches the role off.
	InEffect bool
}

// Admins lists everyone who holds a role that gives something, by name,
// with each way they hold it. Like Effective, it knows only people who have
// signed in with the company sign-in: a member of a group there who never has is not
// in it.
func (s *Service) Admins(ctx context.Context) ([]Admin, error) {
	tx, err := s.pool.Begin(ctx) // one snapshot for roles and holders
	if err != nil {
		return nil, fmt.Errorf("roles: admins: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	set, err := Load(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListRoleHolders(ctx, pgtype.Timestamptz{Time: s.now(), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("roles: admins: %w", err)
	}
	listed, err := q.ListPeopleOnEmergencyList(ctx, s.bootstrap)
	if err != nil {
		return nil, fmt.Errorf("roles: admins: %w", err)
	}

	var out []Admin
	at := map[string]int{}
	person := func(id pgtype.UUID, name, login string, providers []string) *Admin {
		key := id.String()
		i, ok := at[key]
		if !ok {
			i, at[key] = len(out), len(out)
			out = append(out, Admin{UserID: key, Name: name, Login: login, Providers: providers})
		}
		return &out[i]
	}
	held := func(key string) AdminRole {
		role := AdminRole{RoleID: key, RoleName: set[key].Name, InEffect: true}
		for _, ancestor := range set.ancestors(key) {
			role.Inherits = append(role.Inherits, set[ancestor].Name)
		}
		slices.Sort(role.Inherits)
		return role
	}
	for _, r := range rows {
		key := r.RoleID.String()
		if len(set.Effective(key)) == 0 {
			continue // a role that gives nothing makes nobody an admin
		}
		role := held(key)
		role.AssignmentID, role.PrincipalType, role.PrincipalID, role.Eligible = r.ID.String(), r.PrincipalType, r.PrincipalID, r.Eligible
		role.InEffect = s.matchesAccountRule(ctx, r.Login)
		if err := json.Unmarshal(r.ScopeJson, &role.Scope); err != nil {
			role.Scope = Scope{} // covers nothing, as in Effective
		}
		if r.ExpiresAt.Valid {
			role.ExpiresAt = &r.ExpiresAt.Time
		}
		if r.ActiveUntil.Valid {
			role.ActiveUntil = &r.ActiveUntil.Time
		}
		p := person(r.UserID, r.DisplayName, r.Login, r.Providers)
		p.Roles = append(p.Roles, role)
	}
	// The emergency list gives the built-in admin role, whatever the rule says.
	for _, l := range listed {
		for key, r := range set {
			if r.Builtin && r.Name == "admin" {
				role := held(key)
				role.PrincipalType, role.Scope = PrincipalBootstrap, Scope{Type: ScopeGlobal}
				p := person(l.ID, l.DisplayName, l.Login, l.Providers)
				p.Roles = append(p.Roles, role)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Admin) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.UserID, b.UserID)) })
	return out, nil
}

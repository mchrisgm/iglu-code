package roles

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service answers what a person may do. It is safe for concurrent use.
type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool, now: time.Now} }

// The scope types of spec §4.1.
const (
	ScopeGlobal      = "global"
	ScopeGroups      = "groups"
	ScopeCostCentres = "cost_centres"
)

// Scope is the part of the organisation an assignment covers.
type Scope struct {
	Type string `json:"type"`
	// GroupIDs and IncludeDescendants belong to ScopeGroups.
	GroupIDs           []string `json:"group_ids,omitempty"`
	IncludeDescendants bool     `json:"include_descendants,omitempty"`
	// Values belongs to ScopeCostCentres.
	Values []string `json:"values,omitempty"`
}

// covers says whether the resource is inside the scope. A scope Iglu does
// not understand covers nothing.
func (s Scope) covers(on Resource) bool {
	switch s.Type {
	case ScopeGlobal:
		return true
	case ScopeCostCentres:
		return on.CostCentre != "" && slices.Contains(s.Values, on.CostCentre)
	case ScopeGroups:
		return slices.ContainsFunc(on.GroupIDs, func(id string) bool { return slices.Contains(s.GroupIDs, id) })
	}
	return false
}

func (s Scope) String() string {
	switch s.Type {
	case ScopeGlobal:
		return "global"
	case ScopeCostCentres:
		return "cost centres " + strings.Join(s.Values, ", ")
	case ScopeGroups:
		if len(s.GroupIDs) == 1 {
			return "1 group"
		}
		return fmt.Sprintf("%d groups", len(s.GroupIDs))
	}
	return "unknown"
}

// The kinds of principal a role is assigned to (spec §4.1).
const (
	PrincipalUser       = "user"
	PrincipalIgluGroup  = "iglu_group"
	PrincipalEntraGroup = "entra_group"
)

// Grant is one permission a person holds, and how they came to hold it.
type Grant struct {
	Permission Permission
	// Role is the name of the assigned role. From names the roles that hold
	// the permission as their own: Role itself, or ancestors of it.
	Role string
	From []string
	// AssignmentID, PrincipalType and PrincipalID say which assignment gave
	// the role, and to whom.
	AssignmentID  string
	PrincipalType string
	PrincipalID   string
	Scope         Scope
}

// Permissions is everything a person holds in one session.
type Permissions struct {
	Grants []Grant
	// microsoft is false for a session signed in with another provider, in
	// which no role counts.
	microsoft bool
}

// Names lists the permissions held, for any part of the organisation,
// sorted and without repeats. It is for showing and hiding screens; whether
// an action is allowed is Authorize's question.
func (p Permissions) Names() []string {
	names := []string{}
	for _, g := range p.Grants { // sorted by permission
		if name := string(g.Permission); len(names) == 0 || names[len(names)-1] != name {
			names = append(names, name)
		}
	}
	return names
}

// Effective returns what the user holds right now: the union, over their
// assignments that count, of each assigned role's permissions and its
// ancestors', tagged with the assignment's scope (spec §4.1). An assignment
// counts when it has not expired, is not waiting for activation, and is the
// user's own or belongs to an Entra group their active Microsoft account
// holds. microsoft says whether the session signed in with Microsoft; roles
// count in no other session.
//
// shortcut: this reads the roles and the user's assignments on every call,
// so a change counts at once and there is no cache to invalidate; add the
// per-session cache of spec §4.1 when a measurement asks for it.
func (s *Service) Effective(ctx context.Context, userID string, microsoft bool) (Permissions, error) {
	held := Permissions{microsoft: microsoft}
	if !microsoft {
		return held, nil
	}
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return held, fmt.Errorf("roles: effective permissions: user id: %w", err)
	}
	q := store.New(s.pool)
	assignments, err := q.AssignmentsForUser(ctx, store.AssignmentsForUserParams{UserID: id, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return held, fmt.Errorf("roles: effective permissions: %w", err)
	}
	if len(assignments) == 0 {
		return held, nil
	}
	set, err := Load(ctx, q)
	if err != nil {
		return held, err
	}
	for _, a := range assignments {
		var scope Scope
		if err := json.Unmarshal(a.ScopeJson, &scope); err != nil {
			scope = Scope{} // covers nothing
		}
		role := a.RoleID.String()
		for permission, from := range set.Effective(role) {
			// A permission that cannot be scoped counts only in a global
			// assignment.
			if info, ok := Lookup(permission); !ok || scope.Type != ScopeGlobal && !info.Scopeable {
				continue
			}
			held.Grants = append(held.Grants, Grant{
				Permission: permission, Role: set[role].Name, From: from,
				AssignmentID: a.ID.String(), PrincipalType: a.PrincipalType, PrincipalID: a.PrincipalID, Scope: scope,
			})
		}
	}
	// Map order is random; a stable order keeps answers and explanations
	// the same from one call to the next.
	slices.SortStableFunc(held.Grants, func(a, b Grant) int { return strings.Compare(string(a.Permission), string(b.Permission)) })
	return held, nil
}

// Resource is what an action touches, described by where it sits in the
// organisation. The zero value is something that belongs to no part of it,
// which only a global assignment covers.
type Resource struct {
	// CostCentre is the cost centre of the user the resource is or belongs to.
	CostCentre string
	// GroupIDs are the groups that user is in, or the group itself.
	GroupIDs []string
}

// Decision is the answer to "may they?", with the reason in words an admin
// can read (spec §4.1, "Explanations").
type Decision struct {
	Allowed bool
	Why     string
}

// Authorize says whether the permissions allow the action on the resource.
// Routes ask this and never look at role names.
func (p Permissions) Authorize(permission Permission, on Resource) Decision {
	if !p.microsoft {
		return Decision{Why: "Denied: admin permissions count only in a session signed in with Microsoft."}
	}
	var outside []string
	for _, g := range p.Grants {
		if g.Permission != permission {
			continue
		}
		if !g.Scope.covers(on) {
			outside = append(outside, g.Scope.String())
			continue
		}
		via := fmt.Sprintf("via role %q", g.Role)
		if !slices.Contains(g.From, g.Role) {
			via += fmt.Sprintf(" (inherits %q)", strings.Join(g.From, `", "`))
		}
		to := "assigned directly"
		switch g.PrincipalType {
		case PrincipalEntraGroup:
			to = "assigned to Entra group " + g.PrincipalID
		case PrincipalIgluGroup:
			to = "assigned to group " + g.PrincipalID
		}
		return Decision{Allowed: true, Why: fmt.Sprintf("Allowed: %s %s, %s, scope %s.", permission, via, to, g.Scope)}
	}
	if len(outside) > 0 {
		return Decision{Why: fmt.Sprintf("Denied: %s is held only for %s, and this is outside them.", permission, strings.Join(outside, "; "))}
	}
	return Decision{Why: fmt.Sprintf("Denied: no role assigned to this person gives %s.", permission)}
}

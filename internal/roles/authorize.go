package roles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service answers what a person may do. It is safe for concurrent use.
type Service struct {
	pool *store.DB
	now  func() time.Time
	// bootstrap is the emergency admin list, as store.EmergencyName names
	// accounts: Microsoft sign-in names in lower case, and oidc:<sub>.
	bootstrap []string

	// AccountRule reads the admin account rule, ADMIN_UPN_PATTERN (spec
	// §4.1): a regular expression that a company sign-in name must match,
	// whatever its letter case, for the roles of that account to count. An
	// empty rule lets every account through. Nil means no rule.
	AccountRule func() (string, error)

	// RoleMap is ROLE_MAP as this server was started with it. It is only
	// compared with what is stored (RoleMapDiffers), never applied.
	RoleMap []RoleMapEntry

	// MinAdmins reads MIN_ADMINS, the admins.min_admins setting: how many
	// people must hold the admin role at all times (spec §4.1). Nil means 2.
	MinAdmins func() int

	// ActivationLimit reads the admins.activation_max_hours setting: the
	// longest an eligible role can be switched on for (spec §4.1). Nil
	// means 4.
	ActivationLimit func() int
}

// New returns a Service. bootstrapAdmins is IGLU_BOOTSTRAP_ADMIN_UPNS, the
// emergency list for first setup (spec §4): a person whose account at the
// company sign-in is on it holds the admin role, whatever is stored, and every
// use is logged as a warning. Microsoft accounts are listed by sign-in name,
// and OpenID Connect ones as oidc:<sub>, since people may be able to change
// their name there (extension spec §35.5).
func New(pool *pgxpool.Pool, bootstrapAdmins ...string) *Service {
	s := &Service{pool: store.Route(pool), now: time.Now}
	for _, upn := range bootstrapAdmins {
		if upn = strings.TrimSpace(upn); !strings.HasPrefix(upn, "oidc:") {
			upn = strings.ToLower(upn) // a sub counts letter for letter
		}
		if upn != "" {
			s.bootstrap = append(s.bootstrap, upn)
		}
	}
	return s
}

type asActivatedKey struct{}

// AsActivated returns a context under which Effective counts a person's
// eligible roles as switched on. An approved change runs under one in its
// author's name (spec §13.1): they proposed it with the role active, and
// the hours it stays active are shorter than an approval may take.
func AsActivated(ctx context.Context) context.Context {
	return context.WithValue(ctx, asActivatedKey{}, true)
}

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
		in := func(id string) bool { return slices.Contains(s.GroupIDs, id) }
		return slices.ContainsFunc(on.GroupIDs, in) || (s.IncludeDescendants && slices.ContainsFunc(on.Above, in))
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
	// PrincipalOIDCGroup is a group of the firm's own OpenID Connect
	// provider, by the name or id that its tokens carry (extension spec §35.3).
	PrincipalOIDCGroup = "oidc_group"
	// PrincipalBootstrap marks what the emergency admin list gave. It is
	// never stored.
	PrincipalBootstrap = "bootstrap"
	// PrincipalBreakGlass marks the admin role of the break-glass account
	// (spec §4). It is never stored either.
	PrincipalBreakGlass = "break_glass"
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
	// admin is false for a session signed in with another provider than the
	// company sign-in, in which no role counts.
	admin bool
	// offRule is true when the person has assignments that the admin
	// account rule switched off.
	offRule bool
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
// user's own or belongs to a group their active account at the company
// sign-in holds. admin says whether roles count in the session: one signed in
// there or with the break-glass account (identity.Session.Admin).
// With an admin account rule set, the stored
// assignments of an account that does not match it count for nothing.
//
// shortcut: this reads the roles and the user's assignments on every call,
// so a change counts at once and there is no cache to invalidate; add the
// per-session cache of spec §4.1 when a measurement asks for it.
//
// Under a context from AsActivated an eligible role counts whether or not
// it is switched on.
func (s *Service) Effective(ctx context.Context, userID string, admin bool) (Permissions, error) {
	held := Permissions{admin: admin}
	if !admin {
		return held, nil
	}
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return held, fmt.Errorf("roles: effective permissions: user id: %w", err)
	}
	q := store.New(s.pool)
	assignments, err := q.AssignmentsForUser(ctx, store.AssignmentsForUserParams{UserID: id, At: pgtype.Timestamptz{Time: s.now(), Valid: true},
		AsActivated: ctx.Value(asActivatedKey{}) != nil})
	if err != nil {
		return held, fmt.Errorf("roles: effective permissions: %w", err)
	}
	var login string // the company sign-in name, read only when it matters
	if len(assignments) > 0 && s.AccountRule != nil {
		if login, err = q.CompanyLogin(ctx, id); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return held, fmt.Errorf("roles: effective permissions: %w", err)
		}
	}
	listed := false
	if len(s.bootstrap) > 0 {
		name, err := q.EmergencyName(ctx, id)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return held, fmt.Errorf("roles: effective permissions: %w", err)
		}
		listed = name != "" && slices.Contains(s.bootstrap, name)
	}
	glass, err := q.IsBreakGlassUser(ctx, id)
	if err != nil {
		return held, fmt.Errorf("roles: effective permissions: %w", err)
	}
	// The emergency list is how an admin gets back in after a rule that
	// matches nobody, so the rule switches off stored assignments only.
	if len(assignments) > 0 && !s.matchesAccountRule(ctx, login) {
		assignments, held.offRule = nil, true
	}
	if len(assignments) == 0 && !listed && !glass {
		return held, nil
	}
	set, err := Load(ctx, q)
	if err != nil {
		return held, err
	}
	// give adds everything the role at key holds, as one assignment gave it.
	give := func(key string, g Grant) {
		for permission, from := range set.Effective(key) {
			// A permission that cannot be scoped counts only in a global
			// assignment.
			if info, ok := Lookup(permission); !ok || g.Scope.Type != ScopeGlobal && !info.Scopeable {
				continue
			}
			g.Permission, g.Role, g.From = permission, set[key].Name, from
			held.Grants = append(held.Grants, g)
		}
	}
	for _, a := range assignments {
		var scope Scope
		if err := json.Unmarshal(a.ScopeJson, &scope); err != nil {
			scope = Scope{} // covers nothing
		}
		give(a.RoleID.String(), Grant{AssignmentID: a.ID.String(), PrincipalType: a.PrincipalType, PrincipalID: a.PrincipalID, Scope: scope})
	}
	giveAdmin := func(principal string) {
		for key, r := range set {
			if r.Builtin && r.Name == "admin" {
				give(key, Grant{PrincipalType: principal, Scope: Scope{Type: ScopeGlobal}})
			}
		}
	}
	if glass {
		giveAdmin(PrincipalBreakGlass)
	}
	if listed {
		giveAdmin(PrincipalBootstrap)
		slog.WarnContext(ctx, "IGLU_BOOTSTRAP_ADMIN_UPNS gave this person the admin role. The list is for first setup and emergencies: assign roles in Iglu, then remove it from the environment.", "event", "authz.bootstrap_admin",
			"user_id", userID)
	}
	// Map order is random; a stable order keeps answers and explanations
	// the same from one call to the next.
	slices.SortStableFunc(held.Grants, func(a, b Grant) int { return strings.Compare(string(a.Permission), string(b.Permission)) })
	return held, nil
}

// MatchesAccountRule says whether roles count for the account with this
// company sign-in name. A rule that cannot be read or is not a regular
// expression matches nobody, which is the strict side.
// MatchesAccountRule is whether roles given to the account signing in as
// login count (spec §4.1, ADMIN_UPN_PATTERN).
func (s *Service) MatchesAccountRule(ctx context.Context, login string) bool {
	return s.matchesAccountRule(ctx, login)
}

func (s *Service) matchesAccountRule(ctx context.Context, login string) bool {
	if s.AccountRule == nil {
		return true
	}
	pattern, err := s.AccountRule()
	if err == nil && pattern == "" {
		return true
	}
	var rule *regexp.Regexp
	if err == nil {
		rule, err = regexp.Compile("(?i:" + pattern + ")") // sign-in names ignore letter case
	}
	if err != nil {
		slog.ErrorContext(ctx, "cannot read the admin account rule (ADMIN_UPN_PATTERN); no stored role counts until it is fixed", "event", "authz.admin_rule_invalid", "error", err.Error())
		return false
	}
	return rule.MatchString(login)
}

// Resource is what an action touches, described by where it sits in the
// organisation. The zero value is something that belongs to no part of it,
// which only a global assignment covers.
type Resource struct {
	// CostCentre is the cost centre of the user the resource is or belongs to.
	CostCentre string
	// GroupIDs are the groups that user is in directly, or the group itself.
	GroupIDs []string
	// Above are the groups above those, which a scope that includes
	// descendants reaches down from.
	Above []string
}

// Decision is the answer to "may they?", with the reason in words an admin
// can read (spec §4.1, "Explanations").
type Decision struct {
	Allowed bool
	Why     string
}

// How says in words how the grant came about: the role, what it inherits the
// permission from, who the role was given to, and for which scope.
func (g Grant) How() string {
	via := fmt.Sprintf("via role %q", g.Role)
	if !slices.Contains(g.From, g.Role) {
		via += fmt.Sprintf(" (inherits %q)", strings.Join(g.From, `", "`))
	}
	to := "assigned directly"
	switch g.PrincipalType {
	case PrincipalEntraGroup:
		to = "assigned to Entra group " + g.PrincipalID
	case PrincipalOIDCGroup:
		to = "assigned to OpenID Connect group " + g.PrincipalID
	case PrincipalIgluGroup:
		to = "assigned to group " + g.PrincipalID
	case PrincipalBootstrap:
		to = "through the emergency admin list (IGLU_BOOTSTRAP_ADMIN_UPNS)"
	case PrincipalBreakGlass:
		to = "as the break-glass account"
	}
	return fmt.Sprintf("%s, %s, scope %s", via, to, g.Scope)
}

// Exceeds says whether the person got something since before: an
// assignment that did not count for them, or, through one that did, a
// permission they did not hold everywhere or for that scope.
func (p Permissions) Exceeds(before Permissions) bool {
	return slices.ContainsFunc(p.Grants, func(g Grant) bool {
		counted := slices.ContainsFunc(before.Grants, func(b Grant) bool { return b.AssignmentID == g.AssignmentID })
		return !counted || !slices.ContainsFunc(before.Grants, func(b Grant) bool {
			return b.Permission == g.Permission && (b.Scope.Type == ScopeGlobal || reflect.DeepEqual(b.Scope, g.Scope))
		})
	})
}

// OffRule says whether the person has assignments that the admin account
// rule switched off.
func (p Permissions) OffRule() bool { return p.offRule }

// Authorize says whether the permissions allow the action on the resource.
// Routes ask this and never look at role names.
func (p Permissions) Authorize(permission Permission, on Resource) Decision {
	if !p.admin {
		return Decision{Why: "Denied: admin permissions count only in a session signed in with a company account."}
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
		return Decision{Allowed: true, Why: fmt.Sprintf("Allowed: %s %s.", permission, g.How())}
	}
	if p.offRule {
		return Decision{Why: "Denied: the roles assigned to this account are inactive: account does not match the admin account rule (ADMIN_UPN_PATTERN)."}
	}
	if len(outside) > 0 {
		return Decision{Why: fmt.Sprintf("Denied: %s is held only for %s, and this is outside them.", permission, strings.Join(outside, "; "))}
	}
	return Decision{Why: fmt.Sprintf("Denied: no role assigned to this person gives %s.", permission)}
}

// AdminIdle is the idle timeout of an admin session (spec §4.1).
const AdminIdle = 15 * time.Minute

// SessionLimits returns the absolute lifetime and idle timeout for a session
// of the user: the general ones, or for a session that holds any permission
// the admin ones where those are tighter (spec §4.1, "Admin sessions").
func (s *Service) SessionLimits(ctx context.Context, userID string, admin bool, lifetime, idle, adminLifetime time.Duration) (time.Duration, time.Duration, error) {
	held, err := s.Effective(ctx, userID, admin)
	if err != nil {
		return 0, 0, err
	}
	if len(held.Grants) == 0 {
		return lifetime, idle, nil
	}
	return min(lifetime, adminLifetime), min(idle, AdminIdle), nil
}

// Reach says where the permission is held: for the whole organisation, or
// for some cost centres or groups. A list route uses it to show only what its caller
// may see.
func (p Permissions) Reach(permission Permission) (everywhere bool, costCentres []string, groups []Scope) {
	if !p.admin {
		return false, nil, nil
	}
	for _, g := range p.Grants {
		if g.Permission != permission {
			continue
		}
		switch g.Scope.Type {
		case ScopeGlobal:
			return true, nil, nil
		case ScopeCostCentres:
			costCentres = append(costCentres, g.Scope.Values...)
		case ScopeGroups:
			groups = append(groups, g.Scope)
		}
	}
	slices.Sort(costCentres)
	return false, slices.Compact(costCentres), groups
}

// GroupsIn are the ids of the groups these group scopes cover: their own,
// and those below the ones that include descendants.
func (s *Service) GroupsIn(ctx context.Context, scopes []Scope) ([]string, error) {
	var only, below []string
	for _, sc := range scopes {
		if sc.IncludeDescendants {
			below = append(below, sc.GroupIDs...)
		} else {
			only = append(only, sc.GroupIDs...)
		}
	}
	down, err := store.New(s.pool).GroupsBelow(ctx, uuids(below))
	if err != nil {
		return nil, fmt.Errorf("roles: groups in scope: %w", err)
	}
	out := slices.Concat(only, down)
	slices.Sort(out)
	return slices.Compact(out), nil
}

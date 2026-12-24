package roles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Assignment is a stored role assignment as an admin reads it.
type Assignment struct {
	ID            string
	RoleID        string
	RoleName      string
	PrincipalType string
	PrincipalID   string
	// PrincipalName is the person's name; empty for a group.
	PrincipalName string
	Scope         Scope
	Eligible      bool
	// MaxActivationHours is how long one activation of an eligible
	// assignment can last.
	MaxActivationHours int
	ExpiresAt          *time.Time
	Reason             string
	// CreatedBy is the id of who made it; empty for an imported one.
	CreatedBy string
	CreatedAt time.Time
	// Status is "active", "expired", "inactive" for an account the admin
	// account rule switches off, or "not_in_use" for a group of a provider
	// that is not the company sign-in (extension spec §35.3).
	Status string
}

// groupProvider is whose groups each kind of principal names.
var groupProvider = map[string]string{PrincipalEntraGroup: "microsoft", PrincipalOIDCGroup: "oidc"}

// NewAssignment is an assignment someone wants to make.
type NewAssignment struct {
	RoleID        string
	PrincipalType string
	PrincipalID   string
	Scope         Scope
	ExpiresAt     *time.Time
	Reason        string
	// Eligible makes it count only while its holder has activated it, for
	// up to MaxActivationHours at a time (0: the limit set by the admins).
	Eligible           bool
	MaxActivationHours int
}

// Assignments lists every assignment, oldest first.
func (s *Service) Assignments(ctx context.Context) ([]Assignment, error) {
	rows, err := store.New(s.pool).ListAssignments(ctx)
	if err != nil {
		return nil, fmt.Errorf("roles: list assignments: %w", err)
	}
	out := make([]Assignment, len(rows))
	for i, r := range rows {
		a := Assignment{
			ID: r.ID.String(), RoleID: r.RoleID.String(), RoleName: r.RoleName, PrincipalType: r.PrincipalType, PrincipalID: r.PrincipalID,
			PrincipalName: r.PrincipalName, Eligible: r.Eligible, Reason: r.Reason, CreatedAt: r.CreatedAt.Time, Status: "active",
		}
		if err := json.Unmarshal(r.ScopeJson, &a.Scope); err != nil {
			a.Scope = Scope{} // covers nothing, as in Effective
		}
		if r.CreatedBy.Valid {
			a.CreatedBy = r.CreatedBy.String()
		}
		if a.Eligible {
			a.MaxActivationHours = int(r.MaxActivationHours)
		}
		if r.ExpiresAt.Valid {
			a.ExpiresAt = &r.ExpiresAt.Time
		}
		switch {
		case a.ExpiresAt != nil && !a.ExpiresAt.After(s.now()):
			a.Status = "expired"
		case a.PrincipalType == PrincipalUser && !s.matchesAccountRule(ctx, r.PrincipalLogin):
			a.Status = "inactive"
		case r.NotInUse:
			a.Status = "not_in_use"
		}
		out[i] = a
	}
	return out, nil
}

// CheckGive applies the rules every assignment meets whoever receives it
// (spec §4.1): a known role, a valid scope and dates, and nothing the actor
// does not hold for that part of the organisation. It returns n
// normalised. Pre-provisioning checks a role this way before the person
// exists (§4.2).
func (s *Service) CheckGive(ctx context.Context, actor Permissions, n NewAssignment) (NewAssignment, error) {
	_, n, err := s.checkGive(ctx, actor, n)
	return n, err
}

func (s *Service) checkGive(ctx context.Context, actor Permissions, n NewAssignment) (pgtype.UUID, NewAssignment, error) {
	var roleID pgtype.UUID
	invalid := func(message string) (pgtype.UUID, NewAssignment, error) {
		return roleID, n, &Problem{"invalid", message}
	}
	if roleID.Scan(n.RoleID) != nil {
		return invalid("There is no role with that id.")
	}
	n.Reason = strings.TrimSpace(n.Reason)
	switch {
	case utf8.RuneCountInString(n.Reason) > 500:
		return invalid("A reason is at most 500 characters.")
	case n.ExpiresAt != nil && !n.ExpiresAt.After(s.now()):
		return invalid("The end date must be in the future.")
	}
	switch limit := s.activationLimit(); {
	case !n.Eligible && n.MaxActivationHours != 0:
		return invalid("Activation hours apply only to an eligible role.")
	case n.MaxActivationHours == 0:
		n.MaxActivationHours = limit // unused, and the column's default, when not eligible
	case n.MaxActivationHours < 1 || n.MaxActivationHours > limit:
		return invalid("An eligible role can be active for at most " + hoursText(limit) + " at a time (the limit in Admin Settings).")
	}
	switch n.Scope.Type {
	case ScopeGlobal:
		n.Scope = Scope{Type: ScopeGlobal}
	case ScopeCostCentres:
		var values []string
		for _, v := range n.Scope.Values {
			if v = strings.TrimSpace(v); v != "" {
				values = append(values, v)
			}
		}
		slices.Sort(values)
		if values = slices.Compact(values); len(values) == 0 {
			return invalid("Name at least one cost centre for the scope.")
		}
		n.Scope = Scope{Type: ScopeCostCentres, Values: values}
	case ScopeGroups:
		ids := uuids(n.Scope.GroupIDs)
		if len(ids) == 0 || len(ids) != len(n.Scope.GroupIDs) {
			return invalid("Name the groups of the scope by their ids.")
		}
		found, err := store.New(s.pool).GroupsForScope(ctx, ids)
		if err != nil {
			return roleID, n, fmt.Errorf("roles: assign: %w", err)
		}
		var named, groups []string
		for _, id := range ids {
			named = append(named, id.String())
		}
		for _, g := range found {
			if g.IsBuiltin {
				return invalid("Everyone holds every person; give the role for the whole organisation instead.")
			}
			groups = append(groups, g.ID)
		}
		slices.Sort(named)
		slices.Sort(groups)
		if !slices.Equal(slices.Compact(named), groups) {
			return invalid("There is no group with one of those ids.")
		}
		n.Scope = Scope{Type: ScopeGroups, GroupIDs: groups, IncludeDescendants: n.Scope.IncludeDescendants}
	default:
		return invalid("The scope is the whole organisation, some groups or some cost centres.")
	}

	q := store.New(s.pool)
	set, err := Load(ctx, q)
	if err != nil {
		return roleID, n, err
	}
	role, ok := set[roleID.String()]
	if !ok {
		return invalid("There is no role with that id.")
	}
	if role.Builtin && role.Name == "admin" && n.Scope.Type != ScopeGlobal {
		return invalid("The admin role is always for the whole organisation.")
	}
	within, err := s.within(ctx, q, n.Scope)
	if err != nil {
		return roleID, n, err
	}
	if missing := missingToGive(set, roleID.String(), n.Scope, within, actor); len(missing) > 0 {
		return roleID, n, &Problem{"escalation", "Denied: you can give only what you hold yourself, for the same part of the organisation or wider. You do not hold: " + strings.Join(missing, ", ") + "."}
	}
	return roleID, n, nil
}

// Assign gives a role on behalf of the person actorID, who holds actor
// (spec §4.1).
func (s *Service) Assign(ctx context.Context, actorID string, actor Permissions, n NewAssignment) (Assignment, error) {
	invalid := func(message string) (Assignment, error) { return Assignment{}, &Problem{"invalid", message} }
	var by pgtype.UUID
	if err := by.Scan(actorID); err != nil {
		return Assignment{}, fmt.Errorf("roles: assign: actor id: %w", err)
	}
	roleID, n, err := s.checkGive(ctx, actor, n)
	if err != nil {
		return Assignment{}, err
	}
	q := store.New(s.pool)

	self := &Problem{"escalation", "Denied: nobody can give a role to themselves, directly or through a group they belong to."}
	var principal pgtype.UUID
	if principal.Scan(n.PrincipalID) != nil {
		principal = pgtype.UUID{} // refused below, in words that fit the kind
	} else if n.PrincipalType != PrincipalOIDCGroup { // which is kept as the provider writes it
		n.PrincipalID = principal.String()
	}
	switch n.PrincipalType {
	case PrincipalUser:
		exists := false
		if principal.Valid {
			if exists, err = q.UserExists(ctx, principal); err != nil {
				return Assignment{}, fmt.Errorf("roles: assign: %w", err)
			}
		}
		if !exists {
			return invalid("There is no person with that id.")
		}
		if principal == by {
			return Assignment{}, self
		}
		// Assignments to accounts the rule switches off are refused at
		// creation (spec §4.1).
		login, err := q.CompanyLogin(ctx, principal)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Assignment{}, fmt.Errorf("roles: assign: %w", err)
		}
		if !s.matchesAccountRule(ctx, login) {
			return invalid("This account does not match the admin account rule (ADMIN_UPN_PATTERN), so a role given to it would be inactive. Give the role to the person's admin account.")
		}
	case PrincipalEntraGroup, PrincipalOIDCGroup:
		if n.PrincipalType == PrincipalOIDCGroup {
			if n.PrincipalID == "" || utf8.RuneCountInString(n.PrincipalID) > 256 || strings.ContainsFunc(n.PrincipalID, unicode.IsControl) {
				return invalid("A group of the OpenID Connect provider is named exactly as its tokens name it, in at most 256 characters.")
			}
		} else if !principal.Valid {
			return invalid("An Entra group is named by its object ID, such as 0f1e2d3c-4b5a-4978-8695-a4b3c2d1e0f1.")
		}
		member, err := q.HoldsProviderGroup(ctx, store.HoldsProviderGroupParams{UserID: by, Provider: groupProvider[n.PrincipalType], GroupID: n.PrincipalID})
		if err != nil {
			return Assignment{}, fmt.Errorf("roles: assign: %w", err)
		}
		if member {
			return Assignment{}, self
		}
	case PrincipalIgluGroup:
		// A group's members get the role, also those of the groups below it.
		g, err := q.IgluGroupForRoles(ctx, store.IgluGroupForRolesParams{Giver: by, ID: principal})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return invalid("There is no group with that id.")
		case err != nil:
			return Assignment{}, fmt.Errorf("roles: assign: %w", err)
		case g.IsBuiltin:
			return invalid(g.Name + " holds every person, so a role given to it would be everyone's. Give the role to a group IT made.")
		case g.GiverIn:
			return Assignment{}, self
		}
	default:
		return invalid("A role is given to a person, an Iglu group, an Entra group or a group of the OpenID Connect provider.")
	}

	scope, err := json.Marshal(n.Scope)
	if err != nil {
		return Assignment{}, fmt.Errorf("roles: assign: %w", err)
	}
	var expires pgtype.Timestamptz
	if n.ExpiresAt != nil {
		expires = pgtype.Timestamptz{Time: *n.ExpiresAt, Valid: true}
	}
	id, err := q.CreateAssignment(ctx, store.CreateAssignmentParams{
		RoleID: roleID, PrincipalType: n.PrincipalType, PrincipalID: n.PrincipalID,
		ScopeJson: scope, ExpiresAt: expires, Reason: n.Reason, CreatedBy: by,
		Eligible: n.Eligible, MaxActivationHours: int32(n.MaxActivationHours), //nolint:gosec // 1 to 24, checked above
	})
	if err != nil {
		return Assignment{}, fmt.Errorf("roles: assign: %w", err)
	}
	all, err := s.Assignments(ctx)
	if err != nil {
		return Assignment{}, err
	}
	for _, a := range all {
		if a.ID == id.String() {
			return a, nil
		}
	}
	return Assignment{}, errors.New("roles: assign: the new assignment is gone") // removed in the same instant
}

// Within is what someone must cover to hold everything an assignment at
// scope reaches (see within).
func (s *Service) Within(ctx context.Context, scope Scope) ([]Resource, error) {
	return s.within(ctx, store.New(s.pool), scope)
}

// within is what the actor must cover to give a role at scope: everything
// for the whole organisation, each cost centre, or each group with the
// groups above it, and, when the scope includes descendants, whatever might
// sit just below each group.
func (s *Service) within(ctx context.Context, q *store.Queries, scope Scope) ([]Resource, error) {
	var out []Resource
	switch scope.Type {
	case ScopeGlobal:
		return []Resource{{}}, nil
	case ScopeCostCentres:
		for _, v := range scope.Values {
			out = append(out, Resource{CostCentre: v})
		}
	case ScopeGroups:
		for _, id := range scope.GroupIDs {
			above, err := q.GroupsAbove(ctx, uuids([]string{id}))
			if err != nil {
				return nil, fmt.Errorf("roles: assign: %w", err)
			}
			out = append(out, Resource{GroupIDs: []string{id}, Above: above})
			if scope.IncludeDescendants {
				out = append(out, Resource{Above: append([]string{id}, above...)})
			}
		}
	}
	return out, nil
}

// missingToGive is what the role gives at that scope and the actor does not
// hold there, sorted. Nobody can give what they do not hold, at that scope or
// wider (spec §4.1). A permission that cannot be scoped does not count in a
// scoped assignment, so it is not asked of the giver either.
func missingToGive(set Set, role string, scope Scope, within []Resource, actor Permissions) []string {
	var missing []string
	for permission := range set.Effective(role) {
		if info, _ := Lookup(permission); scope.Type != ScopeGlobal && !info.Scopeable {
			continue
		}
		if slices.ContainsFunc(within, func(on Resource) bool { return !actor.Authorize(permission, on).Allowed }) {
			missing = append(missing, string(permission))
		}
	}
	slices.Sort(missing)
	return missing
}

// Unassign removes an assignment on behalf of the person actorID (spec
// §4.1). It refuses to take away the role of one of the last admins.
func (s *Service) Unassign(ctx context.Context, actorID, id string) error {
	var key, by pgtype.UUID
	if err := by.Scan(actorID); err != nil {
		return fmt.Errorf("roles: unassign: actor id: %w", err)
	}
	gone := &Problem{"not_found", "There is no assignment with that id."}
	if key.Scan(id) != nil {
		return gone
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("roles: unassign: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	// One at a time, so two removals cannot each leave "enough" admins.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", syncLock); err != nil {
		return fmt.Errorf("roles: unassign: %w", err)
	}
	q := store.New(tx)
	a, err := q.GetAssignment(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return gone
	}
	if err != nil {
		return fmt.Errorf("roles: unassign: %w", err)
	}
	// Nobody changes an assignment they benefit from (spec §4.1).
	own := a.PrincipalType == PrincipalUser && a.PrincipalID == by.String()
	switch a.PrincipalType {
	case PrincipalEntraGroup, PrincipalOIDCGroup:
		if own, err = q.HoldsProviderGroup(ctx, store.HoldsProviderGroupParams{UserID: by, Provider: groupProvider[a.PrincipalType], GroupID: a.PrincipalID}); err != nil {
			return fmt.Errorf("roles: unassign: %w", err)
		}
	case PrincipalIgluGroup:
		var group pgtype.UUID
		_ = group.Scan(a.PrincipalID) // Assign wrote it
		g, err := q.IgluGroupForRoles(ctx, store.IgluGroupForRolesParams{Giver: by, ID: group})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) { // a deleted group has no members
			return fmt.Errorf("roles: unassign: %w", err)
		}
		own = g.GiverIn
	}
	if own {
		return &Problem{"escalation", "Denied: you cannot change your own assignment, or one of a group you belong to. Ask another admin."}
	}

	admins := func(without pgtype.UUID) (int, error) {
		people, err := s.admins(ctx, q, without)
		return len(people), err
	}
	minimum := s.minAdmins()
	after, err := admins(key)
	if err != nil {
		return err
	}
	if after < minimum {
		// Only a removal that takes an admin away is refused, so everything
		// else still works while there are too few.
		before, err := admins(pgtype.UUID{})
		if err != nil {
			return err
		}
		if after < before {
			return &Problem{"min_admins", fmt.Sprintf("Iglu needs at least %d people with the admin role (MIN_ADMINS), and this would leave %d. Give the admin role to someone else first.", minimum, after)}
		}
	}
	if err = q.DeleteAssignment(ctx, key); err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("roles: unassign: %w", err)
	}
	return nil
}

// admins is everyone who can use the full admin role right now, as they
// would be without the assignment without (null: with every assignment).
func (s *Service) admins(ctx context.Context, q *store.Queries, without pgtype.UUID) (map[pgtype.UUID]bool, error) {
	set, err := Load(ctx, q)
	if err != nil {
		return nil, err
	}
	// Whoever holds admin, or a role that inherits all of it, is an admin.
	var adminRoles []pgtype.UUID
	for roleKey := range set {
		// Role names are unique, so a permission that comes from "admin"
		// comes from the built-in role, held directly or inherited.
		if slices.Contains(set.Effective(roleKey)["roles.manage"], "admin") {
			var roleID pgtype.UUID
			if err := roleID.Scan(roleKey); err != nil {
				return nil, fmt.Errorf("roles: admins: %w", err)
			}
			adminRoles = append(adminRoles, roleID)
		}
	}
	rows, err := q.RoleHolders(ctx, store.RoleHoldersParams{RoleIds: adminRoles, Without: without, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("roles: admins: %w", err)
	}
	people := map[pgtype.UUID]bool{}
	for _, r := range rows {
		if s.matchesAccountRule(ctx, r.Login) {
			people[r.ID] = true
		}
	}
	return people, nil
}

// minAdmins is MIN_ADMINS: how many people must hold the admin role.
func (s *Service) minAdmins() int {
	if s.MinAdmins != nil {
		return s.MinAdmins()
	}
	return 2
}

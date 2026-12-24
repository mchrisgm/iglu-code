package roles

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Joining is who is about to start counting in some Iglu groups.
type Joining struct {
	Users []string // people added by hand
	Group string   // an Iglu group nested under them, with everyone in it
	// A sign-in provider's group linked to them.
	Provider, ProviderGroup string
}

// MayJoin refuses to put people into Iglu groups that hold a role, or sit
// under one that does, unless the actor could give those roles: that is what
// it does (spec §4.1). A group no role reaches is not its business.
//
// shortcut: checked before the change, not in its transaction, so a role
// given to the group in the same instant is missed; lock the groups if
// roles are ever given by automation.
func (s *Service) MayJoin(ctx context.Context, actorID string, actor Permissions, into []string, who Joining) error {
	var by pgtype.UUID
	if err := by.Scan(actorID); err != nil {
		return fmt.Errorf("roles: join: actor id: %w", err)
	}
	var groups []pgtype.UUID
	for _, id := range into {
		var key pgtype.UUID
		if key.Scan(id) == nil { // an id that is none is refused by the change itself
			groups = append(groups, key)
		}
	}
	q := store.New(s.pool)
	given, err := q.RolesGivenToGroupsOrAbove(ctx, store.RolesGivenToGroupsOrAboveParams{Groups: groups, At: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return fmt.Errorf("roles: join: %w", err)
	}
	if len(given) == 0 {
		return nil
	}
	set, err := Load(ctx, q)
	if err != nil {
		return err
	}
	var names, missing []string
	for _, a := range given {
		var scope Scope
		if json.Unmarshal(a.ScopeJson, &scope) != nil {
			continue // covers nothing, as in Effective
		}
		within, err := s.within(ctx, q, scope)
		if err != nil {
			return err
		}
		names = append(names, set[a.RoleID.String()].Name)
		missing = append(missing, missingToGive(set, a.RoleID.String(), scope, within, actor)...)
	}
	slices.Sort(names)
	slices.Sort(missing)
	holds := "Denied: this group holds a role (" + strings.Join(slices.Compact(names), ", ") + "), so putting people in it gives them the role. "
	if !actor.Authorize("roles.assign", Resource{}).Allowed {
		return &Problem{"escalation", holds + "That needs roles.assign."}
	}
	if missing = slices.Compact(missing); len(missing) > 0 {
		return &Problem{"escalation", holds + "You can give only what you hold yourself. You do not hold: " + strings.Join(missing, ", ") + "."}
	}

	self := slices.Contains(who.Users, by.String())
	if !self && who.ProviderGroup != "" {
		if self, err = q.HoldsProviderGroup(ctx, store.HoldsProviderGroupParams{UserID: by, Provider: who.Provider, GroupID: who.ProviderGroup}); err != nil {
			return fmt.Errorf("roles: join: %w", err)
		}
	}
	var nested pgtype.UUID
	if !self && nested.Scan(who.Group) == nil {
		g, err := q.IgluGroupForRoles(ctx, store.IgluGroupForRolesParams{Giver: by, ID: nested})
		if err != nil {
			return fmt.Errorf("roles: join: %w", err)
		}
		self = g.GiverIn
	}
	if self {
		return &Problem{"escalation", holds + "Nobody can give a role to themselves, directly or through a group they belong to."}
	}
	return nil
}

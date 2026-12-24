package roles

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// RoleMapEntry gives a built-in role to a sign-in provider's group, for the
// whole organisation.
type RoleMapEntry struct {
	Role string
	// PrincipalType is PrincipalEntraGroup or PrincipalOIDCGroup.
	PrincipalType string
	// GroupID is an Entra group's object ID, in lower case, or what the
	// OpenID Connect provider calls the group, exactly.
	GroupID string
}

// ParseRoleMap reads the ROLE_MAP environment variable: comma-separated
// role=group pairs, where role is a built-in role and group is an Entra
// group's object ID, for example "admin=0f1e…,helpdesk=7c2a…", or "oidc:" and
// a group of the OpenID Connect provider, for example "admin=oidc:iglu-admins"
// (extension spec §35.5). A role or a group may appear more than once.
func ParseRoleMap(value string) ([]RoleMapEntry, error) {
	builtin := BuiltIn()
	var entries []RoleMapEntry
	for _, pair := range strings.Split(value, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		role, group, ok := strings.Cut(pair, "=")
		if !ok {
			return nil, fmt.Errorf("%q is not role=group", pair)
		}
		role, group = strings.TrimSpace(role), strings.TrimSpace(group)
		if _, ok := builtin[role]; !ok {
			return nil, fmt.Errorf("%q is not a built-in role", role)
		}
		e := RoleMapEntry{Role: role, PrincipalType: PrincipalEntraGroup}
		if name, ok := strings.CutPrefix(group, "oidc:"); ok && name != "" {
			e.PrincipalType, e.GroupID = PrincipalOIDCGroup, name
		} else {
			var id pgtype.UUID
			if err := id.Scan(group); err != nil {
				return nil, fmt.Errorf("%q is not an Entra group's object ID, nor oidc: and a group's name", group)
			}
			e.GroupID = id.String()
		}
		if !slices.Contains(entries, e) {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

// ImportRoleMap turns ROLE_MAP into group assignments at the first
// start that has one, and never again: from then on assignments are managed
// in Iglu (spec §4.1). On later starts it only compares. differs is true
// when the map no longer says what the database holds; the caller warns,
// and nothing is overwritten. Sync must have run.
func ImportRoleMap(ctx context.Context, pool *pgxpool.Pool, entries []RoleMapEntry) (differs bool, err error) {
	if len(entries) == 0 {
		return false, nil
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("roles: import ROLE_MAP: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := store.New(tx)
	first, err := q.MarkImported(ctx, "role_map")
	if err != nil {
		return false, fmt.Errorf("roles: import ROLE_MAP: %w", err)
	}
	if first == 1 {
		for _, e := range entries {
			n, err := q.AssignBuiltinRoleToProviderGroup(ctx, store.AssignBuiltinRoleToProviderGroupParams{
				Role: e.Role, PrincipalType: e.PrincipalType, GroupID: e.GroupID, Reason: "Imported from ROLE_MAP at first start",
			})
			if err == nil && n != 1 {
				err = fmt.Errorf("the built-in role %q is not stored", e.Role)
			}
			if err != nil {
				return false, fmt.Errorf("roles: import ROLE_MAP: %w", err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return false, fmt.Errorf("roles: import ROLE_MAP: %w", err)
		}
		return false, nil
	}
	return roleMapDiffers(ctx, q, entries)
}

// roleMapDiffers compares the map with what is stored of the kind it can
// express. entries holds no duplicates (ParseRoleMap).
func roleMapDiffers(ctx context.Context, q *store.Queries, entries []RoleMapEntry) (bool, error) {
	stored, err := q.ListStandingProviderGroupAssignments(ctx)
	if err != nil {
		return false, fmt.Errorf("roles: compare ROLE_MAP: %w", err)
	}
	if len(stored) != len(entries) {
		return true, nil
	}
	for _, row := range stored {
		if !slices.Contains(entries, RoleMapEntry{Role: row.Role, PrincipalType: row.PrincipalType, GroupID: row.GroupID}) {
			return true, nil
		}
	}
	return false, nil
}

// RoleMapDiffers reports whether ROLE_MAP no longer says what Iglu holds
// (spec §4.1: Iglu shows a banner, and never overwrites).
// A server started without ROLE_MAP has nothing to compare. It is asked
// each time, so the banner goes once the assignments are put right.
func (s *Service) RoleMapDiffers(ctx context.Context) (bool, error) {
	if len(s.RoleMap) == 0 {
		return false, nil
	}
	return roleMapDiffers(ctx, store.New(s.pool), s.RoleMap)
}

// GiveEligibleOnce gives a built-in role to an Entra group as an eligible
// assignment for the whole organisation, the first time it is called with
// name on this database. Mock mode seeds its demo with it (spec §30).
func GiveEligibleOnce(ctx context.Context, pool *pgxpool.Pool, name, role, groupID string) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("roles: seed %s: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	q := store.New(tx)
	first, err := q.MarkImported(ctx, name)
	if err == nil && first == 1 {
		var n int64
		n, err = q.AssignBuiltinRoleToProviderGroup(ctx, store.AssignBuiltinRoleToProviderGroupParams{
			Role: role, PrincipalType: PrincipalEntraGroup, GroupID: groupID, Reason: "Demo: activate it from Profile", Eligible: true,
		})
		if err == nil && n != 1 {
			err = fmt.Errorf("the built-in role %q is not stored", role)
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		return fmt.Errorf("roles: seed %s: %w", name, err)
	}
	return nil
}

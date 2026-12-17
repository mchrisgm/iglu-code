package roles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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
		r := Role{Name: row.Name, Description: row.Description, Builtin: row.IsBuiltin}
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

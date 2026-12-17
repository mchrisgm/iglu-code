package roles

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

func mustSync(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	if err := Sync(context.Background(), pool); err != nil {
		t.Fatalf("Sync: %v", err)
	}
}

func mustLoad(t *testing.T, pool *pgxpool.Pool) Set {
	t.Helper()
	set, err := Load(context.Background(), store.New(pool))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return set
}

// keyOf finds a stored role's key by its name.
func keyOf(t *testing.T, set Set, name string) string {
	t.Helper()
	for key, r := range set {
		if r.Name == name {
			return key
		}
	}
	t.Fatalf("no role named %s", name)
	return ""
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestSyncStoresTheBuiltInRoles(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	set := mustLoad(t, pool)
	if err := set.Validate(); err != nil {
		t.Fatalf("the stored roles are not valid: %v", err)
	}
	if len(set) != len(BuiltIn()) {
		t.Fatalf("%d stored roles, want %d", len(set), len(BuiltIn()))
	}
	for name, want := range BuiltIn() {
		key := keyOf(t, set, name)
		got := set[key]
		if !got.Builtin || got.Description != want.Description || !slices.Equal(got.Permissions, want.Permissions) {
			t.Errorf("%s is stored as %+v", name, got)
		}
		if !maps.EqualFunc(set.Effective(key), BuiltIn().Effective(name), slices.Equal[[]string]) {
			t.Errorf("%s: effective permissions differ once stored", name)
		}
	}
}

func TestSyncAgainChangesNothing(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	before := mustLoad(t, pool)
	mustSync(t, pool)
	after := mustLoad(t, pool)
	if !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
		t.Error("a second sync changed the roles' ids")
	}
	var changed int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM roles WHERE version <> 1").Scan(&changed); err != nil || changed != 0 {
		t.Errorf("%d roles changed version on a second sync (%v), want none", changed, err)
	}
}

func TestSyncPutsBackABuiltInRoleThatWasChanged(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	exec(t, pool, `UPDATE roles SET permissions_json = '["roles.manage"]' WHERE name = 'helpdesk'`)
	exec(t, pool, `DELETE FROM role_parents WHERE role_id = (SELECT id FROM roles WHERE name = 'security')`)
	exec(t, pool, `INSERT INTO role_parents (role_id, parent_role_id) SELECT c.id, p.id FROM roles c, roles p WHERE c.name = 'finance' AND p.name = 'approver'`)
	mustSync(t, pool)
	set := mustLoad(t, pool)
	if _, holds := set.Effective(keyOf(t, set, "finance"))["changes.approve"]; holds {
		t.Error("finance still inherits from approver")
	}
	security := set.Effective(keyOf(t, set, "security"))
	if _, holds := security["roles.manage"]; holds {
		t.Error("security still holds roles.manage through the changed helpdesk role")
	}
	if !slices.Equal(security["users.suspend"], []string{"helpdesk"}) {
		t.Errorf("security holds users.suspend from %v, want from helpdesk again", security["users.suspend"])
	}
	var version int
	if err := pool.QueryRow(context.Background(), "SELECT version FROM roles WHERE name = 'helpdesk'").Scan(&version); err != nil || version != 2 {
		t.Errorf("helpdesk is at version %d (%v), want 2 after being put back", version, err)
	}
}

func TestSyncLeavesCustomRolesAlone(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	exec(t, pool, `INSERT INTO roles (name, description, permissions_json) VALUES ('Team lead', 'Runs a team', '["groups.members.manage"]')`)
	exec(t, pool, `INSERT INTO role_parents (role_id, parent_role_id) SELECT c.id, p.id FROM roles c, roles p WHERE c.name = 'Team lead' AND p.name = 'viewer'`)
	mustSync(t, pool)
	set := mustLoad(t, pool)
	key := keyOf(t, set, "Team lead")
	if got := set[key]; got.Builtin || got.Description != "Runs a team" {
		t.Errorf("the custom role is stored as %+v", got)
	}
	effective := set.Effective(key)
	if !slices.Equal(effective["groups.members.manage"], []string{"Team lead"}) || !slices.Equal(effective["system.read"], []string{"viewer"}) {
		t.Errorf("the custom role holds %v", effective)
	}
	// A role others inherit from cannot be deleted from under them.
	if _, err := pool.Exec(context.Background(), "DELETE FROM roles WHERE name = 'viewer'"); err == nil {
		t.Error("a role with children was deleted")
	}
}

func TestSyncRefusesACustomRoleWithABuiltInName(t *testing.T) {
	pool := newPool(t)
	exec(t, pool, `INSERT INTO roles (name) VALUES ('security')`)
	err := Sync(context.Background(), pool)
	if err == nil || !strings.Contains(err.Error(), `"security"`) {
		t.Fatalf("Sync = %v, want a refusal that names the role", err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM roles").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d roles after a refused sync (%v), want only the custom one", n, err)
	}
}

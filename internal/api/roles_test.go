package api

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestEveryAdminRouteNamesItsPermission keeps the admin gate closed by
// default: an /api/admin route with no entry in adminOperations is refused
// for everyone, and this says so before it ships.
func TestEveryAdminRouteNamesItsPermission(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var admin []string
	for path, item := range doc.Paths {
		for _, op := range item {
			// /api/groups/ is the group owners' way in and /api/home a home's
			// settings, checked by the same middleware.
			if (strings.HasPrefix(path, "/api/admin/") || strings.HasPrefix(path, "/api/groups/") || strings.HasPrefix(path, "/api/home")) && op.OperationID != "" {
				admin = append(admin, strings.ToUpper(op.OperationID[:1])+op.OperationID[1:])
			}
		}
	}
	if len(admin) == 0 {
		t.Fatal("no admin routes found; the check would pass on nothing")
	}
	for _, op := range admin {
		if _, ok := adminOperations[op]; !ok {
			t.Errorf("admin operation %s names no permission in adminOperations", op)
		}
	}
	for op := range adminOperations {
		if !slices.Contains(admin, op) {
			t.Errorf("adminOperations names %s, which is not an /api/admin operation", op)
		}
	}
}

func TestAdminRoutesRefuseWhoeverLacksThePermission(t *testing.T) {
	s, pool := authServer(t)
	hugo := signIn(t, s, "github", "hugo")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'admin' AND u.display_name = 'Hugo Hale'`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/admin/roles", "/api/admin/permissions", "/api/admin/roles/00000000-0000-4000-8000-000000000000"} {
		rec := call(s, http.MethodGet, path)
		if got := decode[Error](t, rec); rec.Code != http.StatusUnauthorized || got.Error != "unauthenticated" {
			t.Errorf("GET %s signed out = %d %+v", path, rec.Code, got)
		}
		rec = call(s, http.MethodGet, path, signIn(t, s, "microsoft", "alice"))
		if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" ||
			got.Message != "Denied: no role assigned to this person gives roles.read." {
			t.Errorf("GET %s with no role = %d %+v", path, rec.Code, got)
		}
		rec = call(s, http.MethodGet, path, hugo)
		if got := decode[Error](t, rec); rec.Code != http.StatusForbidden ||
			got.Message != "Denied: admin permissions count only in a session signed in with a company account." {
			t.Errorf("GET %s in a GitHub session = %d %+v", path, rec.Code, got)
		}
	}
}

func TestAnAdminRouteThatNamesNoPermissionIsRefusedForEveryone(t *testing.T) {
	s, _ := authServer(t)
	need := adminOperations["ListRoles"]
	delete(adminOperations, "ListRoles")
	t.Cleanup(func() { adminOperations["ListRoles"] = need })
	rec := call(s, http.MethodGet, "/api/admin/roles", signIn(t, s, "microsoft", "carol"))
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Message != "Denied: this action is not open to anyone yet." {
		t.Errorf("an admin on a route with no permission named = %d %+v", rec.Code, got)
	}
}

func TestListRolesShowsWhatEachRoleGivesAndWhereItComesFrom(t *testing.T) {
	s, pool := authServer(t)
	if _, err := pool.Exec(context.Background(), `
		WITH r AS (INSERT INTO roles (name, description, permissions_json) VALUES ('team_lead', 'Leads a team', '["groups.members.manage"]') RETURNING id)
		INSERT INTO role_parents (role_id, parent_role_id) SELECT r.id, v.id FROM r, roles v WHERE v.name = 'viewer'`); err != nil {
		t.Fatal(err)
	}
	erin := signIn(t, s, "microsoft", "erin") // auditor, which inherits roles.read from viewer
	rec := call(s, http.MethodGet, "/api/admin/roles", erin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/admin/roles = %d %s", rec.Code, rec.Body)
	}
	got := decode[struct{ Roles []Role }](t, rec).Roles
	var names []string
	byName := map[string]Role{}
	for _, r := range got {
		names = append(names, r.Name)
		byName[r.Name] = r
	}
	want := []string{"viewer", "auditor", "command_auditor", "helpdesk", "security", "finance", "policy_admin",
		"approver", "compliance", "privacy_officer", "admin", "team_lead"}
	if !slices.Equal(names, want) {
		t.Fatalf("roles = %q\nwant    %q", names, want)
	}

	admin := byName["admin"]
	var parents []string
	for _, p := range admin.Parents {
		parents = append(parents, p.Name)
		if p.Id != byName[p.Name].Id {
			t.Errorf("parent %s has id %s, want %s", p.Name, p.Id, byName[p.Name].Id)
		}
	}
	if !admin.Builtin || admin.Version != 1 || !slices.Equal(parents, []string{"approver", "finance", "helpdesk", "policy_admin", "security"}) {
		t.Errorf("admin = builtin %v, version %d, parents %q", admin.Builtin, admin.Version, parents)
	}
	if !slices.IsSorted(admin.Permissions) || !slices.Contains(admin.Permissions, "roles.manage") || slices.Contains(admin.Permissions, "users.suspend") {
		t.Errorf("admin's own permissions = %q", admin.Permissions)
	}
	from := map[string][]string{}
	var order []string
	for _, e := range admin.Effective {
		from[e.Permission] = e.From
		order = append(order, e.Permission)
	}
	if !slices.IsSorted(order) || !slices.Equal(from["users.suspend"], []string{"helpdesk"}) ||
		!slices.Equal(from["roles.manage"], []string{"admin"}) || !slices.Equal(from["ops.logs.read"], []string{"admin", "security"}) ||
		from["command_audit.read"] != nil {
		t.Errorf("admin's effective permissions: users.suspend from %q, roles.manage from %q, ops.logs.read from %q, command_audit.read from %q",
			from["users.suspend"], from["roles.manage"], from["ops.logs.read"], from["command_audit.read"])
	}

	lead := byName["team_lead"]
	if lead.Builtin || lead.Description != "Leads a team" || len(lead.Parents) != 1 || lead.Parents[0].Name != "viewer" ||
		!slices.Equal(lead.Permissions, []string{"groups.members.manage"}) || len(lead.Effective) != len(byName["viewer"].Effective)+1 {
		t.Errorf("team_lead = %+v", lead)
	}

	// One role, by id.
	one := call(s, http.MethodGet, "/api/admin/roles/"+lead.Id.String(), erin)
	if got := decode[Role](t, one); one.Code != http.StatusOK || got.Name != "team_lead" || len(got.Effective) != len(lead.Effective) {
		t.Errorf("GET role = %d %+v", one.Code, got)
	}
	missing := call(s, http.MethodGet, "/api/admin/roles/00000000-0000-4000-8000-000000000000", erin)
	if got := decode[Error](t, missing); missing.Code != http.StatusNotFound || got.Error != "not_found" {
		t.Errorf("GET a role that does not exist = %d %+v", missing.Code, got)
	}
	if bad := call(s, http.MethodGet, "/api/admin/roles/not-an-id", erin); bad.Code != http.StatusBadRequest {
		t.Errorf("GET a role with a malformed id = %d", bad.Code)
	}
}

func TestListPermissionsReturnsTheCatalogueByCategory(t *testing.T) {
	s, _ := authServer(t)
	rec := call(s, http.MethodGet, "/api/admin/permissions", signIn(t, s, "microsoft", "erin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/admin/permissions = %d %s", rec.Code, rec.Body)
	}
	got := decode[struct{ Categories []PermissionCategory }](t, rec).Categories
	total := 0
	scopeable := map[string]bool{}
	for _, c := range got {
		if len(c.Permissions) == 0 {
			t.Errorf("category %q is empty", c.Name)
		}
		for _, p := range c.Permissions {
			total++
			scopeable[p.Name] = p.Scopeable
			if p.Description == "" {
				t.Errorf("%s has no description", p.Name)
			}
		}
	}
	if len(got) != 18 || got[0].Name != "System" || total != 68 {
		t.Errorf("%d categories starting with %q, %d permissions; want 18, System, 68", len(got), got[0].Name, total)
	}
	if scopeable["roles.manage"] || !scopeable["users.suspend"] {
		t.Errorf("scopeable: roles.manage %v, users.suspend %v", scopeable["roles.manage"], scopeable["users.suspend"])
	}
}

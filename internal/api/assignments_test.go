package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// userID is the id of a person who has signed in.
func userID(t *testing.T, pool *pgxpool.Pool, name string) (id string) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM users WHERE display_name = $1", name).Scan(&id); err != nil {
		t.Fatalf("user %s: %v", name, err)
	}
	return id
}

func TestAnAdminGivesARoleAndTheListShowsIt(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	helpdesk := roleNamed(t, s, carol, "helpdesk")
	body := `{"role_id":"` + helpdesk.Id.String() + `","principal_type":"user","principal_id":"` + userID(t, pool, "Alice Adams") +
		`","scope":{"type":"cost_centres","values":["CC-300"]},"expires_at":"2099-01-01T00:00:00Z","reason":"Covers the desk"}`
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", body, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	got := decode[RoleAssignment](t, rec)
	if got.Role.Name != "helpdesk" || got.Role.Id != helpdesk.Id || got.PrincipalType != "user" || got.PrincipalName != "Alice Adams" ||
		got.Scope.Type != "cost_centres" || got.Scope.Values == nil || !slices.Equal(*got.Scope.Values, []string{"CC-300"}) ||
		got.ExpiresAt == nil || got.ExpiresAt.Year() != 2099 || got.Reason != "Covers the desk" || got.Status != "active" ||
		got.CreatedBy == nil || got.CreatedBy.String() != userID(t, pool, "Carol Clark") {
		t.Errorf("created assignment = %+v", got)
	}
	me := decode[struct{ Permissions []string }](t, call(s, http.MethodGet, "/api/me", alice))
	if !slices.Contains(me.Permissions, "users.suspend") {
		t.Errorf("Alice's permissions after the assignment: %q", me.Permissions)
	}

	rec = call(s, http.MethodGet, "/api/admin/role-assignments", signIn(t, s, "microsoft", "erin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	list := decode[struct{ Assignments []RoleAssignment }](t, rec).Assignments
	last := list[len(list)-1]
	if last.Id != got.Id || last.Role.Name != "helpdesk" || last.Scope.Type != "cost_centres" {
		t.Errorf("the newest listed assignment = %+v", last)
	}
	// The mock cast's roles came from ROLE_MAP: Entra groups, global, nobody's doing.
	if first := list[0]; len(list) < 2 || first.PrincipalType != "entra_group" || first.Scope.Type != "global" || first.Scope.Values != nil ||
		first.CreatedBy != nil || first.ExpiresAt != nil || first.Status != "active" {
		t.Errorf("an imported assignment = %+v", list[0])
	}
}

func TestGivingARoleAnswersEachRefusalWithItsOwnCode(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "alice")
	alice, self := userID(t, pool, "Alice Adams"), userID(t, pool, "Carol Clark")
	give := func(role, to string) string {
		return `{"role_id":"` + roleNamed(t, s, carol, role).Id.String() + `","principal_type":"user","principal_id":"` + to + `","scope":{"type":"global"}}`
	}
	before := count(t, pool, "role_assignments")
	for _, c := range []struct {
		why, body, code string
		status          int
		who             *http.Cookie
	}{
		{"a person who does not exist", give("helpdesk", "00000000-0000-4000-8000-000000000000"), "invalid", http.StatusUnprocessableEntity, carol},
		{"themselves", give("helpdesk", self), "forbidden", http.StatusForbidden, carol},
		{"a role with more than they hold", give("auditor", alice), "forbidden", http.StatusForbidden, carol},
		{"a broken body", `{"role_id":`, "bad_request", http.StatusBadRequest, carol},
		{"someone who may read roles but not assign them", give("viewer", alice), "forbidden", http.StatusForbidden, signIn(t, s, "microsoft", "erin")},
	} {
		rec := send(s, http.MethodPost, "/api/admin/role-assignments", c.body, c.who)
		if got := decode[Error](t, rec); rec.Code != c.status || got.Error != c.code || got.Message == "" {
			t.Errorf("%s = %d %+v, want %d %s", c.why, rec.Code, got, c.status, c.code)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", give("helpdesk", alice), carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "step_up_required" {
		t.Errorf("with an old sign-in = %d %+v", rec.Code, got)
	}
	if after := count(t, pool, "role_assignments"); after != before {
		t.Errorf("refused requests left %d assignments, want %d", after, before)
	}
}

// A group can give the admin role, so leaving it is guarded as an assignment is.
func TestAGroupChangeCannotTakeTheAdminRoleFromTheLastAdmins(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	var top, under string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Platform') RETURNING id::text`).Scan(&top); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Platform on call') RETURNING id::text`).Scan(&under); err != nil {
		t.Fatal(err)
	}
	daveID, erinID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Erin Evans")
	for _, stmt := range []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM role_assignments`, nil}, // the cast's admins
		{`INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'iglu_group', $1 FROM roles WHERE name = 'admin'`, []any{top}},
		{`INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, []any{under, top}},
		{`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, []any{under, daveID}},
		{`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, []any{top, daveID, under, erinID}},
	} {
		if _, err := pool.Exec(t.Context(), stmt.sql, stmt.args...); err != nil {
			t.Fatal(err)
		}
	}
	member := "/api/admin/groups/" + under + "/members/" + erinID
	for what, req := range map[string][3]string{
		"removing the member":     {http.MethodDelete, member, ""},
		"moving their group away": {http.MethodPatch, "/api/admin/groups/" + under, `{"name":"Platform on call","owners":["` + daveID + `"],"parents":[],"version":1}`},
		"deleting their group":    {http.MethodDelete, "/api/admin/groups/" + under, ""},
	} {
		if rec := send(s, req[0], req[1], req[2], dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "min_admins" {
			t.Errorf("%s = %d %s", what, rec.Code, rec.Body)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) SELECT $1, id FROM users WHERE id = $2 ON CONFLICT DO NOTHING`, top, erinID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodDelete, member, "", dave); rec.Code != http.StatusNoContent {
		t.Errorf("removing someone who stays an admin = %d %s", rec.Code, rec.Body)
	}
}

func TestAnAdminTakesARoleAwayButNotFromTheLastAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "lucy") // the other admin of the mock cast
	body := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"user","principal_id":"` +
		userID(t, pool, "Alice Adams") + `","scope":{"type":"global"}}`
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", body, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	path := "/api/admin/role-assignments/" + decode[RoleAssignment](t, rec).Id.String()

	erin := signIn(t, s, "microsoft", "erin")
	if got := decode[Error](t, call(s, http.MethodDelete, path, erin)); got.Message != "Denied: no role assigned to this person gives roles.assign." {
		t.Errorf("an auditor removing an assignment: %+v", got)
	}
	if rec := call(s, http.MethodDelete, path, carol); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if got := decode[Error](t, call(s, http.MethodDelete, path, carol)); got.Error != "not_found" {
		t.Errorf("DELETE again: %+v", got)
	}
	me := decode[struct{ Permissions []string }](t, call(s, http.MethodGet, "/api/me", alice))
	if len(me.Permissions) != 0 {
		t.Errorf("Alice's permissions after the removal: %q", me.Permissions)
	}

	// The cast's admins hold the role through one Entra group: Carol is in
	// it, so it is her own; for anyone else it holds two of the admins.
	var admins string
	if err := pool.QueryRow(t.Context(), `SELECT a.id::text FROM role_assignments a JOIN roles r ON r.id = a.role_id WHERE r.name = 'admin'`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	rec = call(s, http.MethodDelete, "/api/admin/role-assignments/"+admins, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" {
		t.Errorf("an admin removing the admins' own group = %d %+v", rec.Code, got)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'admin' AND u.display_name = 'Alice Adams'`); err != nil {
		t.Fatal(err)
	}
	rec = call(s, http.MethodDelete, "/api/admin/role-assignments/"+admins, alice)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "min_admins" {
		t.Errorf("removing the group of two of three admins = %d %+v", rec.Code, got)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if got := decode[Error](t, call(s, http.MethodDelete, path, carol)); got.Error != "step_up_required" {
		t.Errorf("DELETE with no recent sign-in: %+v", got)
	}
}

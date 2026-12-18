package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

func TestARoleIsGivenToAnIgluGroupThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Desk","owners":[%q]}`, carolID), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
	}
	desk := decode[Group](t, rec).Id.String()
	give := func(group string) string {
		return `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"iglu_group","principal_id":"` + group + `","scope":{"type":"global"}}`
	}
	members := "/api/admin/groups/" + desk + "/members"
	if rec := send(s, http.MethodPost, members, fmt.Sprintf(`{"users":[%q,%q]}`, daveID, carolID), carol); rec.Code != http.StatusNoContent {
		t.Fatalf("POST members = %d %s", rec.Code, rec.Body)
	}

	// Nobody gives a role to a group they are in, or to the group that holds everyone.
	var everyone string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM groups WHERE is_builtin").Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]int{give(desk): http.StatusForbidden, give(everyone): http.StatusUnprocessableEntity,
		give("00000000-0000-4000-8000-000000000000"): http.StatusUnprocessableEntity, give("desk"): http.StatusUnprocessableEntity} {
		if rec := send(s, http.MethodPost, "/api/admin/role-assignments", body, carol); rec.Code != want {
			t.Errorf("POST %s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := send(s, http.MethodDelete, members+"/"+carolID, "", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE member = %d %s", rec.Code, rec.Body)
	}

	rec = send(s, http.MethodPost, "/api/admin/role-assignments", give(desk), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	if got := decode[RoleAssignment](t, rec); got.PrincipalType != "iglu_group" || got.PrincipalId != desk || got.PrincipalName != "Desk" {
		t.Errorf("created assignment = %+v", got)
	}
	list := decode[struct{ Assignments []RoleAssignment }](t, call(s, http.MethodGet, "/api/admin/role-assignments", carol)).Assignments
	if last := list[len(list)-1]; last.PrincipalType != "iglu_group" || last.PrincipalName != "Desk" {
		t.Errorf("the newest listed assignment = %+v", last)
	}
	me := decode[struct{ Permissions []string }](t, call(s, http.MethodGet, "/api/me", dave))
	if !slices.Contains(me.Permissions, "users.suspend") {
		t.Errorf("a member's permissions: %q", me.Permissions)
	}

	// The group stays while it holds the role.
	rec = send(s, http.MethodDelete, "/api/admin/groups/"+desk, "", carol)
	if rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "has_roles" {
		t.Errorf("DELETE group = %d %s", rec.Code, rec.Body)
	}
}

func TestStaffingAGroupThatHoldsARoleNeedsWhatGivingTheRoleNeeds(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages groups and members, gives no roles
	signIn(t, s, "microsoft", "dave")
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	create := func(name string) string {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":%q,"owners":[%q]}`, name, carolID), carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
		}
		return decode[Group](t, rec).Id.String()
	}
	tech, other := create("Technology"), create("Other")
	desk := "/api/admin/groups/" + tech
	add := fmt.Sprintf(`{"users":[%q]}`, daveID)
	list := `{"format":"list","text":"dave@firm.example","apply":true}`
	link := `{"provider":"microsoft","ref":"0F1E2D3C-4B5A-4978-8695-A4B3C2D1E0F1"}`
	nest := fmt.Sprintf(`{"version":1,"parents":[%q]}`, tech)
	steps := []struct{ method, path, body string }{
		{http.MethodPost, desk + "/members", add},
		{http.MethodPost, desk + "/members/import", list},
		{http.MethodPost, desk + "/external-links", link},
		{http.MethodPatch, "/api/admin/groups/" + other, nest},
	}

	body := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"iglu_group","principal_id":"` + tech + `","scope":{"type":"global"}}`
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", body, carol); rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	for _, step := range steps {
		rec := send(s, step.method, step.path, step.body, frank)
		if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "forbidden" {
			t.Errorf("without roles.assign, %s %s = %d %s", step.method, step.path, rec.Code, rec.Body)
		}
	}
	// What gives nobody the role stays open: a preview, a GitHub team, taking people out.
	for _, step := range []struct{ method, path, body string }{
		{http.MethodPost, desk + "/members/import", `{"format":"list","text":"dave@firm.example"}`},
		{http.MethodPost, desk + "/external-links", `{"provider":"github","ref":"4242"}`},
		{http.MethodPatch, desk, `{"version":1,"description":"Holds the helpdesk role"}`},
	} {
		if rec := send(s, step.method, step.path, step.body, frank); rec.Code >= 300 {
			t.Errorf("%s %s = %d %s", step.method, step.path, rec.Code, rec.Body)
		}
	}
	if n := count(t, pool, "group_members"); n != 0 {
		t.Errorf("members after the refusals = %d", n)
	}
	// Someone who could give the role does all four; nobody adds themselves.
	if rec := send(s, http.MethodPost, desk+"/members", fmt.Sprintf(`{"users":[%q,%q]}`, daveID, carolID), carol); rec.Code != http.StatusForbidden {
		t.Errorf("an admin adds themselves: %d %s", rec.Code, rec.Body)
	}
	mine := create("Carol's")
	if rec := send(s, http.MethodPost, "/api/admin/groups/"+mine+"/members", fmt.Sprintf(`{"users":[%q]}`, carolID), carol); rec.Code != http.StatusNoContent {
		t.Fatalf("POST members = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/groups/"+mine, nest, carol); rec.Code != http.StatusForbidden {
		t.Errorf("an admin nests their own group: %d %s", rec.Code, rec.Body)
	}
	for _, step := range steps {
		if rec := send(s, step.method, step.path, step.body, carol); rec.Code >= 300 {
			t.Errorf("an admin, %s %s = %d %s", step.method, step.path, rec.Code, rec.Body)
		}
	}
}

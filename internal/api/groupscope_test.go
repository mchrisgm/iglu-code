package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

func TestARoleScopedToAGroupActsOnItsPeopleAndGroupsOnly(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	for _, who := range []string{"bob", "nina", "alice"} {
		signIn(t, s, "microsoft", who)
	}
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	bobID, ninaID, aliceID := userID(t, pool, "Bob Brown"), userID(t, pool, "Nina Nash"), userID(t, pool, "Alice Adams")
	create := func(name string, parents ...string) string {
		t.Helper()
		under := ""
		if len(parents) > 0 {
			under = fmt.Sprintf(`,"parents":[%q]`, parents[0])
		}
		rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":%q,"owners":[%q]%s}`, name, carolID, under), carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
		}
		return decode[Group](t, rec).Id.String()
	}
	tech := create("Technology")
	desk := create("Desk", tech)
	night := create("Night desk", desk)
	for group, who := range map[string]string{desk: bobID, night: ninaID, tech: aliceID} {
		if rec := send(s, http.MethodPost, "/api/admin/groups/"+group+"/members", fmt.Sprintf(`{"users":[%q]}`, who), carol); rec.Code != http.StatusNoContent {
			t.Fatalf("POST members = %d %s", rec.Code, rec.Body)
		}
	}
	body := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"user","principal_id":"` + daveID +
		`","scope":{"type":"groups","group_ids":["` + desk + `"],"include_descendants":true}}`
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", body, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST assignment = %d %s", rec.Code, rec.Body)
	}
	if got := decode[RoleAssignment](t, rec).Scope; got.Type != "groups" || got.GroupIds == nil || len(*got.GroupIds) != 1 || (*got.GroupIds)[0].String() != desk ||
		got.IncludeDescendants == nil || !*got.IncludeDescendants {
		t.Errorf("scope = %+v", got)
	}

	// The lists open, showing what the scope reaches.
	var names []string
	for _, g := range decode[struct{ Groups []Group }](t, call(s, http.MethodGet, "/api/admin/groups", dave)).Groups {
		names = append(names, g.Name)
	}
	if !slices.Equal(names, []string{"Desk", "Night desk"}) {
		t.Errorf("groups Dave sees = %v", names)
	}
	rec = call(s, http.MethodGet, "/api/admin/users", dave)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET users = %d %s", rec.Code, rec.Body)
	}
	names = nil
	for _, u := range decode[struct{ Users []AdminUser }](t, rec).Users {
		names = append(names, u.Name)
		if !u.CanSuspend {
			t.Errorf("%s listed but not suspendable", u.Name)
		}
	}
	if !slices.Equal(names, []string{"Bob Brown", "Nina Nash"}) {
		t.Errorf("people Dave sees = %v", names)
	}
	if rec := call(s, http.MethodGet, "/api/admin/groups/"+tech, dave); rec.Code != http.StatusForbidden {
		t.Errorf("the group above = %d", rec.Code)
	}
	for who, want := range map[string]int{ninaID: http.StatusNoContent, aliceID: http.StatusForbidden} {
		if rec := send(s, http.MethodPost, "/api/admin/users/"+who+"/suspend", "", dave); rec.Code != want {
			t.Errorf("suspend %s = %d %s, want %d", who, rec.Code, rec.Body, want)
		}
	}
}

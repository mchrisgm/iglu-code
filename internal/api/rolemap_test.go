package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func TestReadersOfRolesLearnWhenTheRoleMapNoLongerMatches(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads roles
	const roleMap = "/api/admin/role-map"
	differs := func(want bool) {
		t.Helper()
		rec := call(s, http.MethodGet, roleMap, erin)
		if got := decode[struct{ Differs *bool }](t, rec); rec.Code != http.StatusOK || got.Differs == nil || *got.Differs != want {
			t.Errorf("GET %s = %d %s, want differs %v", roleMap, rec.Code, rec.Body, want)
		}
	}
	differs(false) // this server was started without ROLE_MAP

	entries, err := roles.ParseRoleMap(mock.RoleMap())
	if err != nil {
		t.Fatal(err)
	}
	s.roles.RoleMap = entries
	differs(false)
	if _, err := pool.Exec(context.Background(), "DELETE FROM role_assignments WHERE role_id = (SELECT id FROM roles WHERE name = 'finance')"); err != nil {
		t.Fatal(err)
	}
	differs(true)

	alice := signIn(t, s, "microsoft", "alice") // no role
	rec := call(s, http.MethodGet, roleMap, alice)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" {
		t.Errorf("someone with no role = %d %+v", rec.Code, got)
	}
}

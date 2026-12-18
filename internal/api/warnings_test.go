package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestTheAdminAreaWarnsWhenTooFewPeopleHoldAdmin(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the mock cast's only admin
	dave := signIn(t, s, "microsoft", "dave")   // no role
	if code := call(s, http.MethodGet, "/api/admin/warnings", dave).Code; code != http.StatusForbidden {
		t.Errorf("someone without roles.read = %d, want 403", code)
	}
	got := call(s, http.MethodGet, "/api/admin/warnings", carol).Body.String()
	if !strings.Contains(got, `"code":"few_admins"`) || !strings.Contains(got, "Only 1 person holds the admin role") {
		t.Errorf("one admin: %s", got)
	}
	signIn(t, s, "microsoft", "lucy")
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'admin' AND u.display_name = 'Lucy Lopez'`); err != nil {
		t.Fatal(err)
	}
	if got := call(s, http.MethodGet, "/api/admin/warnings", carol).Body.String(); got != `{"warnings":[]}`+"\n" {
		t.Errorf("two admins: %q", got)
	}
}

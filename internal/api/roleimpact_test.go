package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAnAdminPreviewsWhatARoleChangeWouldDo(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "alice")
	viewer := roleNamed(t, s, carol, "viewer")
	lead := made(t, s, carol, `{"name":"team_lead","permissions":["groups.members.manage"],"parents":["`+viewer.Id.String()+`"]}`)
	rec := send(s, http.MethodPost, "/api/admin/role-assignments",
		`{"role_id":"`+lead.Id.String()+`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"global"}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving the role = %d %s", rec.Code, rec.Body)
	}
	// Looking is not changing: it needs no recent sign-in.
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = NULL`); err != nil {
		t.Fatal(err)
	}
	impact := "/api/admin/roles/" + lead.Id.String() + "/impact"

	rec = call(s, http.MethodGet, impact+"?permissions=access_requests.decide&permissions=users.read&parents="+viewer.Id.String(), carol)
	got := decode[RoleImpact](t, rec)
	if rec.Code != http.StatusOK || got.People != 1 || !slices.Equal(got.Gained, []string{"access_requests.decide"}) || !slices.Equal(got.Lost, []string{"groups.members.manage"}) {
		t.Errorf("impact = %d %+v, want 1 person, + access_requests.decide, - groups.members.manage", rec.Code, got)
	}

	// With nothing named, the role would give nothing. Lists are never null.
	rec = call(s, http.MethodGet, impact, carol)
	got = decode[RoleImpact](t, rec)
	if rec.Code != http.StatusOK || got.Gained == nil || len(got.Gained) != 0 || len(got.Lost) != 8 {
		t.Errorf("impact of emptying it = %d %s", rec.Code, rec.Body)
	}

	for _, c := range []struct {
		why, path, code string
		status          int
	}{
		{"a built-in role", "/api/admin/roles/" + viewer.Id.String() + "/impact", "builtin_role", http.StatusConflict},
		{"a role that does not exist", "/api/admin/roles/00000000-0000-4000-8000-000000000000/impact", "not_found", http.StatusNotFound},
		{"a permission that does not exist", impact + "?permissions=igloos.fly", "invalid", http.StatusUnprocessableEntity},
		{"a cycle", impact + "?parents=" + lead.Id.String(), "invalid", http.StatusUnprocessableEntity},
		{"more permissions than there are", impact + strings.Replace(strings.Repeat("&permissions=users.read", 201), "&", "?", 1), "invalid", http.StatusUnprocessableEntity},
		{"more parents than make sense", impact + strings.Replace(strings.Repeat("&parents="+viewer.Id.String(), 51), "&", "?", 1), "invalid", http.StatusUnprocessableEntity},
	} {
		rec := call(s, http.MethodGet, c.path, carol)
		if got := decode[Error](t, rec); rec.Code != c.status || got.Error != c.code {
			t.Errorf("%s = %d %+v, want %d %s", c.why, rec.Code, got, c.status, c.code)
		}
	}

	erin := signIn(t, s, "microsoft", "erin") // auditor: reads roles, cannot manage them
	rec = call(s, http.MethodGet, impact, erin)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" {
		t.Errorf("an auditor previewing = %d %+v", rec.Code, got)
	}
}

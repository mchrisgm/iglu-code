package api

import (
	"net/http"
	"slices"
	"strconv"
	"testing"
)

// made creates a custom role as who and returns it.
func made(t *testing.T, s *Server, who *http.Cookie, body string) Role {
	t.Helper()
	rec := send(s, http.MethodPost, "/api/admin/roles", body, who)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/roles %s = %d %s", body, rec.Code, rec.Body)
	}
	return decode[Role](t, rec)
}

func TestAnAdminChangesACustomRole(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	viewer := roleNamed(t, s, carol, "viewer")
	lead := made(t, s, carol, `{"name":"team_lead","description":"Leads a team","permissions":["groups.members.manage"]}`)

	rec := send(s, http.MethodPatch, "/api/admin/roles/"+lead.Id.String(),
		`{"version":1,"permissions":["access_requests.decide"],"parents":["`+viewer.Id.String()+`"]}`, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	got := decode[Role](t, rec)
	if got.Id != lead.Id || got.Name != "team_lead" || got.Description != "Leads a team" || got.Version != 2 ||
		!slices.Equal(got.Permissions, []string{"access_requests.decide"}) || len(got.Parents) != 1 || got.Parents[0].Name != "viewer" {
		t.Errorf("changed role = %+v", got)
	}
	if stored := roleNamed(t, s, carol, "team_lead"); stored.Version != 2 || len(stored.Parents) != 1 {
		t.Errorf("stored role = %+v", stored)
	}
}

func TestChangeAndDeleteAnswerEachRefusalWithItsOwnCode(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	viewer := roleNamed(t, s, carol, "viewer")
	base := made(t, s, carol, `{"name":"base"}`)
	top := made(t, s, carol, `{"name":"top","parents":["`+base.Id.String()+`"]}`)
	before := count(t, pool, "roles")
	const nobody = "/api/admin/roles/00000000-0000-4000-8000-000000000000"
	at := func(r Role) string { return "/api/admin/roles/" + r.Id.String() }
	for _, c := range []struct {
		why, method, path, body, code string
		status                        int
	}{
		{"changing a role that does not exist", http.MethodPatch, nobody, `{"version":1}`, "not_found", http.StatusNotFound},
		{"changing with an old version", http.MethodPatch, at(base), `{"version":4,"description":"x"}`, "stale", http.StatusConflict},
		{"changing without a version", http.MethodPatch, at(base), `{"description":"x"}`, "stale", http.StatusConflict},
		{"changing a built-in role", http.MethodPatch, at(viewer), `{"version":` + strconv.Itoa(viewer.Version) + `,"description":"x"}`, "builtin_role", http.StatusConflict},
		{"taking another role's name", http.MethodPatch, at(base), `{"version":1,"name":"top"}`, "conflict", http.StatusConflict},
		{"making a cycle", http.MethodPatch, at(base), `{"version":1,"parents":["` + top.Id.String() + `"]}`, "invalid", http.StatusUnprocessableEntity},
		{"adding what the admin does not hold", http.MethodPatch, at(base), `{"version":1,"permissions":["command_audit.read"]}`, "forbidden", http.StatusForbidden},
		{"changing with a broken body", http.MethodPatch, at(base), `{"version":`, "bad_request", http.StatusBadRequest},
		{"changing with an id that is not one", http.MethodPatch, "/api/admin/roles/base", `{"version":1}`, "bad_request", http.StatusBadRequest},
		{"deleting a role that does not exist", http.MethodDelete, nobody, ``, "not_found", http.StatusNotFound},
		{"deleting a built-in role", http.MethodDelete, at(viewer), ``, "builtin_role", http.StatusConflict},
		{"deleting a role another inherits from", http.MethodDelete, at(base), ``, "in_use", http.StatusConflict},
	} {
		rec := send(s, c.method, c.path, c.body, carol)
		if got := decode[Error](t, rec); rec.Code != c.status || got.Error != c.code || got.Message == "" {
			t.Errorf("%s = %d %+v, want %d %s", c.why, rec.Code, got, c.status, c.code)
		}
	}
	if after := count(t, pool, "roles"); after != before {
		t.Errorf("refused requests left %d roles, want %d", after, before)
	}
	if got := roleNamed(t, s, carol, "base"); got.Version != 1 || got.Description != "" {
		t.Errorf("refused changes left base as %+v", got)
	}
}

func TestAnAdminDeletesACustomRole(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	lead := made(t, s, carol, `{"name":"team_lead"}`)
	path := "/api/admin/roles/" + lead.Id.String()
	if rec := call(s, http.MethodDelete, path, carol); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, path, carol); rec.Code != http.StatusNotFound {
		t.Errorf("GET after DELETE = %d, want 404", rec.Code)
	}
}

func TestChangingAndDeletingRolesNeedTheSameAsCreatingThem(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	lead := made(t, s, carol, `{"name":"team_lead"}`)
	path := "/api/admin/roles/" + lead.Id.String()
	erin := signIn(t, s, "microsoft", "erin")
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		rec := send(s, method, path, `{"version":1}`, erin)
		if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Message != "Denied: no role assigned to this person gives roles.manage." {
			t.Errorf("%s by an auditor = %d %+v", method, rec.Code, got)
		}
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodPatch, http.MethodDelete} {
		rec := send(s, method, path, `{"version":1}`, carol)
		if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "step_up_required" {
			t.Errorf("%s with an old sign-in = %d %+v", method, rec.Code, got)
		}
	}
	if got := roleNamed(t, s, carol, "team_lead"); got.Version != 1 {
		t.Errorf("the role changed anyway: %+v", got)
	}
}

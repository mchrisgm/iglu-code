package api

import (
	"net/http"
	"slices"
	"testing"
)

func TestTheAdminDirectoryListsAdminsAndSignsOneOutEverywhere(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/admins"
	carol := signIn(t, s, "microsoft", "carol") // admin through an Entra group
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	erinAgain := signIn(t, s, "microsoft", "erin")
	dave := signIn(t, s, "microsoft", "dave") // no role
	list := func() []Admin {
		t.Helper()
		rec := call(s, http.MethodGet, path, carol)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		return decode[struct{ Admins []Admin }](t, rec).Admins
	}

	got := list()
	// By name. Dave holds nothing and is not in it.
	if len(got) != 2 || got[0].Name != "Carol Clark" || got[1].Name != "Erin Evans" {
		t.Fatalf("admins = %+v, want Carol then Erin", got)
	}
	c := got[0]
	if c.UserId.String() != userID(t, pool, "Carol Clark") || c.Login != "carol@firm.example" || !slices.Equal(c.Providers, []ProviderID{"microsoft"}) ||
		c.AdminSessions != 1 || c.LastActiveAt == nil || len(c.Roles) != 1 {
		t.Fatalf("Carol = %+v", c)
	}
	if r := c.Roles[0]; r.Role.Name != "admin" || r.AssignmentId == nil || r.PrincipalType != "entra_group" || r.PrincipalId == nil ||
		r.Scope.Type != "global" || r.Eligible || !r.InEffect || r.ExpiresAt != nil || r.ActiveUntil != nil || !slices.Contains(r.Inherits, "helpdesk") {
		t.Errorf("Carol's role = %+v", r)
	}
	if e := got[1]; e.AdminSessions != 2 || e.Roles[0].Role.Name != "auditor" {
		t.Errorf("Erin = %+v", e)
	}

	// A role given to the person themselves names no group.
	signIn(t, s, "microsoft", "alice")
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-300"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	if a := list()[0]; a.Name != "Alice Adams" || len(a.Roles) != 1 || a.Roles[0].PrincipalType != "user" || a.Roles[0].PrincipalId != nil ||
		a.Roles[0].Scope.Values == nil || !slices.Equal(*a.Roles[0].Scope.Values, []string{"CC-300"}) {
		t.Errorf("Alice = %+v", a)
	}

	// Reading needs roles.read, signing someone out needs users.suspend.
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Errorf("with no role, GET = %d", rec.Code)
	}
	revoke := func(who *http.Cookie, user string) int {
		return send(s, http.MethodPost, path+"/"+user+"/revoke-sessions", "", who).Code
	}
	erinID := userID(t, pool, "Erin Evans")
	if code := revoke(erin, userID(t, pool, "Carol Clark")); code != http.StatusForbidden {
		t.Errorf("an auditor signing an admin out = %d, want 403", code)
	}
	if code := revoke(carol, "7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"); code != http.StatusNotFound {
		t.Errorf("signing out nobody = %d, want 404", code)
	}

	if code := revoke(carol, erinID); code != http.StatusNoContent {
		t.Fatalf("signing Erin out = %d, want 204", code)
	}
	for _, session := range []*http.Cookie{erin, erinAgain} {
		if rec := call(s, http.MethodGet, "/api/me", session); rec.Code != http.StatusUnauthorized {
			t.Errorf("a session of Erin's still answers: %d", rec.Code)
		}
	}
	if rec := call(s, http.MethodGet, "/api/me", dave); rec.Code != http.StatusOK {
		t.Errorf("someone else was signed out: %d", rec.Code)
	}
	// She still holds her role, with no session.
	if e := list()[2]; e.Name != "Erin Evans" || e.AdminSessions != 0 || e.LastActiveAt != nil {
		t.Errorf("Erin after = %+v", e)
	}
}

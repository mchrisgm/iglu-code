package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// canSignIn tries a mock sign-in and says whether it gave a session.
func canSignIn(t *testing.T, s *Server, code string) bool {
	t.Helper()
	start := call(s, http.MethodGet, "/auth/login/microsoft")
	loc, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	done := call(s, http.MethodGet, "/auth/callback/microsoft?code="+code+"&state="+url.QueryEscape(loc.Query().Get("state")), cookie(start, loginCookie))
	return cookie(done, sessionCookie) != nil
}

func TestHelpdeskSuspendsReinstatesAndSignsAPersonOut(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane") // helpdesk
	erin := signIn(t, s, "microsoft", "erin") // auditor
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	daveID := userID(t, pool, "Dave Diaz")
	do := func(who *http.Cookie, user, action string) int {
		return send(s, http.MethodPost, "/api/admin/users/"+user+"/"+action, "", who).Code
	}
	answers := func(session *http.Cookie) bool {
		return call(s, http.MethodGet, "/api/me", session).Code == http.StatusOK
	}

	for _, action := range []string{"suspend", "reinstate", "signout"} {
		if code := do(erin, daveID, action); code != http.StatusForbidden {
			t.Errorf("an auditor: %s = %d, want 403", action, code)
		}
		if code := do(jane, "7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11", action); code != http.StatusNotFound {
			t.Errorf("%s nobody = %d, want 404", action, code)
		}
	}
	if !answers(dave) {
		t.Fatal("a refusal ended Dave's session")
	}

	if code := do(jane, daveID, "signout"); code != http.StatusNoContent {
		t.Fatalf("signout = %d, want 204", code)
	}
	if answers(dave) || !answers(nina) {
		t.Errorf("after signout: dave answers %v (want false), nina %v (want true)", answers(dave), answers(nina))
	}
	dave = signIn(t, s, "microsoft", "dave") // signing out takes nothing else away

	if code := do(jane, daveID, "suspend"); code != http.StatusNoContent {
		t.Fatalf("suspend = %d, want 204", code)
	}
	if answers(dave) || !answers(nina) || canSignIn(t, s, "dave") {
		t.Error("a suspended person still has a session or can sign in, or someone else lost theirs")
	}
	if code := do(jane, daveID, "reinstate"); code != http.StatusNoContent {
		t.Fatalf("reinstate = %d, want 204", code)
	}
	if !canSignIn(t, s, "dave") {
		t.Error("a reinstated person cannot sign in")
	}

	// Not yourself, and not one of the last admins.
	rec := send(s, http.MethodPost, "/api/admin/users/"+userID(t, pool, "Jane Jones")+"/suspend", "", jane)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "yourself") {
		t.Errorf("suspending yourself = %d %s", rec.Code, rec.Body)
	}
	signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "lucy")
	rec = send(s, http.MethodPost, "/api/admin/users/"+userID(t, pool, "Lucy Lopez")+"/suspend", "", jane)
	if rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "min_admins" {
		t.Errorf("suspending one of two admins = %d %s", rec.Code, rec.Body)
	}

	// Someone a provider refused is not reinstated by hand.
	if _, err := pool.Exec(context.Background(), "UPDATE users SET status = 'suspended', suspended_reason = 'provider' WHERE id = $1::uuid", daveID); err != nil {
		t.Fatal(err)
	}
	if code := do(jane, daveID, "reinstate"); code != http.StatusConflict {
		t.Errorf("reinstating someone a provider refused = %d, want 409", code)
	}
	// Suspended by hand as well, they lose only that, and the admin reads why
	// they still cannot sign in.
	if _, err := pool.Exec(context.Background(), "UPDATE users SET suspended_reason = 'manual' WHERE id = $1::uuid", daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE identities SET status = 'disabled' WHERE user_id = $1::uuid AND provider = 'microsoft'", daveID); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, "/api/admin/users/"+daveID+"/reinstate", "", jane)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "signing in with Microsoft") {
		t.Errorf("reinstating someone Microsoft refuses = %d %s", rec.Code, rec.Body)
	}
}

func TestARoleForPartOfTheOrganisationReachesOnlyItsPeople(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "bob")  // CC-100
	signIn(t, s, "microsoft", "nina") // CC-700
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-100"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	do := func(user, action string) int {
		return send(s, http.MethodPost, "/api/admin/"+user+"/"+action, "", alice).Code
	}
	bob, nina := userID(t, pool, "Bob Brown"), userID(t, pool, "Nina Nash")
	for _, action := range []string{"users/%s/suspend", "users/%s/reinstate", "users/%s/signout", "admins/%s/revoke-sessions"} {
		path := strings.Split(action, "/%s/")
		if code := do(path[0]+"/"+nina, path[1]); code != http.StatusForbidden {
			t.Errorf("%s someone outside her cost centre = %d, want 403", path[1], code)
		}
		if code := do(path[0]+"/"+bob, path[1]); code != http.StatusNoContent {
			t.Errorf("%s someone inside her cost centre = %d, want 204", path[1], code)
		}
		// Nobody is in no cost centre, and she is not told whether they exist.
		if code := do(path[0]+"/7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11", path[1]); code != http.StatusForbidden {
			t.Errorf("%s nobody = %d, want 403", path[1], code)
		}
	}
}

func TestTheUsersListShowsWhatTheCallersRoleReaches(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane") // helpdesk
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads, does not suspend
	dave := signIn(t, s, "microsoft", "dave") // no role
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "nina")
	type page struct {
		Users []AdminUser
		More  bool
	}
	list := func(who *http.Cookie, query string, want ...string) []AdminUser {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/users"+query, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", query, rec.Code, rec.Body)
		}
		got := decode[page](t, rec)
		names := make([]string, len(got.Users))
		for i, u := range got.Users {
			names[i] = u.Name
		}
		if got.More || strings.Join(names, ", ") != strings.Join(want, ", ") {
			t.Fatalf("GET %s = %v (more %v), want %v", query, names, got.More, want)
		}
		return got.Users
	}

	got := list(jane, "", "Bob Brown", "Dave Diaz", "Erin Evans", "Jane Jones", "Nina Nash")
	bob := got[0]
	if bob.Id.String() != userID(t, pool, "Bob Brown") || bob.Status != "active" || bob.SuspendedBy != nil || deref(bob.CostCentre) != "CC-100" ||
		deref(bob.Department) != "Research" || deref(bob.JobTitle) != "Analyst" || bob.LastLoginAt == nil || !bob.CanSuspend ||
		len(bob.Accounts) != 1 || bob.Accounts[0].Provider != "microsoft" || bob.Accounts[0].Login != "bob@firm.example" || !bob.Accounts[0].Active {
		t.Errorf("Bob = %+v", bob)
	}
	if dave := got[1]; dave.CostCentre != nil || dave.SuspendedBy != nil {
		t.Errorf("Dave = %+v, want no cost centre", dave)
	}
	if got[3].CanSuspend {
		t.Error("Jane is offered to suspend herself")
	}
	for _, u := range list(erin, "", "Bob Brown", "Dave Diaz", "Erin Evans", "Jane Jones", "Nina Nash") {
		if u.CanSuspend {
			t.Errorf("an auditor is offered to suspend %s", u.Name)
		}
	}
	if rec := call(s, http.MethodGet, "/api/admin/users", dave); rec.Code != http.StatusForbidden {
		t.Errorf("with no role, GET = %d", rec.Code)
	}

	list(jane, "?q=NINA", "Nina Nash")
	list(jane, "?q=bob@firm", "Bob Brown")
	list(jane, "?status=suspended")
	if rec := send(s, http.MethodPost, "/api/admin/users/"+userID(t, pool, "Dave Diaz")+"/suspend", "", jane); rec.Code != http.StatusNoContent {
		t.Fatalf("suspend = %d", rec.Code)
	}
	if got := list(jane, "?status=suspended", "Dave Diaz"); got[0].Status != "suspended" || deref(got[0].SuspendedBy) != "person" {
		t.Errorf("Dave suspended = %+v", got[0])
	}
	list(jane, "?status=active&q=d") // Dave is the only match, and he is suspended
	if _, err := pool.Exec(context.Background(), "UPDATE users SET suspended_reason = 'provider' WHERE display_name = 'Dave Diaz'"); err != nil {
		t.Fatal(err)
	}
	if got := list(jane, "?q=dave", "Dave Diaz"); deref(got[0].SuspendedBy) != "provider" {
		t.Errorf("Dave suspended by a provider = %+v", got[0])
	}
	if rec := call(s, http.MethodGet, "/api/admin/users?status=gone", jane); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an unknown status = %d, want 422", rec.Code)
	}

	// A role for some cost centres lists the people in them and nobody else.
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	if rec := call(s, http.MethodGet, "/api/admin/users", alice); rec.Code != http.StatusForbidden {
		t.Errorf("Alice before her role, GET = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-100"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	if got := list(alice, "", "Bob Brown"); !got[0].CanSuspend {
		t.Error("Alice is not offered to suspend someone in her cost centre")
	}

	// A search text has a limit, and the list says when it is not everyone.
	long := strings.Repeat("a", 101)
	if _, err := pool.Exec(context.Background(), "INSERT INTO users (display_name) VALUES ($1)", long+"a"); err != nil {
		t.Fatal(err)
	}
	list(jane, "?q="+long[:100], long+"a")
	list(jane, "?q="+long)
	if _, err := pool.Exec(context.Background(), "INSERT INTO users (display_name) SELECT 'Zed ' || n FROM generate_series(1, 50) n"); err != nil {
		t.Fatal(err)
	}
	if got := decode[page](t, call(s, http.MethodGet, "/api/admin/users", jane)); len(got.Users) != 50 || !got.More {
		t.Errorf("with more than 50 people: %d listed, more %v", len(got.Users), got.More)
	}
}

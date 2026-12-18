package api

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestSomeoneActivatesAnEligibleRoleForAFewHours(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/me/role-activations"
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	holds := func() bool {
		t.Helper()
		return slices.Contains(decode[Me](t, call(s, http.MethodGet, "/api/me", alice)).Permissions, "users.suspend")
	}
	eligible := func(who *http.Cookie) []EligibleRole {
		t.Helper()
		rec := call(s, http.MethodGet, path, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		return decode[struct{ Roles []EligibleRole }](t, rec).Roles
	}

	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, GET = %d, want 401", rec.Code)
	}
	if rec := send(s, http.MethodPost, path, `{}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, POST = %d, want 401", rec.Code)
	}
	if got := eligible(alice); got == nil || len(got) != 0 {
		t.Errorf("with nothing to activate = %#v, want an empty list", got)
	}

	// Carol gives Alice the helpdesk role to switch on for up to two hours.
	helpdesk := roleNamed(t, s, carol, "helpdesk")
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+helpdesk.Id.String()+`","principal_type":"user","principal_id":"`+
		userID(t, pool, "Alice Adams")+`","scope":{"type":"global"},"eligible":true,"max_activation_hours":2}`, carol)
	given := decode[RoleAssignment](t, rec)
	if rec.Code != http.StatusCreated || !given.Eligible || given.MaxActivationHours == nil || *given.MaxActivationHours != 2 {
		t.Fatalf("giving an eligible role = %d %s", rec.Code, rec.Body)
	}
	if holds() {
		t.Fatal("the role counts before Alice activates it")
	}
	list := eligible(alice)
	if len(list) != 1 || list[0].AssignmentId != given.Id || list[0].Role.Name != "helpdesk" || list[0].Role.Id != helpdesk.Id ||
		list[0].Scope.Type != "global" || list[0].MaxHours != 2 || list[0].ActiveUntil != nil || list[0].ExpiresAt != nil {
		t.Fatalf("Alice's eligible roles = %+v", list)
	}
	activate := func(body string, who *http.Cookie) (int, string) {
		t.Helper()
		rec := send(s, http.MethodPost, path, body, who)
		if rec.Code == http.StatusCreated {
			return rec.Code, ""
		}
		got := decode[Error](t, rec)
		if got.Message == "" {
			t.Errorf("POST %s = %d with no message", body, rec.Code)
		}
		return rec.Code, got.Error
	}
	id := `"assignment_id":"` + given.Id.String() + `"`
	for _, c := range []struct {
		why, body string
		who       *http.Cookie
		status    int
		code      string
	}{
		{"no reason", `{` + id + `}`, alice, http.StatusUnprocessableEntity, "invalid"},
		{"too long", `{` + id + `,"reason":"On call","hours":3}`, alice, http.StatusUnprocessableEntity, "invalid"},
		{"someone else's role", `{` + id + `,"reason":"On call"}`, carol, http.StatusNotFound, "not_found"},
		{"a GitHub session", `{` + id + `,"reason":"On call"}`, signIn(t, s, "github", "hugo"), http.StatusForbidden, "forbidden"},
	} {
		if status, code := activate(c.body, c.who); status != c.status || code != c.code {
			t.Errorf("%s = %d %s, want %d %s", c.why, status, code, c.status, c.code)
		}
	}

	// Activating turns powers on, so it needs a recent sign-in like any admin change.
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, path, `{`+id+`,"reason":"On call"}`, alice)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "step_up_required" ||
		got.Details == nil || (*got.Details)["sign_in"] != "/auth/login/microsoft?fresh=true" {
		t.Errorf("with an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "role_activations"); n != 0 || holds() {
		t.Fatalf("refused requests left %d activations", n)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}

	rec = send(s, http.MethodPost, path, `{`+id+`,"reason":"On call","hours":1}`, alice)
	got := decode[EligibleRole](t, rec)
	if rec.Code != http.StatusCreated || got.AssignmentId != given.Id || got.ActiveUntil == nil {
		t.Fatalf("activate = %d %s", rec.Code, rec.Body)
	}
	if left := time.Until(*got.ActiveUntil); left < 59*time.Minute || left > time.Hour {
		t.Errorf("active for %s, want one hour", left)
	}
	if !holds() {
		t.Error("the activated role does not count")
	}
	// Admins are told; Alice is not told of her own activation.
	if got := notices(t, s, carol, ""); got.Unread != 1 || got.Notifications[0].Kind != "role.activated" {
		t.Errorf("Carol's notices = %+v", got)
	}
	if got := notices(t, s, alice, ""); got.Unread != 0 {
		t.Errorf("Alice's notices = %+v", got)
	}
	if list = eligible(alice); len(list) != 1 || list[0].ActiveUntil == nil {
		t.Errorf("while active, the list = %+v", list)
	}
	if status, code := activate(`{`+id+`,"reason":"Again"}`, alice); status != http.StatusConflict || code != "active" {
		t.Errorf("activating twice = %d %s, want 409 active", status, code)
	}

	// It ends by itself.
	if _, err := pool.Exec(t.Context(), `UPDATE role_activations SET activated_at = now() - interval '2 hours', expires_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	if holds() {
		t.Error("the role still counts after the activation ended")
	}
}

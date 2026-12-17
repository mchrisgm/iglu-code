package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// send sends a change with a JSON body the way a page of Iglu would.
func send(s *Server, method, target, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAnAdminCreatesACustomRole(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	viewer := roleNamed(t, s, carol, "viewer")
	rec := send(s, http.MethodPost, "/api/admin/roles",
		`{"name":"team_lead","description":"Leads a team","permissions":["groups.members.manage"],"parents":["`+viewer.Id.String()+`"]}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/admin/roles = %d %s", rec.Code, rec.Body)
	}
	got := decode[Role](t, rec)
	if got.Name != "team_lead" || got.Description != "Leads a team" || got.Builtin ||
		!slices.Equal(got.Permissions, []string{"groups.members.manage"}) ||
		len(got.Parents) != 1 || got.Parents[0].Name != "viewer" {
		t.Errorf("created role = %+v", got)
	}
	var inherited bool
	for _, e := range got.Effective {
		inherited = inherited || (e.Permission == "roles.read" && slices.Equal(e.From, []string{"viewer"}))
	}
	if !inherited {
		t.Errorf("the new role does not show roles.read from viewer: %+v", got.Effective)
	}
	if stored := roleNamed(t, s, carol, "team_lead"); stored.Id != got.Id {
		t.Errorf("listed id %s, created id %s", stored.Id, got.Id)
	}
}

func roleNamed(t *testing.T, s *Server, who *http.Cookie, name string) Role {
	t.Helper()
	rec := call(s, http.MethodGet, "/api/admin/roles", who)
	for _, r := range decode[struct{ Roles []Role }](t, rec).Roles {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no role named %s (GET = %d)", name, rec.Code)
	return Role{}
}

func TestCreateRoleAnswersEachRefusalWithItsOwnCode(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	before := count(t, pool, "roles")
	for _, c := range []struct {
		why, body, code, message string
		status                   int
	}{
		{"a bad name", `{"name":"Team Lead"}`, "invalid", "", http.StatusUnprocessableEntity},
		{"an unknown permission", `{"name":"team_lead","permissions":["igloos.fly"]}`, "invalid", "", http.StatusUnprocessableEntity},
		{"a taken name", `{"name":"viewer"}`, "conflict", `A role named "viewer" already exists.`, http.StatusConflict},
		{"more than the admin holds", `{"name":"snoop","permissions":["command_audit.read"]}`, "forbidden",
			"Denied: a role can give only what you hold yourself for the whole organisation. You do not hold: command_audit.read.", http.StatusForbidden},
		{"a body that is not JSON", `{"name":`, "bad_request", "The request could not be read.", http.StatusBadRequest},
		{"no body", ``, "bad_request", "The request could not be read.", http.StatusBadRequest},
	} {
		rec := send(s, http.MethodPost, "/api/admin/roles", c.body, carol)
		got := decode[Error](t, rec)
		if rec.Code != c.status || got.Error != c.code || (c.message != "" && got.Message != c.message) || got.Message == "" {
			t.Errorf("%s = %d %+v, want %d %s", c.why, rec.Code, got, c.status, c.code)
		}
	}
	if after := count(t, pool, "roles"); after != before {
		t.Errorf("refused requests left %d roles, want %d", after, before)
	}
}

func TestAChangeNeedsASignInInsideTheStepUpWindow(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	age := func(d *time.Duration) {
		t.Helper()
		var at *time.Time
		if d != nil {
			at = new(time.Now().Add(-*d))
		}
		if _, err := pool.Exec(context.Background(), `UPDATE sessions SET authenticated_at = $1`, at); err != nil {
			t.Fatal(err)
		}
	}
	create := func(name string) *httptest.ResponseRecorder {
		return send(s, http.MethodPost, "/api/admin/roles", `{"name":"`+name+`"}`, carol)
	}
	stale := func(why string, rec *httptest.ResponseRecorder) {
		t.Helper()
		got := decode[Error](t, rec)
		if rec.Code != http.StatusForbidden || got.Error != "step_up_required" ||
			got.Message != "Sign in again to confirm it's you, then try again." ||
			got.Details == nil || (*got.Details)["sign_in"] != "/auth/login/microsoft?fresh=true" {
			t.Errorf("%s = %d %+v, want 403 step_up_required", why, rec.Code, got)
		}
	}

	age(new(9 * time.Minute))
	if rec := create("nine_minutes"); rec.Code != http.StatusCreated {
		t.Errorf("9 minutes after signing in = %d %s, want 201", rec.Code, rec.Body)
	}
	before := count(t, pool, "roles")
	age(new(11 * time.Minute))
	stale("11 minutes after signing in", create("eleven_minutes"))
	age(nil)
	stale("a session with no sign-in time", create("no_time"))
	if after := count(t, pool, "roles"); after != before {
		t.Errorf("refused changes left %d roles, want %d", after, before)
	}
	if rec := call(s, http.MethodGet, "/api/admin/roles", carol); rec.Code != http.StatusOK {
		t.Errorf("reading with an old sign-in = %d, want 200", rec.Code)
	}

	// The window is the identity.step_up_window setting.
	s.stepUpWindow = func() time.Duration { return 20 * time.Minute }
	age(new(11 * time.Minute))
	if rec := create("wider_window"); rec.Code != http.StatusCreated {
		t.Errorf("11 minutes in with a 20-minute window = %d %s, want 201", rec.Code, rec.Body)
	}
}

func TestSomeoneWithoutThePermissionIsNotAskedToSignInAgain(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads roles, cannot manage them
	if _, err := pool.Exec(context.Background(), `UPDATE sessions SET authenticated_at = NULL`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/admin/roles", `{"name":"team_lead"}`, erin)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" ||
		got.Message != "Denied: no role assigned to this person gives roles.manage." {
		t.Errorf("an auditor creating a role = %d %+v", rec.Code, got)
	}
}

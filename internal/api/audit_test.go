package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// events lists the audit log as "action outcome actor target" lines, in order.
func events(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT action || ' ' || outcome || ' ' || coalesce(actor_user_id::text, '-') || ' ' ||
		coalesce(nullif(target_id, ''), '-') || ' ' || details_json::text FROM audit_events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		out = append(out, line)
	}
	return out
}

func TestSigningInAndOutIsAudited(t *testing.T) {
	s, pool := authServer(t)
	// A failed sign-in has no actor and keeps the provider's words out.
	call(s, http.MethodGet, "/auth/callback/microsoft?code=mallory")
	carol := signIn(t, s, "microsoft", "carol")
	carolID := userID(t, pool, "Carol Clark")
	if code := call(s, http.MethodPost, "/auth/logout", carol).Code; code != http.StatusNoContent {
		t.Fatalf("logout = %d", code)
	}
	got := events(t, pool)
	want := []string{
		`auth.login failure - - {"reason": "sign_in_failed"}`,
		"auth.login success " + carolID + " " + carolID + " {}",
		"auth.logout success " + carolID + " " + carolID + " {}",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The actor's roles, provider and session are kept; personal fields are sealed.
	var roles, provider, session string
	var display []byte
	if err := pool.QueryRow(context.Background(), `SELECT array_to_string(actor_roles, ','), auth_provider, session_id, actor_display_enc
		FROM audit_events WHERE action = 'auth.login' AND outcome = 'success'`).Scan(&roles, &provider, &session, &display); err != nil {
		t.Fatal(err)
	}
	if roles != "admin" || provider != "microsoft" || len(session) != 16 || len(display) == 0 || strings.Contains(string(display), "Carol") {
		t.Errorf("actor = roles %q provider %q session %q display %q", roles, provider, session, display)
	}
	if v, err := s.audit.Verify(context.Background()); err != nil || v.BrokenAt != 0 || v.Checked != 3 {
		t.Errorf("verify = %+v %v", v, err)
	}
}

func TestAdminActionsAreAudited(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane") // helpdesk
	signIn(t, s, "microsoft", "dave")
	janeID, daveID := userID(t, pool, "Jane Jones"), userID(t, pool, "Dave Diaz")
	for _, action := range []string{"signout", "suspend", "reinstate"} {
		if code := send(s, http.MethodPost, "/api/admin/users/"+daveID+"/"+action, "", jane).Code; code != http.StatusNoContent {
			t.Fatalf("%s = %d", action, code)
		}
	}
	// A refused action changes nothing and records nothing.
	erin := signIn(t, s, "microsoft", "erin")
	send(s, http.MethodPost, "/api/admin/users/"+daveID+"/suspend", "", erin)

	var admin []string
	for _, line := range events(t, pool) {
		if !strings.HasPrefix(line, "auth.") {
			admin = append(admin, line)
		}
	}
	want := []string{
		"user.sessions.revoke success " + janeID + " " + daveID + " {}",
		"user.suspend success " + janeID + " " + daveID + " {}",
		"user.reinstate success " + janeID + " " + daveID + " {}",
	}
	if strings.Join(admin, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(admin, "\n"), strings.Join(want, "\n"))
	}
}

func TestControlPlaneChangesAreAudited(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	signIn(t, s, "microsoft", "nina")
	carolID, frankID, nina := userID(t, pool, "Carol Clark"), userID(t, pool, "Frank Foster"), userID(t, pool, "Nina Nash")

	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"admins.min_admins","value":1}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("settings = %d %s", rec.Code, rec.Body)
	}
	group := decode[Group](t, send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Technology","owners":[%q]}`, carolID), carol))
	policy := decode[Policy](t, send(s, http.MethodPost, "/api/admin/policies", `{"name":"Developers","kind":"grant","fields":{"igloos.cores":8}}`, frank))
	if rec := send(s, http.MethodPost, "/api/admin/groups/"+group.Id.String()+"/policies", fmt.Sprintf(`{"policy":%q}`, policy.Id), frank); rec.Code != http.StatusNoContent {
		t.Fatalf("attach = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/admin/overrides/"+nina, `{"version":0,"reason":"Model training","fields":{"igloos.cores":16}}`, frank); rec.Code != http.StatusOK {
		t.Fatalf("override = %d %s", rec.Code, rec.Body)
	}

	var got []string
	for _, line := range events(t, pool) {
		if !strings.HasPrefix(line, "auth.") {
			got = append(got, line)
		}
	}
	g, p := group.Id.String(), policy.Id.String()
	want := []string{
		`settings.change success ` + carolID + ` admins.min_admins {"after": 1, "reset": false, "before": 2}`,
		`group.create success ` + carolID + ` ` + g + ` {"name": "Technology", "cost_centre": ""}`,
		`policy.create success ` + frankID + ` ` + p + ` {"kind": "grant", "name": "Developers", "fields": {"igloos.cores": 8}, "version": 1}`,
		`policy.attach success ` + frankID + ` ` + g + ` {"policy": "` + p + `"}`,
		`override.set success ` + frankID + ` ` + nina + ` {"fields": {"igloos.cores": 16}, "reason": "Model training", "version": 1, "expires_at": null}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if v, err := s.audit.Verify(context.Background()); err != nil || v.BrokenAt != 0 {
		t.Errorf("verify = %+v %v", v, err)
	}
}

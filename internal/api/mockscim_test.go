package api

import (
	"net/http"
	"strings"
	"testing"
)

// Extension spec §41.1: in mock mode the simulated provider pushes what a real
// one would, with the token an admin made for it.
func TestTheSimulatedProviderPushesItsDirectory(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	push := func(what, token string) (int, string) {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/mock/scim", `{"do":"`+what+`","token":"`+token+`"}`, carol)
		return rec.Code, rec.Body.String()
	}
	if code, body := push("load", scimSecret); code != http.StatusConflict || !strings.Contains(body, "SCIM is off") {
		t.Errorf("while SCIM is off = %d %s", code, body)
	}
	letIn(t, s, carol)
	if code, body := push("load", "another"); code != http.StatusConflict || !strings.Contains(body, "does not take this token") {
		t.Errorf("with a wrong token = %d %s", code, body)
	}
	if code, body := push("rename", scimSecret); code != http.StatusConflict || !strings.Contains(body, "Send everybody first") {
		t.Errorf("a change before anybody was sent = %d %s", code, body)
	}
	read := func(sql string) (out string) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), sql).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const analysts = `SELECT g.display_name || ': ' || string_agg(p.display_name || ' (' || p.department || ')', ', ' ORDER BY p.display_name)
		FROM scim_groups g JOIN scim_group_members m ON m.group_id = g.id JOIN scim_people p ON p.id = m.person_id WHERE g.external_id = 'mock-group-Analysts' GROUP BY g.id`
	const as = "Analysts: Bob Brown (Research), Emil Ek (Research), Kim Khan (Research), Lena Lind (Research), Maya Moore (Research), Otto Olsen (Research), "
	for _, step := range []struct{ do, want string }{
		{"load", as + "Uma Usher (Research), Vic Vance (Research), Wanda Wood (Research), Yusuf Yilmaz (Research)"},
		{"joiner", as + "Sam Singh (Technology), Uma Usher (Research), Vic Vance (Research), Wanda Wood (Research), Yusuf Yilmaz (Research)"},
		{"mover", strings.Replace(as, "Emil", "Dave Diaz (Research), Emil", 1) + "Sam Singh (Technology), Uma Usher (Research), Vic Vance (Research), Wanda Wood (Research), Yusuf Yilmaz (Research)"},
		{"rename", "Research a" + strings.Replace(as, "Emil", "Dave Diaz (Research), Emil", 1)[1:] + "Sam Singh (Technology), Uma Usher (Research), Vic Vance (Research), Wanda Wood (Research), Yusuf Yilmaz (Research)"},
		{"load", as + "Uma Usher (Research), Vic Vance (Research), Wanda Wood (Research), Yusuf Yilmaz (Research)"},
	} {
		if code, body := push(step.do, scimSecret); code != http.StatusOK {
			t.Fatalf("%s = %d %s", step.do, code, body)
		}
		if got := read(analysts); got != step.want {
			t.Errorf("after %s: %s\nwant %s", step.do, got, step.want)
		}
	}
	oidcCompany(t, s, pool)
	maya, wes := signIn(t, s, "oidc", "maya"), signIn(t, s, "oidc", "wes")
	signIn(t, s, "oidc", "bob")
	if got := read(`SELECT m.login FROM users u JOIN identities b ON b.user_id = u.id AND b.login = 'bob@firm.example' JOIN identities m ON m.user_id = u.manager_user_id AND m.provider = 'oidc'`); got != "maya@firm.example" {
		t.Errorf("Bob's manager is %q, want Maya", got)
	}
	if code, body := push("leaver", scimSecret); code != http.StatusOK {
		t.Fatalf("leaver = %d %s", code, body)
	}
	if rec, stays := call(s, http.MethodGet, "/api/me", wes), call(s, http.MethodGet, "/api/me", maya); rec.Code != http.StatusUnauthorized || stays.Code != http.StatusOK {
		t.Errorf("after they left Wes gets %d and Maya %d, want 401 and 200", rec.Code, stays.Code)
	}
	if code, body := push("load", scimSecret); code != http.StatusOK {
		t.Fatalf("load = %d %s", code, body)
	}
	signIn(t, s, "oidc", "wes")
	if got := read(`SELECT count(*)::text FROM scim_errors WHERE what NOT LIKE '%token%'`); got != "0" {
		t.Errorf("%s of its requests were refused", got)
	}
	s.mock = false
	if code, _ := push("load", scimSecret); code != http.StatusNotFound {
		t.Errorf("outside mock mode = %d, want 404", code)
	}
}

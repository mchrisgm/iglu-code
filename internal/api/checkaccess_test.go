package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestCheckAccessAnswersWithTheReason(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/check-access"
	carol := signIn(t, s, "microsoft", "carol") // admin through an Entra group
	signIn(t, s, "microsoft", "jane")           // helpdesk
	dave := signIn(t, s, "microsoft", "dave")   // no role
	id := func(name string) string { return `"` + userID(t, pool, name) + `"` }
	ask := func(who *http.Cookie, body string) (int, AccessDecision, string) {
		t.Helper()
		rec := send(s, http.MethodPost, path, body, who)
		if rec.Code != http.StatusOK {
			return rec.Code, AccessDecision{}, decode[Error](t, rec).Error
		}
		return rec.Code, decode[AccessDecision](t, rec), ""
	}

	_, got, _ := ask(carol, `{"user_id":`+id("Jane Jones")+`,"permission":"users.suspend"}`)
	if !got.Allowed || !strings.HasPrefix(got.Why, `Allowed: users.suspend via role "helpdesk", assigned to Entra group `) || !strings.HasSuffix(got.Why, ", scope global.") {
		t.Errorf("helpdesk suspending = %+v", got)
	}
	_, got, _ = ask(carol, `{"user_id":`+id("Jane Jones")+`,"permission":"roles.manage","target_user_id":`+id("Dave Diaz")+`}`)
	if got.Allowed || got.Why != "Denied: no role assigned to this person gives roles.manage." {
		t.Errorf("helpdesk managing roles = %+v", got)
	}

	// Reading roles is enough to ask.
	erin := signIn(t, s, "microsoft", "erin") // auditor
	if status, got, code := ask(erin, `{"user_id":`+id("Erin Evans")+`,"permission":"roles.read"}`); status != http.StatusOK || !got.Allowed {
		t.Errorf("an auditor asking = %d %s %+v", status, code, got)
	}

	for _, c := range []struct {
		name, body string
		who        *http.Cookie
		status     int
		code       string
	}{
		{"signed out", `{"user_id":` + id("Jane Jones") + `,"permission":"users.suspend"}`, nil, http.StatusUnauthorized, "unauthenticated"},
		{"without roles.read", `{"user_id":` + id("Jane Jones") + `,"permission":"users.suspend"}`, dave, http.StatusForbidden, "forbidden"},
		{"an unknown permission", `{"user_id":` + id("Jane Jones") + `,"permission":"users.fly"}`, carol, http.StatusUnprocessableEntity, "invalid"},
		{"nobody", `{"user_id":"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11","permission":"users.suspend"}`, carol, http.StatusNotFound, "not_found"},
		{"for nobody", `{"user_id":` + id("Jane Jones") + `,"permission":"users.suspend","target_user_id":"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"}`, carol, http.StatusNotFound, "not_found"},
	} {
		var cookies []*http.Cookie
		if c.who != nil {
			cookies = append(cookies, c.who)
		}
		rec := send(s, http.MethodPost, path, c.body, cookies...)
		if got := decode[Error](t, rec); rec.Code != c.status || got.Error != c.code {
			t.Errorf("%s = %d %+v, want %d %s", c.name, rec.Code, got, c.status, c.code)
		}
	}

	// Asking changes nothing, so an old sign-in is enough.
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if status, got, code := ask(carol, `{"user_id":`+id("Jane Jones")+`,"permission":"users.suspend"}`); status != http.StatusOK || !got.Allowed {
		t.Errorf("with an old sign-in = %d %s %+v", status, code, got)
	}
}

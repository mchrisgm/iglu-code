package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestPeopleStoreTheirOwnDataCredentialsWithoutSeeingThemAgain(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // manages the catalogue
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	carol := userID(t, pool, "Carol Clark")
	for _, src := range []string{
		fmt.Sprintf(`{"slug":"legacy","name":"Legacy","type":"postgres","environment":"uat","classification":"internal","discoverable":true,
			"owners":[%q],"config":{"host":"legacy.db.firm.example","database":"l"},"auth_modes":["user_password"]}`, carol),
		fmt.Sprintf(`{"slug":"svc","name":"Service","type":"postgres","environment":"uat","classification":"internal","discoverable":true,
			"owners":[%q],"config":{"host":"svc.db.firm.example","database":"s"},"auth_modes":["service"],"secrets":{"read":"svc-ro"}}`, carol),
		fmt.Sprintf(`{"slug":"hidden","name":"Hidden","type":"postgres","environment":"uat","classification":"restricted",
			"owners":[%q],"config":{"host":"hidden.db.firm.example","database":"h"},"auth_modes":["user_password"]}`, carol),
	} {
		if rec := send(s, http.MethodPost, "/api/admin/data-sources", src, frank); rec.Code != http.StatusCreated {
			t.Fatalf("source = %d %s", rec.Code, rec.Body)
		}
	}
	expect := func(what, method, p, body string, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, dave)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}

	list := decode[ListMyDataCredentials200JSONResponse](t, send(s, http.MethodGet, "/api/me/data-credentials", "", dave))
	if len(list.Sources) != 1 || list.Sources[0].Slug != "legacy" || list.Sources[0].Credential != nil {
		t.Fatalf("before %+v", list)
	}
	expect("no credential yet", http.MethodGet, "/api/me/data-credentials/legacy", "", http.StatusNotFound, "not_found")
	expect("a service-only source", http.MethodPut, "/api/me/data-credentials/svc", `{"username":"d","password":"p"}`, http.StatusForbidden, "not_allowed")
	expect("a source dave cannot see", http.MethodPut, "/api/me/data-credentials/hidden", `{"username":"d","password":"p"}`, http.StatusNotFound, "not_found")
	expect("no password", http.MethodPut, "/api/me/data-credentials/legacy", `{"username":"d"}`, http.StatusUnprocessableEntity, "invalid")

	rec := send(s, http.MethodPut, "/api/me/data-credentials/legacy", `{"username":"dave.d","password":"hunter2-long"}`, dave)
	if got := decode[DataCredential](t, rec); rec.Code != http.StatusOK || got.Username != "dave.d" || !got.Remember {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodGet, "/api/me/data-credentials/legacy", "", dave)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("GET = %d %s", rec.Code, rec.Body)
	}
	list = decode[ListMyDataCredentials200JSONResponse](t, send(s, http.MethodGet, "/api/me/data-credentials", "", dave))
	if c := list.Sources[0].Credential; c == nil || c.Username != "dave.d" {
		t.Errorf("after %+v", list)
	}

	rec = send(s, http.MethodPut, "/api/me/data-credentials/legacy", `{"username":"dave.d","password":"today-only","remember":false}`, dave)
	if got := decode[DataCredential](t, rec); rec.Code != http.StatusOK || got.Remember {
		t.Errorf("session PUT = %d %s", rec.Code, rec.Body)
	}
	expect("delete", http.MethodDelete, "/api/me/data-credentials/legacy", "", http.StatusNoContent, "")
	expect("delete again", http.MethodDelete, "/api/me/data-credentials/legacy", "", http.StatusNotFound, "not_found")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'data_credential.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "data_credential.store,data_credential.store,data_credential.delete" {
		t.Errorf("audit %s", actions)
	}
	var details string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(details_json::text, ' ') FROM audit_events WHERE action LIKE 'data_credential.%'`).Scan(&details); err != nil || strings.Contains(details, "hunter2") {
		t.Errorf("audit details %s %v", details, err)
	}
}

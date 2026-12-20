package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestSecretsCatalogueIsManagedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	const path = "/api/admin/secrets"
	draft := `{"id":"market-data","name":"Market data key","keyvault_secret_name":"market-data-api-key","env_var":"MARKET_DATA_KEY","classification":"restricted"}`

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	expect("an auditor creates", http.MethodPost, path, draft, erin, http.StatusForbidden, "forbidden")

	rec := send(s, http.MethodPost, path, draft, frank)
	made := decode[CatalogSecret](t, rec)
	if rec.Code != http.StatusCreated || made.EnvVar != "MARKET_DATA_KEY" || made.Classification != SecretRestricted || made.Version != 1 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"id":"path","name":"Path","keyvault_secret_name":"p","env_var":"PATH"}`, frank)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "env_var" {
		t.Errorf("a variable the igloo sets = %d %s", rec.Code, rec.Body)
	}
	expect("the same variable twice", http.MethodPost, path, `{"id":"other","name":"Other","keyvault_secret_name":"o","env_var":"MARKET_DATA_KEY"}`, frank, http.StatusConflict, "env_var_taken")
	if list := decode[ListCatalogSecrets200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); len(list.Secrets) != 1 {
		t.Errorf("an auditor lists %+v", list)
	}

	change := `{"name":"Market data key","keyvault_secret_name":"market-data-api-key","env_var":"MARKET_DATA_TOKEN","version":1}`
	rec = send(s, http.MethodPut, path+"/market-data", change, frank)
	if got := decode[CatalogSecret](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.EnvVar != "MARKET_DATA_TOKEN" || got.Classification != SecretConfidential {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/market-data", change, frank, http.StatusConflict, "stale")
	expect("a missing entry", http.MethodGet, path+"/missing", "", erin, http.StatusNotFound, "not_found")
	expect("delete", http.MethodDelete, path+"/market-data", "", frank, http.StatusNoContent, "")
	expect("delete again", http.MethodDelete, path+"/market-data", "", frank, http.StatusNotFound, "not_found")

	var actions, details string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action LIKE 'secret_catalog.%'`).Scan(&actions, &details); err != nil {
		t.Fatal(err)
	}
	if actions != "secret_catalog.create,secret_catalog.change,secret_catalog.delete" || !strings.Contains(details, "market-data-api-key") {
		t.Errorf("audited %q %s", actions, details)
	}
}

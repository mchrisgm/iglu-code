package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestPackageRegistriesAreManagedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	const path = "/api/admin/package-registries"
	draft := `{"id":"nexus-pypi","name":"Internal PyPI","ecosystem":"pip","url":"https://nexus.firm.example/repository/pypi/simple/","auth":"basic","secret_name":"nexus-pypi"}`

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
	reg := decode[PackageRegistry](t, rec)
	if rec.Code != http.StatusCreated || reg.Host != "nexus.firm.example" || reg.Auth != PackageRegistryAuthBasic || !reg.Enabled || reg.Version != 1 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("the same id", http.MethodPost, path, draft, frank, http.StatusConflict, "id_taken")
	rec = send(s, http.MethodPost, path, strings.Replace(draft, "https://", "https://me:pw@", 1), frank)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "url" {
		t.Errorf("credentials in the address = %d %s", rec.Code, rec.Body)
	}

	list := decode[ListPackageRegistries200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Registries) != 1 || list.Registries[0].SecretName != "nexus-pypi" {
		t.Errorf("an auditor lists %+v", list)
	}

	change := `{"name":"Internal PyPI","ecosystem":"pip","url":"https://nexus.firm.example/repository/pypi/simple/","enabled":false,"version":1}`
	rec = send(s, http.MethodPut, path+"/nexus-pypi", change, frank)
	if got := decode[PackageRegistry](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Enabled || got.Auth != PackageRegistryAuthNone {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/nexus-pypi", change, frank, http.StatusConflict, "stale")
	expect("a missing registry", http.MethodGet, path+"/missing", "", erin, http.StatusNotFound, "not_found")
	expect("delete", http.MethodDelete, path+"/nexus-pypi", "", frank, http.StatusNoContent, "")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'package_registry.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "package_registry.create,package_registry.change,package_registry.delete" {
		t.Errorf("audited %q", actions)
	}
}

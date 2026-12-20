package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestPackageProfilesAreManagedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	const path = "/api/admin/package-profiles"
	expect := func(what, method, p, body string, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, frank)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("a registry", http.MethodPost, "/api/admin/package-registries",
		`{"id":"nexus-pypi","name":"Nexus PyPI","ecosystem":"pip","url":"https://nexus.firm.example/pypi/simple/"}`, http.StatusCreated, "")
	draft := `{"id":"data-science","name":"Data science","entries":{"pip":["nexus-pypi"]},"options":{"pip":{"timeout":30}}}`
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor creates: %d", rec.Code)
	}

	rec := send(s, http.MethodPost, path, draft, frank)
	got := decode[PackageProfile](t, rec)
	if rec.Code != http.StatusCreated || got.Entries["pip"][0] != "nexus-pypi" || got.Options["pip"]["timeout"] != float64(30) || got.Version != 1 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"id":"bad","name":"Bad","entries":{"npm":["nexus-pypi"]}}`, frank)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "entries" {
		t.Errorf("a pip registry for npm = %d %s", rec.Code, rec.Body)
	}
	list := decode[ListPackageProfiles200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Profiles) != 1 {
		t.Errorf("an auditor lists %+v", list)
	}
	expect("a registry in use", http.MethodDelete, "/api/admin/package-registries/nexus-pypi", "", http.StatusConflict, "in_use")
	expect("change", http.MethodPut, path+"/data-science", `{"name":"Data science","entries":{"pip":["nexus-pypi"]},"version":1}`, http.StatusOK, "")
	expect("a stale version", http.MethodPut, path+"/data-science", `{"name":"Data science","entries":{"pip":["nexus-pypi"]},"version":1}`, http.StatusConflict, "stale")
	// The preview: exactly the files the agent would write, for readers.
	rec = send(s, http.MethodGet, path+"/data-science/files", "", erin)
	files := decode[PackageProfileFiles](t, rec)
	if rec.Code != http.StatusOK || len(files.Files) != 2 || files.Files[0].Path != "/etc/pip.conf" ||
		files.Files[0].Content != "# Managed by Iglu, profile Data science v2. Edits will be overwritten.\n[global]\nindex-url = https://nexus.firm.example/pypi/simple/\n" {
		t.Errorf("files = %d %s", rec.Code, rec.Body)
	}
	expect("files of no profile", http.MethodGet, path+"/gone/files", "", http.StatusNotFound, "not_found")
	expect("delete", http.MethodDelete, path+"/data-science", "", http.StatusNoContent, "")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'package_profile.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "package_profile.create,package_profile.change,package_profile.delete" {
		t.Errorf("audited %q", actions)
	}
}

func TestTheProfilePreviewShowsCredentialFilesWithSecretsMasked(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/', 'basic', 'nexus-pypi-cred'),
			('nexus-maven', 'Nexus Maven', 'maven', 'https://nexus.firm.example/maven/', 'basic', 'nexus-maven-cred');
		INSERT INTO package_profiles (id, name, entries_json) VALUES ('ds', 'Data science', '{"pip": ["nexus-pypi"], "maven": ["nexus-maven"]}')`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodGet, "/api/admin/package-profiles/ds/files", "", erin)
	files := map[string]string{}
	for _, f := range decode[PackageProfileFiles](t, rec).Files {
		files[f.Path] = f.Content
	}
	if rec.Code != http.StatusOK || !strings.HasSuffix(files["/run/iglu/creds/netrc"], "machine nexus.firm.example login ******** password ********\n") {
		t.Errorf("files = %d %q", rec.Code, files)
	}
	if !strings.HasPrefix(files["/etc/maven/settings.xml"], "A link to /run/iglu/creds/maven") || !strings.Contains(files["/run/iglu/creds/maven"], "<password>********</password>") {
		t.Errorf("maven = %q", files)
	}
}

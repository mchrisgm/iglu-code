package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/configio"
)

func TestAnAuditorExportsTheConfigurationAsASignedBundle(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: config.export
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/admin/config/export?settings=all&kinds=policies"

	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/config/export", erin); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an export of nothing = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/config/export?settings=nope", erin); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown category = %d", rec.Code)
	}
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), `attachment; filename="iglu-config-`) {
		t.Fatalf("export = %d %v", rec.Code, rec.Header())
	}
	m, files, signed, err := configio.Read(rec.Body.Bytes())
	if err != nil || !signed || m.Exporter.Name != "Erin Evans" || files["policies/no-access.yaml"] == nil {
		t.Fatalf("bundle: signed %v, %v, manifest %+v", signed, err, m)
	}
	rec = call(s, http.MethodGet, "/api/admin/config/export?kinds=groups&kinds=roles&kinds=role_assignments&group_members=true", erin)
	m, files, _, err = configio.Read(rec.Body.Bytes())
	if err != nil || !m.Selection.GroupMembers || m.Counts["groups"] == 0 || files["roles/admin.yaml"] == nil {
		t.Fatalf("groups and roles: %d %v, manifest %+v", rec.Code, err, m)
	}
	var details string
	if err := pool.QueryRow(t.Context(), `SELECT details_json::text FROM audit_events WHERE action = 'config.export' ORDER BY id LIMIT 1`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"sha256"`) || !strings.Contains(details, `"policies"`) {
		t.Fatalf("audit details = %s", details)
	}
}

func TestAnAuditorExportsOneObjectAsYAML(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin")
	dave := signIn(t, s, "microsoft", "dave")
	var group string
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM groups ORDER BY name LIMIT 1`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/config/objects/groups/" + group + "?entitlements=true"
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/yaml" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment; filename=") || !strings.Contains(rec.Body.String(), "slug: ") {
		t.Fatalf("group = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	rec = call(s, http.MethodGet, "/api/admin/config/objects/settings/config_export_import?format=json", erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" || !strings.Contains(rec.Body.String(), `"configio.signing_key_ref"`) {
		t.Fatalf("settings category = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/config/objects/egress_sets/nope", erin); rec.Code != http.StatusNotFound {
		t.Fatalf("a missing object = %d", rec.Code)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'config.export_object'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audited exports = %d, %v", n, err)
	}
}

package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAnAuditorExportsTheConfigurationAsASignedBundle(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin") // auditor: config.export
	dave := signIn(t, s, "microsoft", "dave")
	const path, both = "/api/admin/export", `{"settings":["all"],"kinds":["policies"]}`

	if rec := send(s, http.MethodPost, path, both, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, path, `{}`, erin); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an export of nothing = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, `{"settings":["nope"]}`, erin); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown category = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, both, erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), `attachment; filename="iglu-config-`) {
		t.Fatalf("export = %d %v", rec.Code, rec.Header())
	}
	m, files, signed, err := configio.Read(rec.Body.Bytes())
	if err != nil || !signed || m.Exporter.Name != "Erin Evans" || files["policies/no-access.yaml"] == nil {
		t.Fatalf("bundle: signed %v, %v, manifest %+v", signed, err, m)
	}
	rec = send(s, http.MethodPost, path, `{"kinds":["groups","roles","role_assignments"],"group_members":true}`, erin)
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
	var kept int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM config_exports WHERE scope_json->>'type' = 'global' AND created_by IS NOT NULL`).Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("exports kept = %d, %v", kept, err)
	}
	if rec := call(s, http.MethodGet, "/api/admin/policies/no-access/export", erin); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "slug: no-access") {
		t.Fatalf("a policy by its slug = %d %s", rec.Code, rec.Body)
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
	path := "/api/admin/groups/" + group + "/export?entitlements=true"
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.export = %d", rec.Code)
	}
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/yaml" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment; filename=") || !strings.Contains(rec.Body.String(), "slug: ") {
		t.Fatalf("group = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	rec = call(s, http.MethodGet, "/api/admin/settings/config_export_import/export?format=json", erin)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" || !strings.Contains(rec.Body.String(), `"configio.signing_key_ref"`) {
		t.Fatalf("settings category = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/egress-sets/nope/export", erin); rec.Code != http.StatusNotFound {
		t.Fatalf("a missing object = %d", rec.Code)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'config.export_object' AND length(details_json->>'sha256') = 64`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audited exports = %d, %v", n, err)
	}
}

func TestAScopedAdminExportsOnlyTheirGroups(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	owner := userID(t, pool, "Carol Clark")
	desk, err := s.groups.Create(ctx, groups.Draft{Name: "Export desk", Owners: []string{owner}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.groups.Create(ctx, groups.Draft{Name: "Not their desk", Owners: []string{owner}})
	if err != nil {
		t.Fatal(err)
	}
	made(t, s, carol, `{"name":"desk_exporter","permissions":["config.export"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $2, jsonb_build_object('type', 'groups', 'group_ids', jsonb_build_array($1::text))
		FROM roles r WHERE r.name = 'desk_exporter'`, desk.ID, userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["groups"]}`, dave)
	m, files, _, err := configio.Read(rec.Body.Bytes())
	if rec.Code != http.StatusOK || err != nil || !m.Selection.Scoped || m.Counts["groups"] != 1 || files["groups/export-desk.yaml"] == nil {
		t.Fatalf("scoped bundle = %d %v, manifest %+v", rec.Code, err, m)
	}
	if rec := send(s, http.MethodPost, "/api/admin/export", `{"settings":["all"]}`, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("settings from a scoped admin = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/groups/"+desk.ID+"/export", dave); rec.Code != http.StatusOK {
		t.Fatalf("their group = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/admin/groups/"+other.ID+"/export", dave); rec.Code != http.StatusNotFound {
		t.Fatalf("a group outside their scope = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/policies/x/export", dave); rec.Code != http.StatusForbidden {
		t.Fatalf("a policy from a scoped admin = %d", rec.Code)
	}
}

func TestAPersonExportsTheirOwnIglooSettings(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var igloo string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES ($1, 'daves-lab', 'base', '{"igloos.cores": 2}') RETURNING id::text`,
		userID(t, pool, "Dave Diaz")).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	path := "/api/igloos/" + igloo + "/export-settings"
	rec := call(s, http.MethodGet, path, dave)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Disposition") != `attachment; filename=daves-lab.yaml` ||
		!strings.Contains(rec.Body.String(), "version: 1") || !strings.Contains(rec.Body.String(), "cores: 2") {
		t.Fatalf("own igloo = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	var hash string
	sum := sha256.Sum256(rec.Body.Bytes())
	if err := pool.QueryRow(t.Context(), `SELECT details_json->>'sha256' FROM audit_events WHERE action = 'igloo.export_settings'`).Scan(&hash); err != nil || hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("the audited hash = %q, %v", hash, err)
	}
	if rec := call(s, http.MethodGet, path, nina); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's igloo = %d", rec.Code)
	}
	rec = call(s, http.MethodGet, "/api/me/export", dave)
	m, files, signed, err := configio.Read(rec.Body.Bytes())
	if rec.Code != http.StatusOK || err != nil || !signed || m.Counts["igloos"] != 1 || files["igloos/dave-firm-example/daves-lab.yaml"] == nil {
		t.Fatalf("my export = %d %v, manifest %+v", rec.Code, err, m)
	}
	if rec := call(s, http.MethodGet, "/api/me/export"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("signed out = %d", rec.Code)
	}
}

func TestCataloguesTutorialsAndInvitationsExportOneAtATime(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 3, 3))); err != nil {
		t.Fatal(err)
	}
	img := decode[UploadTutorialImage201JSONResponse](t, sendImage(s, pic.Bytes(), carol)).Id
	for _, c := range []struct{ path, body string }{
		{"/api/admin/naming-rules", `{"id":"quant-repos","name":"Quant","applies_to":"repo","template":"quant-{project|kebab}","user_editable":"editable_within_rules"}`},
		{"/api/admin/repo-locations", `{"id":"quant","name":"Quant Research","provider":"azure_devops","org":"firm","ado_project":"QuantResearch"}`},
		{"/api/admin/repo-templates", `{"id":"firm-starter","name":"Firm starter","source":"template_repo","ref":"firm/starter"}`},
		{"/api/admin/tutorials", `{"document":{"id":"desk-basics","version":1,"title":"Desk basics","audience":["everyone"],"duration_min":2,"steps":[{"title":"Look","image":"` + img + `","image_alt":"The desk"}]}}`},
	} {
		if rec := send(s, http.MethodPost, c.path, c.body, carol); rec.Code != http.StatusCreated {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
	}
	invite := decode[PendingUser](t, send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example","persona":"developer"}`, carol))
	for path, want := range map[string]string{
		"/api/admin/naming-rules/quant-repos/export":                 "id: quant-repos",
		"/api/admin/repo-locations/quant/export":                     "id: quant",
		"/api/admin/repo-templates/firm-starter/export":              "id: firm-starter",
		"/api/admin/tutorials/desk-basics/export":                    "title: Desk basics",
		"/api/admin/pending-users/" + invite.Id.String() + "/export": "sam@firm.example",
	} {
		if rec := call(s, http.MethodGet, path, carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
}

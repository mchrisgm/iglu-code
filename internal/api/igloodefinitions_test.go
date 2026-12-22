package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func sendYAML(s *Server, target, body string, who *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader([]byte(body)))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/yaml")
	req.AddCookie(who)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestASettingsFileBecomesASavedDefinitionToProvision(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 2, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES ($1, 'daves-lab', 'base', '{"igloos.cores": 2}') RETURNING id::text`,
		userID(t, pool, "Dave Diaz")).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	file := call(s, http.MethodGet, "/api/igloos/"+igloo+"/export-settings", dave).Body.String()

	if rec := sendYAML(s, "/api/igloos/import-settings", file+"colour: blue\n", nina); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_file") {
		t.Fatalf("an unknown field = %d %s", rec.Code, rec.Body)
	}
	// Nina imports Dave's file: the definition is hers, whoever it names.
	rec := sendYAML(s, "/api/igloos/import-settings", strings.Replace(file, "cores: 2", "cores: 3", 1), nina)
	d := decode[IglooDefinition](t, rec)
	if rec.Code != http.StatusCreated || d.Name != "daves-lab" || d.TemplateId != "base" || d.Settings["igloos.cores"] != float64(3) {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", dave)); len(list.Definitions) != 0 {
		t.Fatalf("Dave sees Nina's definition: %+v", list)
	}
	path := "/api/me/igloo-definitions/" + d.Id.String()
	if rec := send(s, http.MethodPost, path+"/provision", "", dave); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's definition = %d", rec.Code)
	}
	rec = send(s, http.MethodPost, path+"/provision", "", nina)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"name":"daves-lab"`) {
		t.Fatalf("provision = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", nina)); len(list.Definitions) != 0 {
		t.Fatalf("the definition stays after provisioning: %+v", list)
	}
	var cores string
	if err := pool.QueryRow(ctx, `SELECT settings_json->>'igloos.cores' FROM igloos WHERE owner_id = $1`, userID(t, pool, "Nina Nash")).Scan(&cores); err != nil || cores != "3" {
		t.Fatalf("Nina's igloo cores = %q %v", cores, err)
	}

	// A definition beyond the person's entitlements is refused when provisioned, and kept.
	d = decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", strings.Replace(strings.Replace(file, "cores: 2", "cores: 16", 1), "daves-lab", "big-lab", 1), nina))
	path = "/api/me/igloo-definitions/" + d.Id.String()
	if rec := send(s, http.MethodPost, path+"/provision", "", nina); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("beyond the entitlements = %d %s", rec.Code, rec.Body)
	}
	// The data a definition attaches is checked when it is provisioned.
	d = decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", strings.Replace(file, "daves-lab", "data-lab", 1)+"data:\n  - source: nope\n    mode: read\n", nina))
	if len(d.Data) != 1 || d.Data[0].Source != "nope" {
		t.Fatalf("the definition's data = %+v", d)
	}
	if rec := send(s, http.MethodPost, "/api/me/igloo-definitions/"+d.Id.String()+"/provision", "", nina); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "data_not_allowed") {
		t.Fatalf("a source Nina may not attach = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path, "", nina); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path, "", nina); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again = %d", rec.Code)
	}
}

func TestADefinitionsSitesAreHostedWhenItIsProvisioned(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';
		UPDATE igloos SET template_id = 'base'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/igloos/"+igloo+"/sites", `{"name":"pricing","type":"live_port","port":8501}`, alice); rec.Code != http.StatusCreated {
		t.Fatalf("site = %d %s", rec.Code, rec.Body)
	}
	file := call(s, http.MethodGet, "/api/igloos/"+igloo+"/export-settings", alice).Body.String()
	if !strings.Contains(file, "name: pricing") || !strings.Contains(file, "port: 8501") {
		t.Fatalf("the file has no sites: %s", file)
	}
	// Under another name, with one site whose name is still taken.
	file = strings.Replace(file, "name: risk\n", "name: risk-copy\n", 1)
	file = strings.Replace(file, "sites:\n", "sites:\n  - {name: pricing-copy, type: live_port, port: 8502, exposure: private}\n", 1)
	d := decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", file, alice))
	if len(d.Sites) != 2 {
		t.Fatalf("definition sites = %+v from %s", d.Sites, file)
	}
	rec := send(s, http.MethodPost, "/api/me/igloo-definitions/"+d.Id.String()+"/provision", "", alice)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"sites_not_hosted":[{"message":`) || !strings.Contains(rec.Body.String(), `"name":"pricing"}]`) {
		t.Fatalf("provision = %d %s", rec.Code, rec.Body)
	}
	var hosted string
	if err := pool.QueryRow(t.Context(), `SELECT s.name FROM sites s JOIN igloos i ON i.id = s.igloo_id WHERE i.name = 'risk-copy'`).Scan(&hosted); err != nil || hosted != "pricing-copy" {
		t.Fatalf("hosted = %q, %v", hosted, err)
	}
}

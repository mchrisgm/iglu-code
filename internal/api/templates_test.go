package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestTemplateVersionsAreListedAndTheirStatusSetByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid, built_at, agent_version) VALUES
			('base', '2026.11.1', 'Base', 'base', 'current', 9000, '2026-11-01', '0.9.0'),
			('base', '2026.12.1', 'Base', 'base', 'current', 9001, '2026-12-01', '1.0.0');
		INSERT INTO igloos (owner_id, name, template_id, template_version)
			SELECT id, 'old', 'base', '2026.11.1' FROM users WHERE email LIKE 'dave@%'`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/templates"
	const old = path + "/base/versions/2026.11.1/status"

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	s.igloos = nil // no cluster: no templates
	if list := decode[ListTemplates200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); list.Templates == nil || len(list.Templates) != 0 {
		t.Errorf("without a cluster %+v", list)
	}
	expect("without a cluster", http.MethodPut, old, `{"status":"blocked"}`, frank, http.StatusNotFound, "not_found")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	expect("an auditor blocks", http.MethodPut, old, `{"status":"blocked"}`, erin, http.StatusForbidden, "forbidden")

	// Newest build first within a template, with the igloos on each version.
	list := decode[ListTemplates200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Templates) != 2 || list.Templates[0].Version != "2026.12.1" || list.Templates[1].Igloos != 1 ||
		list.Templates[1].AgentVersion != "0.9.0" || list.Templates[1].Vmid != 9000 || list.Templates[1].BlockedAt != nil {
		t.Fatalf("an auditor lists %+v", list)
	}

	rec := send(s, http.MethodPut, old, `{"status":"blocked"}`, frank)
	got := decode[TemplateVersion](t, rec)
	if rec.Code != http.StatusOK || got.Status != TemplateStatusBlocked || got.BlockedAt == nil || got.Igloos != 1 {
		t.Fatalf("PUT blocked = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPut, old, `{"status":"deprecated"}`, frank)
	if got := decode[TemplateVersion](t, rec); rec.Code != http.StatusOK || got.Status != TemplateStatusDeprecated || got.BlockedAt != nil {
		t.Errorf("PUT deprecated = %d %s", rec.Code, rec.Body)
	}
	expect("an unknown status", http.MethodPut, old, `{"status":"gone"}`, frank, http.StatusUnprocessableEntity, "invalid")
	expect("a missing version", http.MethodPut, path+"/base/versions/1999.1.1/status", `{"status":"blocked"}`, frank, http.StatusNotFound, "not_found")

	var actions, last string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id), (array_agg(details_json->>'from' || '>' || (details_json->>'status') ORDER BY id DESC))[1]
		FROM audit_events WHERE action = 'template.status'`).Scan(&actions, &last); err != nil {
		t.Fatal(err)
	}
	if actions != "template.status,template.status" || last != "blocked>deprecated" {
		t.Errorf("audited %q, last %q", actions, last)
	}
}

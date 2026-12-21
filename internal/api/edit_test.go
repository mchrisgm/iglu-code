package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestOnlyTheOwnerEditsAnIgloosSettingsWithinTheirEntitlements(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin") // auditor
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	created := sendJSONKeyed(s, "/api/igloos", "", `{"name":"risk-model","template_id":"base","settings":{"igloos.cores":2}}`, dave)
	made := decode[Igloo](t, created)
	if created.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", created.Code, created.Body)
	}
	path := "/api/igloos/" + made.Id.String()

	if rec := send(s, http.MethodPatch, path, `{"settings":{"igloos.cores":3}}`, dave); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"busy"`) {
		t.Fatalf("queued = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = 'running' WHERE id = $1", made.Id); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPatch, path, `{"settings":{"igloos.cores":8}}`, dave); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"igloos.cores"`) {
		t.Fatalf("beyond the entitlement = %d %s", rec.Code, rec.Body)
	}
	// An auditor sees the igloo but may not change it; anyone else is told it does not exist.
	if rec := send(s, http.MethodPatch, path, `{"settings":{"igloos.cores":3}}`, erin); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "owner_only") {
		t.Fatalf("an auditor = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path, `{"settings":{"igloos.cores":3}}`, signIn(t, s, "github", "hugo")); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path, `{}`, dave); rec.Code != http.StatusBadRequest {
		t.Fatalf("no settings = %d %s", rec.Code, rec.Body)
	}

	rec := send(s, http.MethodPatch, path, `{"settings":{"igloos.cores":3}}`, dave)
	got := decode[struct {
		Igloo   Igloo
		Restart []string
	}](t, rec)
	if rec.Code != http.StatusOK || got.Igloo.Settings["igloos.cores"] != 3.0 || !slices.Equal(got.Restart, []string{"igloos.cores"}) {
		t.Fatalf("edit = %d %s", rec.Code, rec.Body)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'igloo.settings' AND details_json->'changes' ? 'igloos.cores'").Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("%d igloo.settings records, %v", audited, err)
	}
}

// Settings Iglu stored may be above today's rights (only running igloos are
// cut back), so copying them is not the owner tampering with a request.
func TestStoredSettingsAboveTheCurrentRightsAreCutBackNotCalledTampering(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	created := sendJSONKeyed(s, "/api/igloos", "", `{"name":"risk-model","template_id":"base","settings":{"igloos.cores":2}}`, dave)
	if created.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", created.Code, created.Body)
	}
	id := decode[Igloo](t, created).Id.String()
	if _, err := pool.Exec(t.Context(), `UPDATE templates SET status = 'deprecated';
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '2', 'Base', 'base', 'current', 9000)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET status = 'stopped', settings_json = jsonb_set(settings_json, '{igloos.cores}', '8') WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	edited := send(s, http.MethodPatch, "/api/igloos/"+id, `{"settings":{}}`, dave)
	if edited.Code != http.StatusOK || decode[struct{ Igloo Igloo }](t, edited).Igloo.Settings["igloos.cores"] != 4.0 {
		t.Errorf("editing another setting = %d %s", edited.Code, edited.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = jsonb_set(settings_json, '{igloos.cores}', '8') WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	moved := sendJSONKeyed(s, "/api/igloos/"+id+"/move", "", `{"name":"risk-model-2"}`, dave)
	if moved.Code != http.StatusAccepted || decode[Igloo](t, moved).Settings["igloos.cores"] != 4.0 {
		t.Errorf("move = %d %s", moved.Code, moved.Body)
	}
	// A stored template they may no longer use still refuses the move.
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = jsonb_set(fields, '{igloos.allowed_templates}', '[]') WHERE name = 'Developers'`); err != nil {
		t.Fatal(err)
	}
	refused := sendJSONKeyed(s, "/api/igloos/"+id+"/move", "", `{"name":"risk-model-3"}`, dave)
	if refused.Code != http.StatusUnprocessableEntity {
		t.Errorf("move to a template no longer allowed = %d %s", refused.Code, refused.Body)
	}
	var tampered int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'settings.tamper'").Scan(&tampered); err != nil || tampered != 0 {
		t.Errorf("%d settings.tamper events, %v", tampered, err)
	}
}

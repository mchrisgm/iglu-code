package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestPresetsAreCheckedWhenSavedAndKeptPerPerson(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.cores": 4}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, "/api/me/igloo-presets", `{"name":"Large","settings":{"igloos.cores":8}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"igloos.cores"`) {
		t.Fatalf("beyond the entitlement = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, "/api/me/igloo-presets", `{"name":"Small","template_id":"base","settings":{"igloos.cores":2}}`, dave)
	saved := decode[IglooPreset](t, rec)
	if rec.Code != http.StatusOK || saved.Name != "Small" || saved.TemplateId != "base" || saved.Settings["igloos.cores"] != 2.0 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body)
	}
	if rec = send(s, http.MethodPost, "/api/me/igloo-presets", `{"name":"","settings":{}}`, dave); rec.Code != http.StatusBadRequest {
		t.Fatalf("no name = %d %s", rec.Code, rec.Body)
	}

	list := decode[struct{ Presets []IglooPreset }](t, send(s, http.MethodGet, "/api/me/igloo-presets", "", dave))
	if len(list.Presets) != 1 || list.Presets[0].Id != saved.Id {
		t.Fatalf("dave's presets = %+v", list)
	}
	if others := decode[struct{ Presets []IglooPreset }](t, send(s, http.MethodGet, "/api/me/igloo-presets", "", erin)); len(others.Presets) != 0 {
		t.Fatalf("erin sees %+v", others)
	}
	if rec = send(s, http.MethodDelete, "/api/me/igloo-presets/"+saved.Id.String(), "", erin); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's = %d %s", rec.Code, rec.Body)
	}
	if rec = send(s, http.MethodDelete, "/api/me/igloo-presets/"+saved.Id.String(), "", dave); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
}

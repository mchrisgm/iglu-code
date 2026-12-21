package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestAIProvidersAreManagedBySettingsAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: manages settings
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	const path = "/api/admin/ai-providers"

	draft := `{"id":"firm-gateway","name":"Firm AI gateway","egress_domains":["ai.firm.example"],"extension_ids":["continue.continue"],"via_gateway":true,"enabled":true}`
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor creates: %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, draft, carol)
	if got := decode[AIProvider](t, rec); rec.Code != http.StatusCreated || !got.ViaGateway || got.ExtensionIds[0] != "continue.continue" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"id":"bad","name":"Bad","egress_domains":["https://x"],"via_gateway":false,"enabled":true}`, carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "egress_domains" {
		t.Errorf("a bad domain = %d %s", rec.Code, rec.Body)
	}
	list := decode[ListAIProviders200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Providers) != 1 || list.Providers[0].Id != "firm-gateway" {
		t.Errorf("an auditor lists %+v", list)
	}
	off := `{"name":"Firm AI gateway","egress_domains":["ai.firm.example"],"via_gateway":true,"enabled":false,"version":1}`
	if rec := send(s, http.MethodPatch, path+"/firm-gateway", off, carol); rec.Code != http.StatusOK || decode[AIProvider](t, rec).Enabled {
		t.Errorf("turn off = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/firm-gateway", off, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale version = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodGet, path+"/gone", "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("no provider = %d", rec.Code)
	}
	if rec := send(s, http.MethodGet, path+"/firm-gateway/export", "", carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "via_gateway: true") {
		t.Errorf("Export as YAML = %d %s", rec.Code, rec.Body)
	}
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'ai_provider.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "ai_provider.create,ai_provider.change" {
		t.Errorf("audited %q", actions)
	}
}

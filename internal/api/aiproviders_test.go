package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAIProvidersAreManagedByThoseWhoKeepTheAICatalogue(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy_admin: catalog.ai.manage, no settings.manage
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	const path = "/api/admin/ai-providers"

	draft := `{"id":"firm-gateway","name":"Firm AI gateway","egress_domains":["ai.firm.example"],"extension_ids":["continue.continue"],"via_gateway":true,"enabled":true}`
	if rec := send(s, http.MethodPost, path, draft, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor creates: %d", rec.Code)
	}
	rec := send(s, http.MethodPost, path, draft, frank)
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

// Spec §12.11: the dialog offers the providers a person may choose, each
// needs the usage policy ticked once, and gateway-only mode leaves only
// gateway providers.
func TestAIProvidersAreChosenOnlyAfterTheUsagePolicyIsTicked(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO ai_providers (id, name, egress_domains, via_gateway, enabled, data_terms_url) VALUES
			('gw', 'Gateway', '{ai.firm.example}', true, true, 'https://terms.example'),
			('copilot', 'Copilot', '{*.githubcopilot.com}', false, true, ''),
			('off', 'Off', '{off.example}', true, false, ''),
			('other', 'Other', '{other.example}', true, true, '');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('AI', 'grant',
			'{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.allowed_templates": ["base"], "ai.ai_providers": ["gw", "copilot", "off"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	offered := func() []AIProviderChoice {
		t.Helper()
		c := decode[IglooChoices](t, send(s, http.MethodGet, "/api/igloos/choices", "", dave))
		if c.AiAckText != "I've read the firm's AI usage policy" {
			t.Errorf("ack text %q", c.AiAckText)
		}
		return c.AiProviders
	}
	if got := offered(); len(got) != 2 || got[0].Id != "copilot" || got[1].Id != "gw" || got[1].Acknowledged || got[1].DataTermsUrl != "https://terms.example" {
		t.Fatalf("offered %+v", got)
	}
	body := `{"name":"with-ai","template_id":"base","settings":{"ai.ai_providers":["gw"]}}`
	if rec := sendJSONKeyed(s, "/api/igloos", "", body, dave); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Tick the AI usage policy for gw") {
		t.Fatalf("unticked = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		provider string
		want     int
	}{{"gw", http.StatusNoContent}, {"gw", http.StatusNoContent}, {"off", http.StatusNotFound}, {"other", http.StatusNotFound}} {
		if rec := send(s, http.MethodPost, "/api/me/ai-acknowledgements", `{"provider":"`+c.provider+`"}`, dave); rec.Code != c.want {
			t.Errorf("tick %s = %d %s", c.provider, rec.Code, rec.Body)
		}
	}
	if got := offered(); !got[1].Acknowledged {
		t.Errorf("ticked gw not shown: %+v", got)
	}
	if rec := sendJSONKeyed(s, "/api/igloos", "", body, dave); rec.Code != http.StatusAccepted {
		t.Fatalf("ticked = %d %s", rec.Code, rec.Body)
	}
	var acks int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'ai_policy.acknowledge' AND target_id = 'gw'`).Scan(&acks); err != nil || acks != 1 {
		t.Errorf("%d acknowledgements audited, %v", acks, err)
	}

	// Gateway-only (address and switch): Copilot is no longer offered or accepted.
	for k, v := range map[string]string{"ai.gateway_only": `true`, "ai.gateway_url": `"https://ai.firm.example"`} {
		if err := s.settings.Set(t.Context(), k, json.RawMessage(v)); err != nil {
			t.Fatal(err)
		}
	}
	if got := offered(); len(got) != 1 || got[0].Id != "gw" {
		t.Errorf("gateway-only offered %+v", got)
	}
	rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"direct","template_id":"base","settings":{"ai.ai_providers":["copilot"]}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "You may not choose the AI provider copilot") {
		t.Errorf("direct in gateway-only = %d %s", rec.Code, rec.Body)
	}
}

// Spec §12.11: usage per provider, igloo and day, from the egress counts,
// for those who read every igloo.
func TestAIUsageIsSummedPerProviderIglooAndDay(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: reads every igloo
	dave := signIn(t, s, "microsoft", "dave")   // no role
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO ai_providers (id, name, egress_domains, via_gateway, enabled) VALUES ('copilot', 'Copilot', '{*.githubcopilot.com}', false, true);
		INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down)
		SELECT '00000000-0000-0000-0000-0000000000aa', (SELECT id FROM users ORDER BY display_name LIMIT 1), h, date_trunc('day', now()) + m, 2, 10, 100
		FROM (VALUES ('api.githubcopilot.com', interval '1 minute'), ('proxy.githubcopilot.com', interval '2 minutes'),
		             ('pypi.org', interval '3 minutes'), ('api.githubcopilot.com', interval '-100 days')) AS v(h, m)`); err != nil {
		t.Fatal(err)
	}
	const path = "/api/admin/ai-providers/usage"
	if rec := send(s, http.MethodGet, path, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("no role = %d", rec.Code)
	}
	if rec := send(s, http.MethodGet, path+"?days=0", "", carol); rec.Code != http.StatusBadRequest {
		t.Errorf("0 days = %d", rec.Code)
	}
	got := decode[GetAIUsage200JSONResponse](t, send(s, http.MethodGet, path, "", carol))
	if got.Days != 30 || len(got.Usage) != 1 {
		t.Fatalf("usage %+v", got)
	}
	if u := got.Usage[0]; u.Provider != "copilot" || u.Requests != 4 || u.BytesUp != 20 || u.BytesDown != 200 || u.IglooName != "" || u.OwnerName == "" {
		t.Errorf("row %+v", u)
	}
	if got := decode[GetAIUsage200JSONResponse](t, send(s, http.MethodGet, path+"?days=395", "", carol)); len(got.Usage) != 2 {
		t.Errorf("a year back %+v", got)
	}
}

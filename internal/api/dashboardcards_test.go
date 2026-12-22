package api

import (
	"net/http"
	"testing"
	"time"
)

// A card shows the igloo's sites, attached data, template vulnerabilities
// and when idling would stop it (spec §29 Dashboard).
func TestIglooCardsCarryWhatTheDashboardShows(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	id := hostingIgloo(t, s, pool)
	if rec := send(s, http.MethodPost, "/api/igloos/"+id+"/sites", `{"name":"cardboard","type":"live_port","port":8501}`, alice); rec.Code != http.StatusCreated {
		t.Fatalf("site = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `WITH d AS (INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable)
			VALUES ('trades-uat', 'Trades UAT', 'postgres', 'uat', 'confidential', ARRAY['service'], true) RETURNING id)
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, d`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET status = 'running', last_active_at = now(), settings_json = settings_json || '{"igloos.idle_stop_minutes": 60}';
		UPDATE igloos SET template_id = 'base', template_version = '1';
		INSERT INTO templates (id, version, name, flavour, status, vmid, scanned_at, vuln_summary_json)
		VALUES ('base', '1', 'Base', 'base', 'current', 9001, now(), '{"counts":{"critical":1,"high":2,"low":9}}')
		ON CONFLICT (id, version) DO UPDATE SET scanned_at = now(), vuln_summary_json = EXCLUDED.vuln_summary_json`); err != nil {
		t.Fatal(err)
	}
	got := decode[struct{ Igloos []Igloo }](t, call(s, http.MethodGet, "/api/igloos", alice)).Igloos
	if len(got) != 1 {
		t.Fatalf("igloos = %+v", got)
	}
	i := got[0]
	if i.Sites == nil || len(*i.Sites) != 1 || (*i.Sites)[0].Name != "cardboard" || (*i.Sites)[0].Address == "" {
		t.Errorf("sites = %+v", i.Sites)
	}
	if i.Data == nil || len(*i.Data) != 1 || (*i.Data)[0] != "trades-uat" {
		t.Errorf("data = %+v", i.Data)
	}
	if i.TemplateVulnerabilities == nil || i.TemplateVulnerabilities.Critical != 1 || i.TemplateVulnerabilities.High != 2 {
		t.Errorf("vulnerabilities = %+v", i.TemplateVulnerabilities)
	}
	if i.IdleStopAt == nil || time.Until(*i.IdleStopAt) < 55*time.Minute {
		t.Errorf("idle stop = %v", i.IdleStopAt)
	}
}

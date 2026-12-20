package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAnIgloosLanguagesAndUpgradesThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	sum := strings.Repeat("c", 64)
	var id string
	err := pool.QueryRow(ctx, `WITH r AS (INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at, eol_date) VALUES
			('python', '3.12.8', 'deprecated', '`+sum+`', '`+sum+`', false, now(), '2028-10-31'),
			('python', '3.13.1', 'supported', '`+sum+`', '`+sum+`', false, now(), NULL) RETURNING 1)
		INSERT INTO igloos (owner_id, name, status, settings_json, runtimes_json)
		SELECT id, 'alpha', 'stopped', '{"runtimes.allowed": {"python": ["3.*"]}}', '{"python": {"version": "3.12.8", "source": "policy"}}'
		FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id)
	if err == nil {
		_, err = pool.Exec(ctx, `INSERT INTO igloo_runtimes (igloo_id, lang, version, source) VALUES ($1, 'python', '3.12.8', 'policy')`, id)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/igloos/" + id

	rec := call(s, http.MethodGet, base+"/languages", alice)
	got := decode[struct{ Languages []IglooLanguage }](t, rec)
	if rec.Code != http.StatusOK || len(got.Languages) != 1 || got.Languages[0].Status != RuntimeStatusDeprecated ||
		got.Languages[0].EolDate == nil || len(got.Languages[0].Upgrades) != 1 || got.Languages[0].Upgrades[0] != "3.13.1" {
		t.Errorf("languages = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, base+"/languages", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave asking = %d", rec.Code)
	}
	if rec := sendJSONKeyed(s, base+"/languages/python/upgrade", "", `{"version":"3.13.1"}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave upgrading = %d", rec.Code)
	}
	// Only a running igloo is upgraded.
	if rec := sendJSONKeyed(s, base+"/languages/python/upgrade", "", `{"version":"3.13.1"}`, alice); rec.Code != http.StatusConflict {
		t.Errorf("upgrading a stopped igloo = %d %s", rec.Code, rec.Body)
	}
	if rec := sendJSONKeyed(s, base+"/languages/python/upgrade", "", `{"version":"../x"}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad version = %d", rec.Code)
	}
}

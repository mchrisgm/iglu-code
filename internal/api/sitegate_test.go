package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Spec §29.3: firm-wide sharing waits for the tutorials the policies require.
func TestFirmSharingWaitsForTheTraining(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = '{"hosting.max_exposure": "firm", "hosting.audience": "any_user"}';
		UPDATE settings SET value_json = '"firm"' WHERE key = 'hosting.max_exposure';
		INSERT INTO policies (name, kind, fields) VALUES ('Gate', 'grant', '{"hosting.require_tutorials": ["handling-firm-data"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Gate'`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	var passed []string
	s.hosting.Passed = func(context.Context, string) ([]string, error) { return passed, nil }
	base := "/api/igloos/" + igloo + "/sites"
	body := `{"name":"myriskapp","type":"live_port","port":8501,"exposure":"firm"}`
	if rec := send(s, http.MethodPost, base, body, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "exposure" {
		t.Errorf("firm before the tutorial = %d %s", rec.Code, rec.Body)
	}
	got := send(s, http.MethodGet, base, "", alice)
	if !strings.Contains(got.Body.String(), `"locked_tutorials":[{"id":"handling-firm-data","passed":false,"title":"Handling firm data`) {
		t.Errorf("limits = %s", got.Body)
	}
	passed = []string{"handling-firm-data"}
	if rec := send(s, http.MethodPost, base, body, alice); rec.Code != http.StatusCreated || decode[Site](t, rec).EffectiveExposure != "firm" {
		t.Errorf("firm after the tutorial = %d %s", rec.Code, rec.Body)
	}
	// A pass that lapses narrows the site until it is taken again.
	passed = nil
	if got := send(s, http.MethodGet, base, "", alice); !strings.Contains(got.Body.String(), `"effective_exposure":"iglu_users"`) {
		t.Errorf("after the pass lapsed = %s", got.Body)
	}
}

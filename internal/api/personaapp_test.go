package api

import (
	"net/http"
	"testing"
)

// Spec §29.1: an analyst's igloo opens JupyterLab when policy names no default app.
func TestAnAnalystsDefaultAppIsJupyterLab(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO policies (name, kind, fields) VALUES ('Apps', 'grant', '{"workspace.apps": ["vscode", "jupyterlab"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Apps'`)
	app := func() any {
		return decode[SettingsChecked](t, send(s, http.MethodPost, "/api/igloos/validate-settings", `{"settings":{}}`, alice)).Settings["workspace.default_app"]
	}
	if got := app(); got != "vscode" {
		t.Errorf("no persona = %v", got)
	}
	send(s, http.MethodPut, "/api/me/onboarding", `{"persona":"analyst"}`, alice)
	if got := app(); got != "jupyterlab" {
		t.Errorf("analyst = %v", got)
	}
	exec(`UPDATE policies SET fields = fields || '{"workspace.default_app": "vscode"}' WHERE name = 'Apps'`)
	if got := app(); got != "vscode" {
		t.Errorf("policy's default = %v", got)
	}
}

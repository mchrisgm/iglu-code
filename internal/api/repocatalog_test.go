package api

import (
	"net/http"
	"testing"
)

func TestRepoLocationsAndTemplates(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}

	loc := `{"id":"quant","name":"Quant Research","provider":"azure_devops","org":"firm","ado_project":"QuantResearch"}`
	expect("an auditor creates", http.MethodPost, "/api/admin/repo-locations", loc, erin, http.StatusForbidden, "forbidden")
	expect("no project", http.MethodPost, "/api/admin/repo-locations", `{"id":"x","name":"X","provider":"azure_devops","org":"firm"}`, carol, http.StatusUnprocessableEntity, "invalid")
	rec := send(s, http.MethodPost, "/api/admin/repo-locations", loc, carol)
	if got := decode[RepoLocation](t, rec); rec.Code != http.StatusCreated || *got.DefaultBranch != "main" || !*got.Enabled || string(*got.DefaultVisibility) != "private" {
		t.Fatalf("POST location = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListRepoLocations200JSONResponse](t, send(s, http.MethodGet, "/api/admin/repo-locations", "", erin)); len(list.Locations) != 1 {
		t.Errorf("locations = %+v", list)
	}
	change := `{"name":"Quant Research","provider":"azure_devops","org":"firm","ado_project":"QuantResearch","allowed_visibilities":["private","internal"],"enabled":false,"version":1}`
	if rec := send(s, http.MethodPut, "/api/admin/repo-locations/quant", change, carol); rec.Code != http.StatusOK || *decode[RepoLocation](t, rec).Enabled {
		t.Errorf("PUT location = %d %s", rec.Code, rec.Body)
	}
	expect("delete location", http.MethodDelete, "/api/admin/repo-locations/quant", "", carol, http.StatusNoContent, "")

	list := decode[ListRepoTemplates200JSONResponse](t, send(s, http.MethodGet, "/api/admin/repo-templates", "", erin))
	if len(list.Templates) != 6 || list.Templates[0].Source != "builtin" {
		t.Fatalf("built-in starters = %+v", list.Templates)
	}
	expect("a built-in by create", http.MethodPost, "/api/admin/repo-templates", `{"id":"mine","name":"Mine","source":"builtin","ref":"blank"}`, carol, http.StatusUnprocessableEntity, "invalid")
	expect("delete a built-in", http.MethodDelete, "/api/admin/repo-templates/blank", "", carol, http.StatusConflict, "builtin")
	rec = send(s, http.MethodPut, "/api/admin/repo-templates/blank", `{"name":"Blank","ref":"elsewhere","enabled":false,"version":1}`, carol)
	if got := decode[RepoTemplate](t, rec); rec.Code != http.StatusOK || *got.Ref != "blank" || *got.Enabled || got.Source != "builtin" {
		t.Errorf("switching off a built-in = %d %s", rec.Code, rec.Body)
	}
	tpl := `{"id":"svc","name":"Service template","source":"template_repo","ref":"firm/service-template","placeholders":["project"]}`
	if rec := send(s, http.MethodPost, "/api/admin/repo-templates", tpl, carol); rec.Code != http.StatusCreated {
		t.Fatalf("POST template = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Svc', 'grant', '{"projects.repo_templates": ["svc"]}')`); err != nil {
		t.Fatal(err)
	}
	expect("a template a policy names", http.MethodDelete, "/api/admin/repo-templates/svc", "", carol, http.StatusConflict, "in_use")
}

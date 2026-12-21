package api

import (
	"net/http"
	"testing"
)

func TestImportBringsBackTheProjectsCatalogues(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	ctx := t.Context()
	for _, c := range []struct{ path, body string }{
		{"/api/admin/naming-rules", `{"id":"quant-repos","name":"Quant","applies_to":"repo","template":"quant-{project|kebab}","user_editable":"editable_within_rules"}`},
		{"/api/admin/repo-locations", `{"id":"quant","name":"Quant Research","provider":"azure_devops","org":"firm","ado_project":"QuantResearch"}`},
	} {
		if rec := send(s, http.MethodPost, c.path, c.body, carol); rec.Code != http.StatusCreated {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["naming_rules","repo_locations","repo_templates"]}`, carol).Body.Bytes()

	// Since the export: the rule changed, the location went and a template came.
	if rec := send(s, http.MethodPut, "/api/admin/naming-rules/quant-repos", `{"name":"Quant","applies_to":"repo","template":"q-{project}","version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the rule = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, "/api/admin/repo-locations/quant", "", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the location = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/repo-templates", `{"id":"firm-starter","name":"Firm starter","source":"template_repo","ref":"firm/starter"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("template = %d %s", rec.Code, rec.Body)
	}

	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	want := map[string]ImportValidationObjectsAction{"naming-rules/quant-repos": "update", "repo-locations/quant": "create",
		"repo-templates/python-package": "unchanged"}
	for path, action := range want {
		if got[path] != action {
			t.Fatalf("diff = %v, want %v", got, want)
		}
	}
	if _, ok := got["repo-templates/firm-starter"]; ok {
		t.Errorf("mirror mode would delete a starter: %v", got)
	}
	rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if r, err := s.namingRules.Get(ctx, "quant-repos"); err != nil || r.Template != "quant-{project|kebab}" || r.UserEditable != "editable_within_rules" {
		t.Errorf("the rule = %+v %v", r, err)
	}
	if l, err := s.repoLocations.Get(ctx, "quant"); err != nil || l.ADOProject != "QuantResearch" {
		t.Errorf("the location = %+v %v", l, err)
	}
	if _, err := s.repoTemplates.Get(ctx, "firm-starter"); err != nil {
		t.Errorf("the starter added since went: %v", err)
	}
}

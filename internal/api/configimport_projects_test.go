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
		{"/api/admin/branch-protection-profiles", `{"id":"reviewed","name":"Reviewed","require_pull_requests":true,"min_reviewers":2,"block_force_push":true,"required_checks":["code quality"]}`},
		{"/api/admin/repo-locations", `{"id":"quant","name":"Quant Research","provider":"azure_devops","org":"firm","ado_project":"QuantResearch","branch_protection_profile_id":"reviewed"}`},
	} {
		if rec := send(s, http.MethodPost, c.path, c.body, carol); rec.Code != http.StatusCreated {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["naming_rules","branch_protection_profiles","repo_locations","repo_templates"]}`, carol).Body.Bytes()

	// Since the export: the rule changed, the location went and a template came.
	if rec := send(s, http.MethodPut, "/api/admin/naming-rules/quant-repos", `{"name":"Quant","applies_to":"repo","template":"q-{project}","version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the rule = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, "/api/admin/repo-locations/quant", "", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the location = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, "/api/admin/branch-protection-profiles/reviewed", "", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the profile = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/admin/branch-protection-profiles", `{"id":"later","name":"Later","require_pull_requests":true,"min_reviewers":0,"block_force_push":false}`},
		{"/api/admin/repo-locations", `{"id":"later","name":"Later","provider":"github","org":"firm","branch_protection_profile_id":"later"}`},
	} {
		if rec := send(s, http.MethodPost, c.path, c.body, carol); rec.Code != http.StatusCreated {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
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
		"branch-protection-profiles/reviewed": "create", "branch-protection-profiles/later": "delete",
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
	if p, err := s.protections.Get(ctx, "reviewed"); err != nil || p.MinReviewers != 2 || len(p.RequiredChecks) != 1 {
		t.Errorf("the branch protection profile = %+v %v", p, err)
	}
	if _, err := s.protections.Get(ctx, "later"); err == nil {
		t.Error("mirror mode left a profile the bundle does not have")
	}
	if l, err := s.repoLocations.Get(ctx, "quant"); err != nil || l.ADOProject != "QuantResearch" || l.ProtectionID != "reviewed" {
		t.Errorf("the location = %+v %v", l, err)
	}
	if _, err := s.repoTemplates.Get(ctx, "firm-starter"); err != nil {
		t.Errorf("the starter added since went: %v", err)
	}
}

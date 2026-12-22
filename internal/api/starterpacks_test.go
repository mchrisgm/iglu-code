package api

import (
	"bytes"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/projects"
)

func TestAStarterPackTravelsWithItsTemplateOnRequest(t *testing.T) {
	s, pool := changeServer(t)
	s.export.Archives = s.repoTemplates.Archives
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	archive, err := projects.BuiltinArchive("python-package")
	if err != nil {
		t.Fatal(err)
	}
	ref := decode[UploadRepoTemplateArchive201JSONResponse](t, uploadStarter(s, archive, carol)).Ref
	if rec := send(s, http.MethodPost, "/api/admin/repo-templates", `{"id":"firm-up","name":"Firm upload","source":"upload","ref":"`+ref+`"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("template = %d %s", rec.Code, rec.Body)
	}
	plain := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["repo_templates"]}`, carol).Body.Bytes()
	if bytes.Contains(plain, []byte("repo-template-archives/")) {
		t.Error("a starter pack travelled unasked")
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["repo_templates"],"starter_packs":true}`, carol).Body.Bytes()

	// Another Iglu has neither.
	if _, err := pool.Exec(t.Context(), `DELETE FROM repo_templates WHERE id = 'firm-up'; DELETE FROM repo_template_archives`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, "Bring the starter", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s (%v)", rec.Code, rec.Body, v.Problems)
	}
	if back, err := s.repoTemplates.Archives.Open(t.Context(), ref); err != nil || !bytes.Equal(back, archive) {
		t.Fatalf("archive = %d bytes, %v", len(back), err)
	}
}

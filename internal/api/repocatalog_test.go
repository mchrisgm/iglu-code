package api

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/projects"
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
	if len(list.Templates) != 8 || list.Templates[0].Source != "builtin" {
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

func uploadStarter(s *Server, body []byte, who *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/admin/repo-templates/archives", bytes.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/gzip")
	req.AddCookie(who)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAnAdminUploadsAStarter(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	archive, err := projects.BuiltinArchive("python-package")
	if err != nil {
		t.Fatal(err)
	}
	if rec := uploadStarter(s, archive, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor uploads = %d", rec.Code)
	}
	rec := uploadStarter(s, archive, carol)
	got := decode[UploadRepoTemplateArchive201JSONResponse](t, rec)
	if rec.Code != http.StatusCreated || len(got.Ref) != 64 || got.Files < 5 || got.Bytes != len(archive) {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	// Stored sealed, and opened as it was.
	if back, err := s.repoTemplates.Archives.Open(t.Context(), got.Ref); err != nil || !bytes.Equal(back, archive) {
		t.Errorf("open = %d bytes, %v", len(back), err)
	}

	var evil bytes.Buffer
	zw := gzip.NewWriter(&evil)
	tw := tar.NewWriter(zw)
	_ = tw.WriteHeader(&tar.Header{Name: "../x", Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = zw.Close()
	for what, body := range map[string][]byte{"not gzip": []byte("plain"), "leads outside": evil.Bytes()} {
		if rec := uploadStarter(s, body, carol); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", what, rec.Code, rec.Body)
		}
	}
	if rec := uploadStarter(s, bytes.Repeat([]byte{0}, projects.ArchiveMaxBytes+1), carol); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large = %d", rec.Code)
	}

	tpl := `{"id":"house","name":"House style","source":"upload","ref":"` + got.Ref + `","placeholders":["project"]}`
	if rec := send(s, http.MethodPost, "/api/admin/repo-templates", tpl, carol); rec.Code != http.StatusCreated {
		t.Errorf("POST upload template = %d %s", rec.Code, rec.Body)
	}
	bad := `{"id":"ghost","name":"Ghost","source":"upload","ref":"` + string(bytes.Repeat([]byte("a"), 64)) + `"}`
	if rec := send(s, http.MethodPost, "/api/admin/repo-templates", bad, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an upload template with no archive = %d %s", rec.Code, rec.Body)
	}
}

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func upload(s *Server, target string, body []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAnAdminValidatesABundleBeforeImporting(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: config.import
	erin := signIn(t, s, "microsoft", "erin")   // auditor: config.export only
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"settings":["all"],"kinds":["policies","groups","roles"]}`, erin).Body.Bytes()
	const path = "/api/admin/import/validate"

	if rec := upload(s, path, bundle, erin); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.import = %d", rec.Code)
	}
	rec := upload(s, path, bundle, carol)
	var v ImportValidation
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		t.Fatalf("validate = %d %s", rec.Code, rec.Body)
	}
	if v.Id == nil || v.Signature.Status != "trusted" || len(v.Problems) != 0 || len(v.Objects) == 0 || v.Manifest.Counts == nil {
		t.Fatalf("validation = %s", rec.Body)
	}
	for _, o := range v.Objects {
		if o.Action != "unchanged" {
			t.Errorf("%s: %s", o.Path, o.Action)
		}
	}
	if rec := upload(s, path, []byte("not a bundle"), carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not a zip") {
		t.Fatalf("not a bundle = %d %s", rec.Code, rec.Body)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'config.import_validate'`).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("audited %d, %v", audited, err)
	}
	if rec := upload(s, path, bytes.Repeat([]byte{0}, maxBundleBytes+1), carol); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a bundle over the limit = %d", rec.Code)
	}
}

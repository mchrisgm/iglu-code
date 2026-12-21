package api

import (
	"archive/zip"
	"bytes"
	"net/http"
	"testing"
)

func TestAPrivacyOfficerExportsAPersonsData(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // an admin, who is not a privacy officer
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	if rec := call(s, http.MethodGet, "/api/admin/users/"+daveID+"/personal-data", carol); rec.Code != http.StatusForbidden {
		t.Errorf("an admin without privacy.manage = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'privacy_officer' AND u.display_name = 'Carol Clark'`); err != nil {
		t.Fatal(err)
	}
	carol = signIn(t, s, "microsoft", "carol")
	rec := call(s, http.MethodGet, "/api/admin/users/"+daveID+"/personal-data", carol)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export = %d %s", rec.Code, rec.Body)
	}
	if z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); err != nil || len(z.File) != 2 {
		t.Fatalf("zip: %v", err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'privacy.export' AND target_id = $1`, daveID).Scan(&n); err != nil || n != 1 {
		t.Errorf("privacy.export events = %d, %v", n, err)
	}
	if rec := call(s, http.MethodGet, "/api/admin/users/00000000-0000-0000-0000-000000000009/personal-data", carol); rec.Code != http.StatusNotFound {
		t.Errorf("unknown person = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/users/"+daveID+"/personal-data", dave); rec.Code != http.StatusForbidden {
		t.Errorf("without privacy.manage = %d", rec.Code)
	}
}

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
	if runs := decode[struct {
		Runs      []PurgeRun
		Retention []RetentionPeriod
	}](t, call(s, http.MethodGet, "/api/admin/privacy/purges", carol)); len(runs.Retention) != 10 || runs.Runs == nil {
		t.Errorf("purge runs = %+v", runs)
	}
	if rec := call(s, http.MethodGet, "/api/admin/users/00000000-0000-0000-0000-000000000009/personal-data", carol); rec.Code != http.StatusNotFound {
		t.Errorf("unknown person = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/users/"+daveID+"/personal-data", dave); rec.Code != http.StatusForbidden {
		t.Errorf("without privacy.manage = %d", rec.Code)
	}
}

func TestAPrivacyOfficerErasesAPerson(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "carol")
	daveID := userID(t, pool, "Dave Diaz")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'privacy_officer' AND u.display_name = 'Carol Clark'`); err != nil {
		t.Fatal(err)
	}
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(t.Context(), `INSERT INTO igloos (owner_id, name, status, legal_hold) VALUES ($1, 'held', 'stopped', true)`, daveID); err != nil {
		t.Fatal(err)
	}
	check := decode[ErasureCheck](t, call(s, http.MethodGet, "/api/admin/users/"+daveID+"/erasure", carol))
	if len(check.Blockers) != 1 || check.Blockers[0].Code != "legal_hold" || check.Erasure != nil {
		t.Fatalf("check = %+v", check)
	}
	rec := send(s, http.MethodPost, "/api/admin/users/"+daveID+"/erasure", "", carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "blocked" || got.Details == nil {
		t.Fatalf("blocked erase = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM igloos WHERE owner_id = $1`, daveID); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, "/api/admin/users/"+daveID+"/erasure", "", carol)
	if e := decode[Erasure](t, rec); rec.Code != http.StatusOK || e.FinishedAt == nil || e.Certificate == nil {
		t.Fatalf("erase = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/users/"+daveID+"/erasure", "", carol); rec.Code != http.StatusOK {
		t.Errorf("erasing again = %d, want the finished erasure", rec.Code)
	}
	if list := decode[struct{ Erasures []Erasure }](t, call(s, http.MethodGet, "/api/admin/privacy/erasures", carol)); len(list.Erasures) != 1 {
		t.Errorf("erasures = %+v", list)
	}
	if rec := send(s, http.MethodPost, "/api/admin/users/"+userID(t, pool, "Carol Clark")+"/erasure", "", carol); rec.Code != http.StatusConflict {
		t.Errorf("erasing yourself = %d", rec.Code)
	}
}

func TestAPersonSeesAndDownloadsTheirOwnData(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	mine := decode[MyData](t, call(s, http.MethodGet, "/api/me/data", dave))
	if mine.Holds["profile"] != 1 || mine.Holds["identities"] != 1 || len(mine.Retention) == 0 {
		t.Errorf("my data = %+v", mine)
	}
	rec := call(s, http.MethodGet, "/api/me/data/export", dave)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("my export = %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'privacy.export' AND details_json->>'self' = 'true'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("own exports audited = %d, %v", n, err)
	}
	if rec := call(s, http.MethodGet, "/api/admin/privacy/purges", dave); rec.Code != http.StatusForbidden {
		t.Errorf("purge runs without privacy.manage = %d", rec.Code)
	}
}

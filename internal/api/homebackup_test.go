package api

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/backup"
)

func TestTheOwnerSetsUpBackups(t *testing.T) {
	t.Setenv("IGLU_ENC_KEYS", "k1:QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=")
	s, pool := homeServer(t)
	device := enter(t, s)
	const path = "/api/home/backup"
	if got := decode[GetHomeBackup200JSONResponse](t, nearby(s, http.MethodGet, path, "", nil, device)); got.Passphrase || got.Folder != "" || got.LastAt != nil || got.Problem != nil {
		t.Errorf("before = %+v", got)
	}
	says(t, nearby(s, http.MethodGet, path+"/file", "", nil, device), http.StatusConflict, "no_passphrase")
	folder := filepath.Join(t.TempDir(), "iglu")
	says(t, nearby(s, http.MethodPut, path, `{"folder":"`+folder+`"}`, nil, device), http.StatusBadRequest, "wrong_folder")

	// A device that was left open is not enough to read every secret.
	says(t, nearby(s, http.MethodPut, path, `{"passphrase":"a dozen or more"}`, nil, device), http.StatusForbidden, "wrong_passcode")
	says(t, nearby(s, http.MethodPut, path, `{"passphrase":"short","passcode":"246810"}`, nil, device), http.StatusBadRequest, "weak_passphrase")
	rec := nearby(s, http.MethodPut, path, `{"passphrase":"a dozen or more","passcode":"246810"}`, nil, device)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || !got.Passphrase {
		t.Fatalf("a passphrase = %d %+v", rec.Code, got)
	}

	rec = nearby(s, http.MethodGet, path+"/file", "", nil, device)
	if name := rec.Header().Get("Content-Disposition"); rec.Code != http.StatusOK || !strings.Contains(name, `filename="iglu-backup-`) || !strings.HasSuffix(name, `.tar.gz.age"`) {
		t.Fatalf("the file = %d %v", rec.Code, rec.Header())
	}
	if file, err := backup.Open(bytes.NewReader(rec.Body.Bytes()), "a dozen or more"); err != nil || file.Manifest.Of != "Robin" {
		t.Errorf("the file is %+v, %v", file, err)
	}

	says(t, nearby(s, http.MethodPut, path, `{"folder":"iglu"}`, nil, device), http.StatusBadRequest, "wrong_folder")
	rec = nearby(s, http.MethodPut, path, `{"folder":"`+folder+`"}`, nil, device)
	files, err := os.ReadDir(folder)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Folder != folder || got.LastAt == nil || err != nil || len(files) != 1 {
		t.Errorf("a folder = %d %+v, with %v, %v", rec.Code, got, files, err)
	}
	rec = nearby(s, http.MethodPut, path, `{"folder":""}`, nil, device)
	if got := decode[SetHomeBackup200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Folder != "" || got.LastAt != nil || !got.Passphrase {
		t.Errorf("no folder = %d %+v", rec.Code, got)
	}

	var events string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action || ' ' || outcome || ' ' || details_json::text, E'\n' ORDER BY id) FROM audit_events WHERE action LIKE 'home.backup%'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(events, "a dozen") || strings.Count(events, "home.backup ") != 2 || strings.Count(events, "home.backup_setup success") != 3 || strings.Count(events, "home.backup_setup denied") != 1 {
		t.Errorf("the audit log has\n%s", events)
	}
}

package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/scripts"
)

// The helper runs the script operators run, with the storages Iglu named and
// the drive folder, and passes on what it prints.
func TestStorageEncryptionCheckRunsTheHostScript(t *testing.T) {
	s := server(t)
	var ran []string
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append([]string{name}, args...)
		return []byte(`{"version":1,"node":"pve1","checked_at":"2026-12-23T01:00:00Z","storages":[{"id":"igloos","type":"zfspool","encrypted":true,"cipher":"aes-256-gcm","keys_loaded":true,"detail":"ZFS dataset rpool/igloos"}],"paths":[]}`), nil
	}
	rec := post(t, s.Handler(), "storage_encryption_check", hostapi.EncryptionCheck{Storages: []string{"igloos", "backups"}})
	want := []string{"/bin/sh", "-c", scripts.CheckStorageEncryption, "check-storage-encryption",
		"--storage", "igloos", "--storage", "backups", "--path", hostapi.DrivesRoot}
	if rec.Code != http.StatusOK || !slices.Equal(ran, want) {
		t.Fatalf("%d %s, ran %q", rec.Code, rec.Body, ran)
	}
	var got hostapi.EncryptionReport
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Storages) != 1 || !got.Storages[0].Encrypted || got.Storages[0].Cipher != "aes-256-gcm" {
		t.Errorf("report %+v, %v", got, err)
	}
}

func TestStorageEncryptionCheckRefusals(t *testing.T) {
	s := server(t)
	s.Output = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("exit status 127") }
	h := s.Handler()
	for _, bad := range []string{"", "a;reboot", "--path", "a b"} {
		if rec := post(t, h, "storage_encryption_check", hostapi.EncryptionCheck{Storages: []string{bad}}); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if rec := post(t, h, "storage_encryption_check", hostapi.EncryptionCheck{Storages: []string{"igloos"}}); rec.Code != http.StatusBadGateway {
		t.Errorf("a script that failed: %d %s", rec.Code, rec.Body)
	}
	s.Output = func(context.Context, string, ...string) ([]byte, error) { return []byte("not JSON"), nil }
	if rec := post(t, h, "storage_encryption_check", hostapi.EncryptionCheck{}); rec.Code != http.StatusBadGateway {
		t.Errorf("a script that printed no report: %d %s", rec.Code, rec.Body)
	}
}

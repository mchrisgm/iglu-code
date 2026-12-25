package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §49.2: the server makes a backup too, for a company as well.
func TestBackUpWritesOneNewFile(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	file := filepath.Join(t.TempDir(), "iglu.tar.gz.age")
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "IGLU_BASE_URL": "https://iglu.firm.example", "stdin": "too short\n"}

	if code, _, errs := admin(env, "backup", file); code != 1 || !strings.Contains(errs, "12 characters") {
		t.Errorf("a short passphrase = %d %q", code, errs)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a backup that failed left its file: %v", err)
	}

	// Without the company's address, the backup could not be put back.
	env["stdin"] = "correct horse battery\n"
	address := env["IGLU_BASE_URL"]
	delete(env, "IGLU_BASE_URL")
	if code, _, errs := admin(env, "backup", file); code != 1 || !strings.Contains(errs, "IGLU_BASE_URL") {
		t.Errorf("without the address = %d %q", code, errs)
	}
	env["IGLU_BASE_URL"] = address
	code, out, errs := admin(env, "backup", file)
	if code != 0 || strings.Contains(out+errs, "correct horse") {
		t.Fatalf("a backup = %d %q %q, want 0 without the passphrase in it", code, out, errs)
	}
	f, err := os.Open(file) //nolint:gosec // G304: made above
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if about, err := f.Stat(); err != nil || about.Mode().Perm() != 0o600 {
		t.Errorf("the file is for %v (%v), want only its owner", about.Mode(), err)
	}
	b, err := backup.Open(f, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if b.Manifest.Home || b.Manifest.Of != "https://iglu.firm.example" || b.Keys != oldKey || b.Environment["IGLU_BASE_URL"] != "https://iglu.firm.example" {
		t.Errorf("it is of %+v with %v", b.Manifest, b.Environment)
	}

	// A backup in its place would be gone.
	if code, _, errs := admin(env, "backup", file); code != 1 || !strings.Contains(errs, "exists") {
		t.Errorf("the same file again = %d %q", code, errs)
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'home.backup' AND details_json ->> 'to' = $1 AND details_json ? 'host'`, file).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d audit events (%v), want 1", events, err)
	}
}

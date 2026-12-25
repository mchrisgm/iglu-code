package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §44.2: whoever forgot the passcode sets a new one on the
// server, where the keys may be in the data folder instead of the environment.
func TestHomePasscodeSetsANewOne(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "enc-keys"), []byte(oldKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_DATA_DIR": folder, "stdin": "975310\n"}
	if code, _, errs := admin(env, "home", "passcode"); code != 1 || !strings.Contains(errs, "not in home mode") {
		t.Fatalf("at a company = %d %q", code, errs)
	}

	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Robin') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"home"'), ('identity.login_providers', '["home"]')`); err != nil {
		t.Fatal(err)
	}
	h := home.New(pool, keys)
	if err := h.Save(ctx, home.Setup{Home: true, OwnerID: owner, Passcode: "246810"}); err != nil {
		t.Fatal(err)
	}

	if code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_DATA_DIR": folder, "stdin": "111111\n"}, "home", "passcode"); code != 1 || !strings.Contains(errs, "easy to guess") {
		t.Errorf("a passcode that is easy to guess = %d %q", code, errs)
	}
	if code, out, errs := admin(env, "home", "passcode"); code != 0 || strings.Contains(out+errs, "975310") {
		t.Fatalf("a new passcode = %d %q %q, want 0 without the passcode in it", code, out, errs)
	}
	if _, err := h.Enter(ctx, "975310"); err != nil {
		t.Errorf("the new passcode: %v", err)
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'home.passcode' AND details_json ? 'host'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d audit events (%v), want 1", events, err)
	}
	for _, command := range [][]string{{"company-provider", "microsoft"}, {"breakglass", "setup"}, {"breakglass", "enable"}} {
		if code, _, errs := admin(env, command...); code != 1 || !strings.Contains(errs, "one person at home") {
			t.Errorf("%v at home = %d %q", command, code, errs)
		}
	}
}

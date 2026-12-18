package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// Two well-formed keys: 32 bytes of 0x01 and of 0x02.
const (
	oldKey = "old:AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	newKey = "new:AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="
)

// admin runs the tool with the given environment.
func admin(env map[string]string, args ...string) (code int, stdout, stderr string) {
	var out, errs bytes.Buffer
	code = run(context.Background(), args, func(k string) string { return env[k] }, strings.NewReader(env["stdin"]), &out, &errs)
	return code, out.String(), errs.String()
}

// databaseWithToken is a prepared database where one person signed in while
// oldKey was the only key.
func databaseWithToken(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	url := storetest.NewDatabase(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	alice := identity.Profile{Provider: identity.Microsoft, Subject: "oid-alice", Login: "alice@firm.example", DisplayName: "Alice Adams", RefreshToken: "refresh-one"}
	if _, err := people.SignIn(ctx, alice, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	return url
}

func TestRotateKeysSealsStoredTokensWithTheNewestKey(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey + "," + oldKey}

	code, out, errs := admin(env, "rotate-keys")
	if code != 0 || !strings.Contains(out, "1 stored secret") {
		t.Fatalf("first run: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	code, out, errs = admin(env, "rotate-keys")
	if code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", code, out, errs)
	}
	// With the old key retired the token must still be current.
	env["IGLU_ENC_KEYS"] = newKey
	if code, out, errs := admin(env, "rotate-keys"); code != 0 || !strings.Contains(out, "Nothing to do") {
		t.Fatalf("after retiring the old key: exit %d, stdout %q, stderr %q", code, out, errs)
	}
}

func TestRotateKeysFailsLoudlyWhenAKeyWasRemovedTooEarly(t *testing.T) {
	url := databaseWithToken(t)
	code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey}, "rotate-keys")
	if code != 1 || !strings.Contains(errs, "1 stored secret") || !strings.Contains(errs, "unchanged") {
		t.Fatalf("exit %d, stderr %q; want exit 1 naming the token that could not be opened", code, errs)
	}
}

func TestRotateKeysNamesEveryConfigurationProblemWithoutRepeatingKeys(t *testing.T) {
	code, _, errs := admin(map[string]string{"IGLU_ENC_KEYS": "bad:c2hvcnQ="}, "rotate-keys")
	if code != 2 || !strings.Contains(errs, "IGLU_DATABASE_URL") || !strings.Contains(errs, "IGLU_ENC_KEYS") {
		t.Fatalf("exit %d, stderr %q; want exit 2 naming both variables", code, errs)
	}
	if strings.Contains(errs, "c2hvcnQ=") {
		t.Error("the error repeats key material")
	}
}

func TestUnknownCommandsPrintUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"frobnicate"}, {"rotate-keys", "extra"}} {
		if code, _, errs := admin(nil, args...); code != 2 || !strings.Contains(errs, "rotate-keys") {
			t.Errorf("args %q: exit %d, stderr %q; want exit 2 and the usage", args, code, errs)
		}
	}
}

func TestVerifyAuditArchiveChecksEachFile(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	l := audit.New(pool, keys)
	l.Now = func() time.Time { return time.Now().AddDate(0, 0, -100) }
	if err := l.Write(ctx, audit.Event{Action: "settings.change", Outcome: audit.Success}, audit.Event{Action: "settings.change", Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	l.Now = time.Now
	dir := t.TempDir()
	if n, err := l.Purge(ctx, 30, dir); err != nil || n != 2 {
		t.Fatalf("purge = %d %v", n, err)
	}
	good := filepath.Join(dir, "audit-archive-1-2.jsonl")
	if code, out, errs := admin(nil, "verify-audit-archive", good); code != 0 || !strings.Contains(out, "2 events, chain intact") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errs)
	}
	raw, err := os.ReadFile(good) // #nosec G304 -- the test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "changed.jsonl")
	changed := bytes.Replace(raw, []byte("settings.change"), []byte("settings.chango"), 1)
	if err := os.WriteFile(bad, changed, 0o600); err != nil { // #nosec G703 -- the test's own temporary file
		t.Fatal(err)
	}
	if code, out, _ := admin(nil, "verify-audit-archive", good, bad); code != 1 || !strings.Contains(out, "broken at event 1") {
		t.Fatalf("exit %d, out %q; want 1 and the break", code, out)
	}
	if code, _, _ := admin(nil, "verify-audit-archive"); code != 2 {
		t.Fatalf("no file: exit %d, want 2", code)
	}
}

func TestTemplateRegisterKeepsOnlyTheKeyHash(t *testing.T) {
	url := databaseWithToken(t)
	key := "an-enrolment-key-printed-by-build-template-0123"
	env := map[string]string{"IGLU_DATABASE_URL": url, "stdin": key + "\n"}
	code, out, errs := admin(env, "template", "register", "--id", "base", "--version", "2026.12.1", "--vmid", "9000", "--build-id", "b7", "--name", "Base")
	if code != 0 || !strings.Contains(out, "Registered template base 2026.12.1") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	pool, err := store.Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var hash []byte
	var flavour string
	if err := pool.QueryRow(context.Background(), "SELECT enrol_key_hash, flavour FROM templates WHERE id = 'base'").Scan(&hash, &flavour); err != nil {
		t.Fatal(err)
	}
	if len(hash) != 32 || bytes.Contains(hash, []byte(key)) || flavour != "base" {
		t.Errorf("hash %x, flavour %q", hash, flavour)
	}
	if code, _, _ := admin(env, "template", "register", "--id", "base", "--version", "2026.12.1", "--vmid", "9000", "--build-id", "b7", "--name", "Base"); code != 1 {
		t.Errorf("registering the same version twice gave %d", code)
	}
	if code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "stdin": "short\n"}, "template", "register", "--id", "x", "--version", "1", "--vmid", "9001", "--build-id", "b", "--name", "X"); code != 1 || !strings.Contains(errs, "shorter than 32") {
		t.Errorf("a short key gave %d %s", code, errs)
	}
	if code, _, _ := admin(env, "template", "register", "--id", "base"); code != 2 {
		t.Errorf("missing flags gave %d", code)
	}
}

func TestInternalCAPrintsOneStableCertificate(t *testing.T) {
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}
	code, first, errs := admin(env, "internal-ca")
	if code != 0 || !strings.HasPrefix(first, "-----BEGIN CERTIFICATE-----") {
		t.Fatalf("code %d\n%s\n%s", code, first, errs)
	}
	if _, again, _ := admin(env, "internal-ca"); again != first {
		t.Error("a second call printed another CA")
	}
	// rotate-keys moves the CA key to the new key too.
	rot := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey + "," + oldKey}
	if code, out, errs := admin(rot, "rotate-keys"); code != 0 || !strings.Contains(out, "2 stored secrets") {
		t.Errorf("rotate-keys: %d %s %s", code, out, errs)
	}
	if _, after, _ := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey}, "internal-ca"); after != first {
		t.Error("after rotation the CA cannot be read with the new key alone")
	}
}

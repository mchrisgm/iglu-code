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
	"github.com/mchrisgm/iglu-code/internal/roles"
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

func TestTemplateImportScanStoresTheSummaryDeprecatesAndAlertsAdmins(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := roles.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, vmid) VALUES ('base', '2026.12.1', 'Base', 'base', 9000);
		INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'admin'`); err != nil {
		t.Fatal(err)
	}
	report := `{"SchemaVersion": 2, "Results": [{"Target": "debian", "Vulnerabilities": [
		{"VulnerabilityID": "CVE-2024-0001", "PkgName": "openssl", "InstalledVersion": "3.0.11-1", "FixedVersion": "3.0.15-1", "Severity": "CRITICAL"},
		{"VulnerabilityID": "CVE-2024-0003", "PkgName": "curl", "InstalledVersion": "7.88.1", "Severity": "HIGH"}]}]}`
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "stdin": report}

	code, out, errs := admin(env, "template", "import-scan", "--id", "base", "--version", "2026.12.1")
	if code != 0 || !strings.Contains(out, "1 critical, 1 high") || !strings.Contains(out, "now deprecated") {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	var status, audited, notice string
	if err := pool.QueryRow(ctx, `SELECT (SELECT status FROM templates WHERE id = 'base'),
		(SELECT details_json::text FROM audit_events WHERE action = 'template.scan'),
		(SELECT title FROM notifications WHERE kind = 'alert.template_vulnerable')`).Scan(&status, &audited, &notice); err != nil {
		t.Fatal(err)
	}
	if status != "deprecated" || !strings.Contains(audited, `"deprecated": true`) || !strings.Contains(notice, "base 2026.12.1") {
		t.Errorf("status %q, audit %s, notice %q", status, audited, notice)
	}

	// A rescan stores the newer summary and alerts nobody again.
	if code, out, _ := admin(env, "template", "import-scan", "--id", "base", "--version", "2026.12.1"); code != 0 || strings.Contains(out, "now deprecated") {
		t.Errorf("rescan: %d %s", code, out)
	}
	var notices int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'alert.template_vulnerable'`).Scan(&notices); err != nil || notices != 1 {
		t.Errorf("%d notices, %v", notices, err)
	}

	for what, args := range map[string][]string{
		"no version":        {"template", "import-scan", "--id", "base"},
		"a missing version": {"template", "import-scan", "--id", "base", "--version", "1"},
	} {
		if code, _, _ := admin(env, args...); code == 0 {
			t.Errorf("%s was accepted", what)
		}
	}
	env["stdin"] = `{"spdxVersion": "SPDX-2.3"}`
	if code, _, errs := admin(env, "template", "import-scan", "--id", "base", "--version", "2026.12.1"); code != 1 || !strings.Contains(errs, "Grype") {
		t.Errorf("another scanner's report gave %d %s", code, errs)
	}
}

// What scripts/check-storage-encryption.sh prints goes in here (spec §18).
func TestStorageImportCheckStoresAndAuditsTheReport(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	report := `{"version":1,"node":"pve1","checked_at":"` + time.Now().UTC().Format(time.RFC3339) + `",
		"storages":[{"id":"igloos","type":"lvmthin","encrypted":true,"cipher":"aes-xts-plain64","keys_loaded":true,"detail":"LUKS2"},
		            {"id":"backups","type":"dir","encrypted":false,"cipher":"","keys_loaded":false,"detail":"/dev/sdb1 is not encrypted"}],
		"paths":[{"path":"/srv/iglu/drives","marker":"","encrypted":true,"cipher":"aes-xts-plain64","keys_loaded":true,"detail":"LUKS2"}]}`
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "stdin": report}
	code, out, errs := admin(env, "storage", "import-check")
	if code != 0 || out != "Stored the check of pve1: 2 of 3 encrypted.\nNot encrypted: backups (/dev/sdb1 is not encrypted)\n" {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	var kept int
	var audited string
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM storage_checks WHERE node = 'pve1' AND source = 'import'),
		(SELECT details_json::text FROM audit_events WHERE action = 'storage.checked')`).Scan(&kept, &audited); err != nil {
		t.Fatal(err)
	}
	if kept != 3 || !strings.Contains(audited, `"unencrypted": ["backups"]`) {
		t.Errorf("kept %d, audit %s", kept, audited)
	}
	if code, _, _ := admin(env, "storage", "import-check", "report.json"); code != 2 {
		t.Errorf("a file name as an argument gave %d", code)
	}
	// A node's SSH key may speak for that node only.
	if code, _, errs := admin(env, "storage", "import-check", "--node", "pve2"); code != 1 || !strings.Contains(errs, "pve1") {
		t.Errorf("a report on another node gave %d %s", code, errs)
	}
	if code, _, errs := admin(env, "storage", "import-check", "--node", "pve1"); code != 0 {
		t.Errorf("a report on its own node gave %d %s", code, errs)
	}
	env["stdin"] = "check-storage-encryption: run this as root"
	if code, _, errs := admin(env, "storage", "import-check"); code != 1 || !strings.Contains(errs, "check-storage-encryption.sh") {
		t.Errorf("not a report gave %d %s", code, errs)
	}
}

func TestTemplateRegisterImportsTheManifestAndSBOM(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	sbom := filepath.Join(dir, "sbom.cdx.json")
	if err := os.WriteFile(manifest, []byte(`{"code-server": "4.96.4", "agent": "1.2.0", "dpkg": [{"name": "git", "version": "1:2.39.5-0+deb12u1", "arch": "amd64"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sbom, []byte(`{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": [{"type": "library", "name": "syft-found"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("k", 40) + "\n"
	register := func(version string, extra ...string) (int, string) {
		args := append([]string{"template", "register", "--id", "base", "--version", version, "--vmid", "9000", "--build-id", "b" + version, "--name", "Base"}, extra...)
		code, _, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "stdin": key}, args...)
		return code, errs
	}
	if code, errs := register("1", "--manifest", manifest, "--sbom", sbom); code != 0 {
		t.Fatalf("with an SBOM: %d %s", code, errs)
	}
	if code, errs := register("2", "--manifest", manifest); code != 0 {
		t.Fatalf("without an SBOM: %d %s", code, errs)
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	rows, err := pool.Query(ctx, `SELECT version, agent_version, package_manifest_json->>'code-server', sbom_ref, sbom_json->>'bomFormat', sbom_json->'components'->0->>'name'
		FROM templates ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var version, agent, codeServer, ref, format, first string
		if err := rows.Scan(&version, &agent, &codeServer, &ref, &format, &first); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(ref, "sha256:") || len(ref) != 71 {
			t.Errorf("version %s: sbom_ref %q", version, ref)
		}
		got = append(got, strings.Join([]string{version, agent, codeServer, format, first}, " "))
	}
	if strings.Join(got, "|") != "1 1.2.0 4.96.4 CycloneDX syft-found|2 1.2.0 4.96.4 CycloneDX git" {
		t.Errorf("stored %q", got)
	}

	bad := filepath.Join(dir, "spdx.json")
	if err := os.WriteFile(bad, []byte(`{"spdxVersion": "SPDX-2.3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for what, extra := range map[string][]string{
		"an SPDX SBOM":          {"--manifest", manifest, "--sbom", bad},
		"an SBOM, no manifest":  {"--sbom", sbom},
		"a manifest that isn't": {"--manifest", bad},
		"a missing file":        {"--manifest", filepath.Join(dir, "none.json")},
	} {
		if code, _ := register("3", extra...); code == 0 {
			t.Errorf("%s was accepted", what)
		}
	}
}

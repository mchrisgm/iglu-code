package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/backup"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const (
	passphrase = "zwölf oder mehr" //nolint:gosec // G101: made up
	oldToken   = "a token that the old server had in its environment"
)

func from(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func opened(t *testing.T, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// backedUp is a backup of the Iglu that env configures.
func backedUp(t *testing.T, env map[string]string) ([]byte, backup.Manifest) {
	t.Helper()
	spec, err := home.Keys(from(env), false)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(spec)
	if err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	svc := home.New(opened(t, env["IGLU_DATABASE_URL"]), keys)
	svc.Getenv = from(env)
	m, err := svc.BackUp(t.Context(), &file, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	return file.Bytes(), m
}

// sent is the answer to a backup that a browser sends, or to its beginning.
func sent(t *testing.T, base, passphrase string, confirm bool, file []byte) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/first-start/restore?confirm="+strconv.FormatBool(confirm), bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", base)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Iglu-Backup-Passphrase", url.PathEscape(passphrase))
	res, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%d %s: %v", res.StatusCode, raw, err)
	}
	return res.StatusCode, out
}

func schemas(t *testing.T, pool *pgxpool.Pool) (n int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM pg_namespace WHERE nspname = 'iglu_restore'").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAHomeComesBackFromItsBackup(t *testing.T) {
	ctx := t.Context()
	old := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir(), "METRICS_TOKEN": oldToken}
	address, end := begin(t, old)
	if status, body := browser(t, address)("POST", "/api/first-start/finish", `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"246810"}`); status != 200 {
		t.Fatalf("finish = %d %s", status, body)
	}
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	// It had a Proxmox server, which this computer cannot use.
	config := settings.New(opened(t, old["IGLU_DATABASE_URL"]))
	for key, value := range map[string]string{"cluster.pve_url": `"https://192.168.1.10:8006"`, "cluster.pve_token_id": `"iglu@pve!iglu"`, "cluster.pve_storage": `"tank"`} { //nolint:gosec // G101: made up
		if err := config.Set(ctx, key, json.RawMessage(value)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := opened(t, old["IGLU_DATABASE_URL"]).Exec(ctx, `INSERT INTO cli_tokens (user_id, scopes, token_hash, token_expires_at, machine, os, client_version, created_at, last_used_at, expires_at, kind)
SELECT id, '{}', '\x01', now() + interval '1 year', 'laptop', '', '', now(), now(), now() + interval '1 year', 'key' FROM users`); err != nil {
		t.Fatal(err)
	}
	file, _ := backedUp(t, old)

	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	address, end = begin(t, env)
	pool := opened(t, env["IGLU_DATABASE_URL"])
	keysFile := filepath.Join(env["IGLU_DATA_DIR"], "enc-keys")
	before, err := os.ReadFile(keysFile) //nolint:gosec // G304: the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	if status, out := sent(t, address, "not this one", false, file); status != 400 || out["error"] != "wrong_passphrase" {
		t.Errorf("another passphrase = %d %v", status, out)
	}
	if status, out := sent(t, address, passphrase, false, []byte("a letter to the bank")); status != 400 || out["error"] != "not_a_backup" {
		t.Errorf("another file = %d %v", status, out)
	}
	if status, out := sent(t, address, passphrase, false, file); status != 200 || out["of"] != "Robin" || out["home"] != true || out["version"] != release.Version() || out["address"] != nil {
		t.Errorf("a look = %d %v", status, out)
	}
	if status, out := sent(t, address, passphrase, true, file[:len(file)-100]); status != 400 || out["error"] != "damaged" {
		t.Errorf("a part of it = %d %v", status, out)
	}
	if after, _ := os.ReadFile(keysFile); !bytes.Equal(before, after) || schemas(t, pool) != 0 { //nolint:gosec // G304: as above
		t.Error("something of the damaged backup is left")
	}
	if status, _ := browser(t, address)("GET", "/api/first-start", ""); status != 200 {
		t.Errorf("the first start after a damaged backup = %d", status)
	}

	status, out := sent(t, address, passphrase, true, file)
	if status != 200 || out["address"] != address || out["proxmox_lost"] != true {
		t.Fatalf("the restore = %d %v", status, out)
	}
	got := waitFor(t, end)
	if got.err != nil || !got.home || got.getenv("IGLU_BASE_URL") != address || got.getenv("METRICS_TOKEN") != oldToken {
		t.Fatalf("after the restore: home %v at %q, %v", got.home, got.getenv("IGLU_BASE_URL"), got.err)
	}
	was, _ := home.Keys(from(old), false)
	if got.getenv("IGLU_ENC_KEYS") != was || schemas(t, pool) != 0 {
		t.Error("the keys are not those of the backup, or something is left behind")
	}
	keys, _ := keyring.Parse(was)
	if owner, err := home.New(pool, keys).Enter(ctx, "246810"); err != nil || owner.Name != "Robin" {
		t.Errorf("the passcode opens the home of %q, %v", owner.Name, err)
	}
	if v, err := audit.New(pool, keys).Verify(ctx); err != nil || v.BrokenAt != 0 {
		t.Errorf("the audit log: %+v, %v", v, err)
	}
	var restores, signedIn int
	var at string
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit_events WHERE action = 'first_start.restore'), (SELECT value_json #>> '{}' FROM settings WHERE key = 'cluster.pve_url'),
    (SELECT count(*) FROM cli_tokens WHERE revoked_at IS NULL)`).Scan(&restores, &at, &signedIn); err != nil || restores != 1 || at != "" || signedIn != 0 {
		t.Errorf("%d restores in the audit log, Proxmox at %q, %d signed in, %v", restores, at, signedIn, err)
	}
	// The next start reads the same.
	if _, end = begin(t, env); waitFor(t, end).getenv("IGLU_ENC_KEYS") != was {
		t.Error("the next start has other keys")
	}
}

// The keys of the server fit its database, whatever goes wrong.
func TestARestoreThatFailsAtTheEndLeavesTheKeys(t *testing.T) {
	old := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	address, end := begin(t, old)
	if status, body := browser(t, address)("POST", "/api/first-start/finish", `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"246810"}`); status != 200 {
		t.Fatalf("finish = %d %s", status, body)
	}
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	file, _ := backedUp(t, old)

	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	address, _ = begin(t, env)
	before, err := home.Keys(from(env), false)
	if err != nil {
		t.Fatal(err)
	}
	pool := opened(t, env["IGLU_DATABASE_URL"])
	// The last step, which gives the schema its name, fails.
	if _, err := pool.Exec(t.Context(), `CREATE SCHEMA trouble;
CREATE FUNCTION trouble.no() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'no'; END $$;
CREATE EVENT TRIGGER no ON ddl_command_start WHEN TAG IN ('ALTER SCHEMA') EXECUTE FUNCTION trouble.no()`); err != nil {
		t.Fatal(err)
	}
	if status, out := sent(t, address, passphrase, true, file); status != 500 {
		t.Errorf("the restore = %d %v", status, out)
	}
	if after, err := home.Keys(from(env), false); err != nil || after != before || schemas(t, pool) != 0 {
		t.Errorf("the keys are the same: %v, %v; %d schemas are left", after == before, err, schemas(t, pool))
	}
	if status, _ := browser(t, address)("GET", "/api/first-start", ""); status != 200 {
		t.Errorf("the first start = %d", status)
	}
}

// What the environment of the new server says is about the new server.
func TestTheNewServersEnvironmentStandsBeforeABackup(t *testing.T) {
	ctx := t.Context()
	old := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_DEMO": "home", "IGLU_ENC_KEYS": mockKeys()}
	_, end := begin(t, old)
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	file, _ := backedUp(t, old)

	restore := func(env map[string]string) (*pgxpool.Pool, error) {
		t.Helper()
		pool := opened(t, env["IGLU_DATABASE_URL"])
		if err := store.Prepare(ctx, pool); err != nil {
			t.Fatal(err)
		}
		f := &firstStart{pool: pool, keysSet: true, getenv: from(env), mock: true}
		b, err := backup.Open(bytes.NewReader(file), passphrase)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.restore(ctx, b, "http://192.168.1.21:8787", audit.Event{Action: "first_start.restore", Outcome: audit.Success})
		return pool, err
	}
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_ENC_KEYS": mockKeys(), "PVE_URL": "https://10.0.0.5:8006"}
	pool, err := restore(env)
	if err != nil {
		t.Fatal(err)
	}
	var at string
	if err := pool.QueryRow(ctx, `SELECT value_json #>> '{}' FROM settings WHERE key = 'cluster.pve_url'`).Scan(&at); err != nil || at != env["PVE_URL"] {
		t.Errorf("Proxmox at %q, %v", at, err)
	}
	if _, err := restore(env); err != home.ErrSetUp { //nolint:errorlint // it is returned as it is
		t.Errorf("a second restore: %v", err)
	}

	other := maps.Clone(env)
	other["IGLU_DATABASE_URL"], other["IGLU_ENC_KEYS"] = storetest.NewEmptyDatabase(t), testKeys
	if _, err := restore(other); err == nil || !strings.Contains(err.Error(), "IGLU_ENC_KEYS") {
		t.Errorf("with other keys in the environment: %v", err)
	}
}

// A company that its environment configured is configured by its backup.
func TestACompanyComesBackFromItsBackup(t *testing.T) {
	ctx := t.Context()
	old := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_ENC_KEYS": testKeys, "IGLU_BASE_URL": "https://iglu.firm.example",
		"IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_ENTRA_CLIENT_SECRET": "s3cret", "AUDIT_LOG_FILE": "/var/log/iglu/audit.log"}
	before := opened(t, old["IGLU_DATABASE_URL"])
	if err := store.Prepare(ctx, before); err != nil {
		t.Fatal(err)
	}
	if _, err := before.Exec(ctx, "INSERT INTO users (display_name) VALUES ('Maya')"); err != nil {
		t.Fatal(err)
	}
	file, m := backedUp(t, old)
	if m.Home || m.Of != old["IGLU_BASE_URL"] {
		t.Errorf("the backup says home %v, of %q", m.Home, m.Of)
	}
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	address, end := begin(t, env)
	if status, out := sent(t, address, passphrase, true, file); status != 200 || out["address"] != old["IGLU_BASE_URL"] {
		t.Fatalf("the restore = %d %v", status, out)
	}
	got := waitFor(t, end)
	if got.err != nil || got.home || got.getenv("IGLU_ENTRA_CLIENT_SECRET") != "s3cret" || got.getenv("AUDIT_LOG_FILE") != "" {
		t.Fatalf("after the restore: home %v, %v", got.home, got.err)
	}
	if _, problems := loadConfig(got.home, got.getenv); len(problems) != 0 {
		t.Errorf("the server cannot start: %q", problems)
	}
}

// sums are fingerprints of what tables hold.
func sums(ctx context.Context, t *testing.T, pool *pgxpool.Pool, of []backup.Table) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, table := range of {
		var sum string
		if err := pool.QueryRow(ctx, `SELECT count(*) || ' ' || coalesce(md5(string_agg(t::text, E'\n' ORDER BY t::text)), '') FROM `+pgx.Identifier{table.Name}.Sanitize()+` t`).Scan(&sum); err != nil {
			t.Fatal(err)
		}
		out[table.Name] = sum
	}
	return out
}

// comesBackWhole backs a database up, puts it into another one as the first
// start does, and compares what they hold.
func comesBackWhole(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_ENC_KEYS": testKeys}
	keys, _ := keyring.Parse(testKeys)
	var file bytes.Buffer
	svc := home.New(pool, keys)
	svc.Getenv = from(map[string]string{"IGLU_ENC_KEYS": testKeys, "IGLU_BASE_URL": "https://iglu.firm.example"})
	m, err := svc.BackUp(ctx, &file, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	next := opened(t, env["IGLU_DATABASE_URL"])
	if err := store.Prepare(ctx, next); err != nil {
		t.Fatal(err)
	}
	b, err := backup.Open(&file, passphrase)
	if err != nil {
		t.Fatal(err)
	}
	f := &firstStart{pool: next, keysSet: true, getenv: from(env), mock: true}
	if lost, err := f.restore(ctx, b, "", audit.Event{Action: "first_start.restore", Outcome: audit.Success}); err != nil || lost {
		t.Fatalf("lost its Proxmox: %v, %v", lost, err)
	}
	was, is := sums(ctx, t, pool, m.Tables), sums(ctx, t, next, m.Tables)
	filled := 0
	for name, sum := range was {
		if !strings.HasPrefix(sum, "0 ") {
			filled++
		}
		if sum != is[name] && name != "installation" && name != "audit_events" { // these two tell of the restore
			t.Errorf("%s: %s before, %s after", name, sum, is[name])
		}
	}
	if filled < 60 {
		t.Errorf("only %d tables have rows to compare", filled)
	}
	if v, err := audit.New(next, keys).Verify(ctx); err != nil || v.BrokenAt != 0 {
		t.Errorf("the audit log: %+v, %v", v, err)
	}
}

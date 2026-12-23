package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/upgrade"
)

func TestUpgradeCheckPrintsAndKeepsWhatTheReleaseMeans(t *testing.T) {
	url := databaseWithToken(t)
	pool, err := store.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO server_instances (id, host, version, started_at, leads, report_json) VALUES (gen_random_uuid(), 'iglu-1', 'v0.0.9', now(), true, '{}')`)
	exec(`INSERT INTO templates (id, version, vmid, name, flavour, agent_version) VALUES ('base', '1', 9000, 'Base', 'full', 'v0.0.8')`)
	exec(`DELETE FROM goose_db_version WHERE version_id = 909`) // as if the database lacked it
	check := func() (int, string) {
		var out bytes.Buffer
		_, code := (&upgrader{pool: pool, stdout: &out, stderr: &out, version: "v0.1.0"}).check(t.Context())
		return code, out.String()
	}
	code, out := check()
	if code != 0 {
		t.Fatalf("exit %d: %s", code, out)
	}
	for _, want := range []string{"iglu-1  v0.0.9", "0.1.0  Learn Iglu with hands-on tutorials", "00909_upgrades_of_iglu.sql", "base 1  agent v0.0.8  not known", "In the way: nothing"} {
		if !strings.Contains(out, want) {
			t.Errorf("the check does not say %q:\n%s", want, out)
		}
	}
	if saved, err := upgrade.Saved(t.Context(), pool); err != nil || saved == nil || len(saved.Migrations) != 1 {
		t.Errorf("Saved = %+v, %v", saved, err)
	}
	exec(`INSERT INTO settings (key, value_json) VALUES ('system.auto_migrate', 'false')`)
	if code, out := check(); code != 1 || !strings.Contains(out, "system.auto_migrate is off") {
		t.Errorf("exit %d although the server would not start: %s", code, out)
	}
}

func TestUpgradeIsCalledWrongly(t *testing.T) {
	getenv := func(string) string { return "" }
	for _, args := range [][]string{{}, {"install"}, {"check", "now"}, {"check", "--yes"}, {"run", "--image", "iglu:v2"}, {"run", "--notice", "-5m"}, {"rollback", "--no-backup"}, {"check"}} {
		var problems bytes.Buffer
		if code := run(t.Context(), append([]string{"upgrade"}, args...), getenv, nil, &problems, &problems); code != 2 || problems.Len() == 0 {
			t.Errorf("%v: exit %d, %q", args, code, problems.String())
		}
	}
}

func TestUpgradeAsksFirst(t *testing.T) {
	pool, err := store.Open(t.Context(), databaseWithToken(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	never := func(context.Context) error { t.Error("something was changed"); return nil }
	u := &upgrader{pool: pool, keys: keys, stdin: strings.NewReader("n\n"), stdout: &out, stderr: &out, version: "v1.5.0",
		host: upgrade.Host{Name: "iglu-1", Start: never, Back: never}}
	if code := u.run(t.Context(), false, 15*time.Minute, nil); code != 1 || !strings.Contains(out.String(), "15m0s from now. [y/N]") {
		t.Errorf("exit %d: %s", code, out.String())
	}
	if code := u.rollback(t.Context(), true); code != 1 || !strings.Contains(out.String(), "no release to go back to") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}

func TestTheDatabaseIsBackedUpBeforeAnUpgrade(t *testing.T) {
	pool, err := store.Open(t.Context(), databaseWithToken(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	t.Setenv("PGPASSWORD", "")
	t.Setenv("IGLU_BACKUP_NAME", "")
	env := map[string]string{}
	var out bytes.Buffer
	u := &upgrader{pool: pool, getenv: func(k string) string { return env[k] }, stdout: &out, stderr: &out}
	var ran string
	fail := false
	exec := func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = name + " " + strings.Join(args, " ") + " [" + os.Getenv("PGPASSWORD") + os.Getenv("IGLU_BACKUP_NAME") + "]"
		if fail {
			return []byte("no room"), errors.New("exit status 1")
		}
		return nil, nil
	}
	if _, err := u.backup(t.Context(), "/b", exec); err == nil || !strings.Contains(err.Error(), "configio.backup_path") {
		t.Errorf("without a folder for bundles: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('configio.backup_path', '"/bundles"')`); err != nil {
		t.Fatal(err)
	}
	if _, err := u.backup(t.Context(), "/b", exec); err == nil || !strings.Contains(err.Error(), "PGBACKUP_URL") {
		t.Errorf("without a way to back up: %v", err)
	}
	dir := t.TempDir()
	env["PGBACKUP_URL"] = "postgres://backup:s3cret@db:5432/iglu?sslmode=verify-full"
	take, err := u.backup(t.Context(), dir, exec)
	if err != nil {
		t.Fatal(err)
	}
	if err := take(t.Context(), "before"); err != nil {
		t.Fatal(err)
	}
	if want := "pg_basebackup --dbname postgres://backup@db:5432/iglu?sslmode=verify-full --pgdata " + dir + "/before --format tar --gzip --wal-method stream --checkpoint fast [s3cret]"; ran != want {
		t.Errorf("ran %s\nwant %s", ran, want)
	}
	t.Setenv("PGPASSWORD", "")
	for address, want := range map[string]string{ //nolint:gosec // G101: made-up addresses
		"postgres://backup@db/?password=s3%2Bcret&options=-c%20x%3D1+2": "postgres://backup@db/?options=-c%20x%3D1+2 s3+cret",
		"postgresql://db/iglu": "postgresql://db/iglu ",
	} {
		if without, password, err := withoutPassword(address); err != nil || without+" "+password != want {
			t.Errorf("%s: %q %q, %v", address, without, password, err)
		}
	}
	for _, refused := range []string{"host=db user=backup password=s3cret", "postgres://backup:s3%cret@db/", "postgres://db/?password=s3%cret"} {
		if _, _, err := withoutPassword(refused); err == nil || strings.Contains(err.Error(), "s3") {
			t.Errorf("%s: %v", refused, err)
		}
	}
	env["IGLU_BACKUP_COMMAND"] = "snapshot now"
	if take, err = u.backup(t.Context(), dir, exec); err != nil {
		t.Fatal(err)
	}
	if err := take(t.Context(), "before"); err != nil || ran != "sh -c snapshot now [before]" {
		t.Errorf("ran %s, %v", ran, err)
	}
	fail = true
	if err := take(t.Context(), "before"); err == nil || !strings.Contains(err.Error(), "no room") {
		t.Errorf("a failed backup: %v", err)
	}
}

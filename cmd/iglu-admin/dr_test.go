package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// recoverySite is a database brought to another site, and that site's cluster:
// alices-box ran and tidy-box was saved, each with a backup here; lost-box has
// none.
func recoverySite(t *testing.T) (*pgxpool.Pool, *proxmox.Fake, map[string]string) {
	t.Helper()
	ctx := context.Background()
	url := databaseWithToken(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO igloos (owner_id, name, status, vmid, vmid_at, node, created_at, last_active_at)
		SELECT u.id, x.name, x.status, x.vmid, now() - interval '2 days', 'pve-old', now() - interval '2 days', now() - x.idle
		FROM users u, (VALUES ('alices-box', 'running', 20001, interval '1 hour'), ('tidy-box', 'saved', 20002, interval '5 hours'),
			('lost-box', 'running', 20003, interval '2 hours')) AS x (name, status, vmid, idle)`)
	exec(`INSERT INTO igloos (owner_id, name, status, archived_at, archive_ref, restore_from) SELECT id, 'cold-box', 'archived', now(),
		'pbs-old:backup/ct/20009/2026-12-01T00:00:00Z', 'pbs-old:backup/ct/20009/2026-12-01T00:00:00Z' FROM users`)
	exec(`INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at) VALUES ('pve-old', true, 32, 65536, 100, 10, now())`)

	fake := proxmox.NewFake(9000)
	fake.AddBackupStorage("pbs-dr", true)
	fake.AddBackupStorage("pbs-dr-archive", true)
	for _, vmid := range []int{20001, 20002} {
		upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: vmid, Hostname: "iglu-x"})
		if err == nil {
			err = fake.Wait(ctx, upid)
		}
		if err != nil {
			t.Fatal(err)
		}
		fake.BackUp(vmid, "pbs-dr", time.Now().Add(-3*time.Hour))
		if _, err := fake.Delete(ctx, proxmox.FakeNode, vmid); err != nil {
			t.Fatal(err)
		}
	}
	was := openProxmox
	openProxmox = func(read func(string, any) error, getenv func(string) string) (proxmox.API, error) {
		if _, err := was(read, getenv); err != nil { // the settings and the token must be there all the same
			return nil, err
		}
		return fake, nil
	}
	t.Cleanup(func() { openProxmox = was })
	return pool, fake, map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey, "IGLU_PVE_TOKEN_SECRET": "secret"}
}

func one[T any](t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (v T) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func TestRecoveryPointsIgluAtTheOtherClusterAndBringsIgloosBack(t *testing.T) {
	ctx := context.Background()
	pool, fake, env := recoverySite(t)
	mustRun := func(want int, args ...string) string {
		t.Helper()
		code, out, errs := admin(env, append([]string{"dr"}, args...)...)
		if code != want {
			t.Fatalf("dr %v = %d\n%s\n%s", args, code, out, errs)
		}
		return out + errs
	}
	has := func(text string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(text, p) {
				t.Errorf("no %q in:\n%s", p, text)
			}
		}
	}

	if code, _, errs := admin(env, "internal-ca"); code != 0 { // as the first server start makes it
		t.Fatal(errs)
	}
	has(mustRun(1, "check"), "ok       Database: it takes writes, and it holds no audit events yet", "ok       Iglu servers: none run", "ok       IGLU_ENC_KEYS", "PROBLEM  Proxmox: cluster.pve_url is empty", "iglu-admin dr point")

	point := []string{"point", "cluster.pve_url=https://pve-dr.firm.example:8006", "cluster.pve_token_id=iglu@pve!iglu", "cluster.pve_storage=local-zfs", "backup.storage=pbs-dr", "saving.archive_storage=pbs-dr-archive"}
	for arg, why := range map[string]string{
		"cluster.pve_url":              "KEY=VALUE",
		"cluster.nonsense=1":           "no such setting",
		"cluster.pve_url=http://x":     "cluster.pve_url: ",
		"cluster.pve_verify_tls=false": "second approver",
		"igloos.cores=64":              "does not say where",
		"network.igloo_subnet=0/0":     "does not say where",
	} {
		has(mustRun(2, "point", arg), why)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO storage_checks (node, kind, name, encrypted, keys_loaded, source, checked_at) VALUES ('pve-old', 'storage', 'local-zfs', true, true, 'import', now())`); err != nil {
		t.Fatal(err)
	}
	has(mustRun(1, append(point[:4:4], "backup.storage=pbs-old")...), "backup.storage: this cluster has no storage pbs-old", "Nothing was changed")
	if _, err := pool.Exec(ctx, "INSERT INTO server_instances (id, host, version, report_json) VALUES (gen_random_uuid(), 'iglu-1', '1', '{}')"); err != nil {
		t.Fatal(err)
	}
	has(mustRun(1, point...), "iglu-server runs on iglu-1", "Nothing was changed")
	has(mustRun(1, "restore", "--yes"), "iglu-server runs on iglu-1")
	if n := one[int](t, pool, "SELECT count(*) FROM settings"); n != 0 {
		t.Fatalf("%d settings stored by refused commands", n)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM server_instances"); err != nil {
		t.Fatal(err)
	}

	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20050, Hostname: "iglu-old"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		err = fake.Configure(ctx, proxmox.FakeNode, 20050, map[string][]string{"tags": {"iglu"}})
	}
	if err != nil {
		t.Fatal(err)
	}
	has(mustRun(0, point...), "5 setting(s) stored", "1 archived igloo(s)", "1 container(s) tagged iglu")
	if got := one[string](t, pool, "SELECT archive_ref || ' ' || restore_from FROM igloos WHERE name = 'cold-box'"); got != "pbs-dr-archive:backup/ct/20009/2026-12-01T00:00:00Z pbs-dr-archive:backup/ct/20009/2026-12-01T00:00:00Z" {
		t.Errorf("the archive is %s", got)
	}
	if n := one[int](t, pool, "SELECT count(*) FROM capacity_nodes"); n != 0 {
		t.Errorf("%d nodes of the old cluster are left", n)
	}
	if n := one[int](t, pool, "SELECT count(*) FROM storage_checks"); n != 0 {
		t.Errorf("%d encryption checks of the old cluster are left", n)
	}
	if got := one[string](t, pool, "SELECT details_json->>'before' || ' ' || (details_json->>'after') || ' ' || (details_json->>'via') FROM audit_events WHERE action = 'settings.change' AND target_id = 'backup.storage'"); got != " pbs-dr iglu-admin" {
		t.Errorf("audited %q", got)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO templates (id, name, flavour, version, vmid, build_id, agent_version, enrol_key_hash) VALUES ('base', 'Base', 'base', '1', 9000, 'b1', '1', '\x00'), ('data', 'Data', 'data', '3', 9001, 'b3', '1', '\x00')`); err != nil {
		t.Fatal(err)
	}
	out := mustRun(1, "check")
	has(out, "its last audit event is from 20", "UTC, 3h00m ago", "ok       Proxmox: https://pve-dr.firm.example:8006 has 1 of 1 nodes online", "ok       backup.storage: pbs-dr", "ok       Template base 1",
		"PROBLEM  Template data 3: this cluster has no template with container id 9001", "2 can come back from a backup", "PROBLEM  Igloos: 2 cannot", "it has no backup on this cluster", "its archive pbs-dr-archive:")

	if strings.Contains(out, "Encrypted storage") {
		t.Errorf("encrypted storage is not required:\n%s", out)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('storage.require_encrypted', 'true')`); err != nil {
		t.Fatal(err)
	}
	has(mustRun(1, "check"), "PROBLEM  Encrypted storage: the igloo storage local-zfs was not found encrypted", "Iglu does not start until then")

	env["stdin"] = "yes\n"
	has(mustRun(2, "restore"), "2 igloo(s) come back", "Type RESTORE 2", "nothing was restored")
	if n := one[int](t, pool, "SELECT count(*) FROM igloos WHERE archive_is_backup"); n != 0 {
		t.Fatalf("%d igloos restored without a confirmation", n)
	}
	env["stdin"] = "RESTORE 1\n"
	has(mustRun(0, "restore", "--first", "1"), "1 more can come back later", "1 start in this order", "0 wait in the archive")
	has(mustRun(0, "restore"), "0 start in this order", "1 wait in the archive")
	if got := one[string](t, pool, "SELECT string_agg(name || ' ' || status || ' ' || coalesce(wait_action, '-'), ', ' ORDER BY name) FROM igloos"); got != "alices-box archived start, cold-box archived -, lost-box running -, tidy-box archived -" {
		t.Errorf("igloos: %s", got)
	}
	has(mustRun(0, "restore"), "No igloo is waiting to come back")
}

func TestRecoveryFindsTheNewestSoundBundle(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, databaseWithToken(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ring, err := keyring.Parse(oldKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := settings.New(pool)
	exporter := &configio.Exporter{Keys: configio.NewKeys(pool, ring), Settings: cfg, Pool: pool, Version: "1.2.3", Now: time.Now}
	bundle, m, err := exporter.Export(ctx, configio.Selection{Settings: []string{"all"}}, "yaml", configio.Person{Name: "Iglu"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if code, _, errs := admin(nil, "dr", "bundle", dir); code != 1 || !strings.Contains(errs, "no sound configuration bundle") {
		t.Errorf("empty folder = %d %q", code, errs)
	}
	for name, body := range map[string][]byte{"iglu-config-20261220-020000.zip": bundle, "iglu-config-20261221-020000.zip": bundle, "iglu-config-20261222-020000.zip": bundle[:len(bundle)/2], "notes.zip": bundle} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code, out, errs := admin(nil, "dr", "bundle", dir)
	if code != 0 || !strings.Contains(out, "iglu-config-20261221-020000.zip") || !strings.Contains(out, m.Signature.KeyID) || !strings.Contains(out, "Iglu 1.2.3") || !strings.Contains(errs, "20261222-020000.zip cannot be used") {
		t.Errorf("folder = %d %q %q", code, out, errs)
	}
	if code, _, _ := admin(nil, "dr", "bundle", filepath.Join(dir, "iglu-config-20261222-020000.zip")); code != 1 {
		t.Errorf("half a bundle = %d", code)
	}
}

func TestRecoveryStepsPrintTheirUsage(t *testing.T) {
	for _, args := range [][]string{{"dr"}, {"dr", "fly"}, {"dr", "point"}, {"dr", "bundle"}, {"dr", "check", "x"}, {"dr", "check", "--yes"}, {"dr", "restore", "--first", "-1"}} {
		if code, _, errs := admin(nil, args...); code != 2 || !strings.Contains(errs, "dr <step>") {
			t.Errorf("%v = %d %q", args, code, errs)
		}
	}
}

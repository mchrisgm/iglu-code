package upgrade

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool, err := store.Open(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}

// site is a database with Iglu servers, one of them on the host "here".
type site struct {
	t    *testing.T
	pool *pgxpool.Pool
	did  []string // in order
	// failing is what /readyz says of each version; "" is one that starts and
	// says nothing.
	failing map[string][]string
	mute    string // the version that never answers
	version string // on "here"
}

func (s *site) server(host, version string) {
	s.t.Helper()
	if _, err := s.pool.Exec(context.Background(), `WITH gone AS (DELETE FROM server_instances WHERE host = $2)
		INSERT INTO server_instances (id, host, version, started_at, leads, report_json) VALUES ($1, $2, $3, now(), false, '{}')`, uuid.New(), host, version); err != nil {
		s.t.Fatal(err)
	}
	if host == "here" {
		s.version = version
	}
}

func (s *site) upgrade(to string) *Upgrade {
	s.t.Helper()
	keys, err := keyring.Parse("k1:" + strings.Repeat("QUFB", 10) + "QUE=")
	if err != nil {
		s.t.Fatal(err)
	}
	before := s.version
	start := func(what, version string) func(context.Context) error {
		return func(ctx context.Context) error {
			s.did = append(s.did, what)
			s.server("here", version)
			return ctx.Err()
		}
	}
	return &Upgrade{Pool: s.pool, Version: to, Audit: audit.New(s.pool, keys), Say: func(f string, a ...any) { s.t.Logf(f, a...) },
		Backup: func(_ context.Context, name string) error {
			if !strings.HasPrefix(name, "iglu-before-"+to+"-") {
				s.t.Errorf("the backup is called %q", name)
			}
			s.did = append(s.did, "backup")
			return nil
		},
		Host: Host{Name: "here", Start: start("start", to), Back: start("back", before), Ready: func(context.Context) ([]string, error) {
			if s.version == s.mute {
				return nil, errors.New("connection refused")
			}
			return slices.Clone(s.failing[s.version]), nil
		}},
		every: 10 * time.Millisecond, steady: 50 * time.Millisecond, within: 150 * time.Millisecond, bundle: 5 * time.Second}
}

// leader is the server that writes a bundle once it is asked for one.
func (s *site) leader() {
	go func() {
		for s.t.Context().Err() == nil {
			_, _ = s.pool.Exec(s.t.Context(), `INSERT INTO config_exports (scope_json, selection_json, sha256, path, created_at)
				SELECT '{}', '{}', repeat('a', 64), '/backups/bundle.zip', clock_timestamp() FROM upgrades WHERE bundle_asked_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM config_exports)`)
			time.Sleep(10 * time.Millisecond)
		}
	}()
}

func (s *site) run(to string, notice time.Duration) error {
	s.t.Helper()
	u := s.upgrade(to)
	u.Notice = notice
	r, err := Check(s.t.Context(), s.pool, to)
	if err != nil {
		s.t.Fatal(err)
	}
	return u.Run(s.t.Context(), r)
}

// one is a value that a query gives, as text.
func (s *site) one(sql string) string {
	s.t.Helper()
	var out string
	if err := s.pool.QueryRow(context.Background(), sql).Scan(&out); err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func TestTheOnlyServerIsUpgradedAfterPeopleWereToldAndBackupsWereTaken(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	s.server("here", "v1.4.0")
	s.leader()
	began := time.Now()
	if err := s.run("v1.5.0", 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if want := []string{"backup", "start"}; !slices.Equal(s.did, want) {
		t.Errorf("did %v, want %v", s.did, want)
	}
	if took := time.Since(began); took < 200*time.Millisecond {
		t.Errorf("it began after %s, before the time people were told", took)
	}
	if got := s.one(`SELECT kind || ' ' || (starts_at - created_at BETWEEN '100 ms' AND '300 ms') || ' ' || (resolved_at IS NOT NULL) FROM status_incidents`); got != "maintenance true true" {
		t.Errorf("the status page had %q", got)
	}
	if got := s.one(`SELECT from_version || ' ' || version || ' ' || state || (ended_at IS NOT NULL) FROM upgrades`); got != "v1.4.0 v1.5.0 donetrue" {
		t.Errorf("the record is %q", got)
	}
	if got := s.one(`SELECT outcome || ' ' || target_id FROM audit_events WHERE action = 'server.upgrade'`); got != "success here" {
		t.Errorf("the audit log has %q", got)
	}
}

func TestAServerThatIsNotReadyInTimeGoesBack(t *testing.T) {
	for name, s := range map[string]*site{
		"a check fails":      {failing: map[string][]string{"v1.5.0": {"database"}}},
		"it does not answer": {mute: "v1.5.0"},
	} {
		t.Run(name, func(t *testing.T) {
			s.t, s.pool = t, testPool(t)
			s.server("here", "v1.4.0")
			s.leader()
			err := s.run("v1.5.0", 0)
			if err == nil || !strings.Contains(err.Error(), "the release before runs again") {
				t.Errorf("Run = %v", err)
			}
			if want := []string{"backup", "start", "back"}; !slices.Equal(s.did, want) || s.version != "v1.4.0" {
				t.Errorf("did %v and runs %s", s.did, s.version)
			}
			if got := s.one(`SELECT state FROM upgrades`); got != "rolled_back" {
				t.Errorf("the record says %s", got)
			}
		})
	}
}

func TestAnUpgradeIsNotBlamedForWhatFailedBefore(t *testing.T) {
	s := &site{t: t, pool: testPool(t), failing: map[string][]string{"v1.4.0": {"proxmox"}, "v1.5.0": {"proxmox"}}}
	s.server("here", "v1.4.0")
	s.leader()
	if err := s.run("v1.5.0", 0); err != nil {
		t.Error(err)
	}
}

func TestTheSecondServerNeedsNeitherNoticeNorBackup(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	s.server("here", "v1.4.0")
	s.server("there", "v1.5.0")
	if err := s.run("v1.5.0", time.Hour); err != nil {
		t.Fatal(err)
	}
	if want := []string{"start"}; !slices.Equal(s.did, want) {
		t.Errorf("did %v, want %v", s.did, want)
	}
}

func TestNothingIsUpgradedWithoutABackup(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	s.server("here", "v1.4.0") // and it writes no bundle
	u := s.upgrade("v1.5.0")
	u.Notice, u.bundle = time.Hour, 50*time.Millisecond
	r, err := Check(t.Context(), s.pool, "v1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Run(t.Context(), r); err == nil || len(s.did) > 0 {
		t.Errorf("Run = %v after %v", err, s.did)
	}
	if got := s.one(`SELECT count(*) FROM status_incidents WHERE resolved_at IS NULL`); got != "0" {
		t.Errorf("%s posts still announce the upgrade", got)
	}
	if got := s.one(`SELECT state || ' ' || (SELECT outcome FROM audit_events WHERE action = 'server.upgrade') FROM upgrades`); got != "called_off failure" {
		t.Errorf("the record says %s", got)
	}
}

func TestAnUpgradeThatWasCutOffIsUndoneFirst(t *testing.T) {
	for _, state := range []string{"running", "failed"} {
		s := &site{t: t, pool: testPool(t)}
		s.server("here", "v1.4.0")
		if _, err := s.pool.Exec(t.Context(), `INSERT INTO upgrades (host, from_version, version, state) VALUES ('here', 'v1.4.0', 'v1.5.0', $1), ('here', 'v1.4.0', 'v1.5.1', 'preparing')`, state); err != nil {
			t.Fatal(err)
		}
		if err := s.run("v1.5.1", 0); err == nil || !strings.Contains(err.Error(), "upgrade rollback first") || len(s.did) > 0 {
			t.Errorf("after one that is %s, Run = %v and did %v", state, err, s.did)
		}
		if err := s.upgrade("v1.5.1").Rollback(t.Context()); err != nil {
			t.Fatal(err)
		}
		s.leader()
		if err := s.run("v1.5.1", 0); err != nil {
			t.Error(err)
		}
	}
}

func TestAStoppedServerIsHeldToTheRulesToo(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	if err := s.run("v1.5.0", 0); err == nil || !strings.Contains(err.Error(), "Start it first") {
		t.Errorf("a server nothing is known of: %v", err)
	}
	// It crashed, so its row is still there.
	s.server("here", "v1.3.0")
	if _, err := s.pool.Exec(t.Context(), `UPDATE server_instances SET seen_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	r, err := Check(t.Context(), s.pool, "v1.5.0")
	if err != nil || len(r.Servers) > 0 {
		t.Fatalf("%+v, %v", r.Servers, err)
	}
	r.Migrations = []store.Migration{{Name: "3.sql", Needs: "v1.4.0"}}
	if err := s.upgrade("v1.5.0").Run(t.Context(), r); err == nil || !strings.Contains(err.Error(), "3.sql takes away what v1.3.0 still uses") || len(s.did) > 0 {
		t.Errorf("Run = %v and did %v", err, s.did)
	}
}

func TestServersAreUpgradedOneAtATime(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	s.server("here", "v1.4.0")
	err := s.upgrade("v1.5.0").alone(t.Context(), func() error { return s.run("v1.5.0", 0) })
	if err == nil || !strings.Contains(err.Error(), "another Iglu server") {
		t.Errorf("a second upgrade at the same time: %v", err)
	}
}

func TestRollbackStartsTheReleaseBefore(t *testing.T) {
	s := &site{t: t, pool: testPool(t)}
	s.server("here", "v1.4.0")
	u := s.upgrade("v1.5.0") // knows what was there before
	if err := u.Rollback(t.Context()); err == nil {
		t.Error("it went back without an upgrade")
	}
	s.leader()
	if err := s.run("v1.5.0", 0); err != nil {
		t.Fatal(err)
	}
	// One that was called off since is no reason to stay.
	if _, err := s.pool.Exec(t.Context(), `INSERT INTO upgrades (host, from_version, version, state) VALUES ('here', 'v1.5.0', 'v1.6.0', 'called_off')`); err != nil {
		t.Fatal(err)
	}
	if err := u.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := s.one(`SELECT state FROM upgrades WHERE version = 'v1.5.0'`); s.version != "v1.4.0" || got != "rolled_back" {
		t.Errorf("it runs %s, and the record says %s", s.version, got)
	}
	if err := u.Rollback(t.Context()); err == nil {
		t.Error("it went back twice")
	}
}

func TestThereIsNoWayBackPastAContractMigration(t *testing.T) {
	all := []store.Migration{{Name: "1.sql", Applied: true}, {Name: "2.sql", Needs: "v1.4.0", Applied: true}, {Name: "3.sql", Needs: "v1.6.0"}}
	for version, ok := range map[string]bool{"v1.4.0": true, "v1.4.1": true, "v1.3.9": false, "": false} {
		if err := suits(all, version); (err == nil) != ok {
			t.Errorf("back to %q: %v", version, err)
		}
	}
}

func TestCheckSaysWhatIsInTheWay(t *testing.T) {
	r := Report{Version: "v1.5.0", Servers: []Server{{"a", "v1.4.0"}, {"b", "v1.3.0"}, {"c", "v1.6.0"}}}
	r.judge([]store.Migration{{Name: "1.sql", Applied: true, Needs: "v9.0.0"}, {Name: "2.sql"}, {Name: "3.sql", Needs: "v1.4.0"}}, false)
	if len(r.Migrations) != 2 || len(r.Problems) != 3 || !strings.Contains(r.Problems[0], "b runs that") ||
		!strings.Contains(r.Problems[1], "system.auto_migrate") || !strings.Contains(r.Problems[2], "c already runs v1.6.0") {
		t.Errorf("judged %+v", r)
	}
	r = Report{Version: "(devel)", Servers: []Server{{"a", "v1.4.0"}}}
	if r.judge(nil, true); len(r.Problems) != 1 || !strings.Contains(r.Problems[0], "(devel)") {
		t.Errorf("a build without a version: %q", r.Problems)
	}
	r = Report{Version: "v1.5.0", Servers: []Server{{"a", "v1.5.0"}, {"b", "v1.4.0"}}}
	r.since([]learning.Note{{Version: "1.5.0", Title: "New"}, {Version: "1.4.0", Title: "Old"}}, []Step{{"1.5.0", "Do this"}, {"1.4.0", "Done"}})
	if len(r.Notes) != 1 || r.Notes[0].Title != "New" || len(r.Steps) != 1 || r.Steps[0].Step != "Do this" {
		t.Errorf("since b's release: %+v", r)
	}
}

func TestStepsNeedAVersion(t *testing.T) {
	if _, err := parseSteps([]byte("- version: 1.5.0\n  step: Do this\n")); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"- step: Do this\n", "- version: next\n  step: x\n", "- version: 1.5.0\n", "- version: 1.5.0\n  steps: x\n"} {
		if _, err := parseSteps([]byte(bad)); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestCheckReadsTheComponents(t *testing.T) {
	pool := testPool(t)
	for _, sql := range []string{
		`INSERT INTO users (id, display_name) VALUES ('11111111-1111-1111-1111-111111111111', 'Anna')`,
		`INSERT INTO templates (id, version, vmid, name, flavour, status, agent_version)
			SELECT 'base', v, 9000 + n, 'Base', 'full', s, a
			FROM (VALUES ('1', 1, 'current', 'v1.4.0'), ('2', 2, 'blocked', 'v1.4.0'), ('3', 3, 'current', 'v9.9.9')) AS x (v, n, s, a)`,
		`INSERT INTO igloos (owner_id, name, status, agent_version, agent_protocol) VALUES ('11111111-1111-1111-1111-111111111111', 'box', 'running', 'v1.4.0', 1)`,
		`INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, hostd_version) VALUES ('pve-1', true, 1, 1, 1, 1, now(), 'v1.4.0')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Check(t.Context(), pool, "v1.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Agents) != 1 || !r.Agents[0].Supported || len(r.Nodes) != 1 || r.Nodes[0].Hostd != "v1.4.0" {
		t.Errorf("components: %+v", r)
	}
	if len(r.Templates) != 2 || r.Templates[0].Supported == nil || !*r.Templates[0].Supported || r.Templates[1].Supported != nil {
		t.Errorf("templates: %+v", r.Templates)
	}
	if err := r.Save(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if got, err := Saved(t.Context(), pool); err != nil || fmt.Sprintf("%+v", got.Nodes) != fmt.Sprintf("%+v", r.Nodes) || got.Version != "v1.5.0" {
		t.Errorf("Saved = %+v, %v", got, err)
	}
}

// folder makes a release in a folder of its own.
func folder(t *testing.T, version string, signed bool) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{"iglu-server": version, "iglu-admin": version}
	if signed {
		files["release/iglu-agent"] = version
	}
	for name, body := range files {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(body), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestSystemdReplacesTheProgramsAndPutsThemBack(t *testing.T) {
	root := t.TempDir()
	installed := map[string]string{"iglu-server": root + "/bin/iglu-server", "iglu-admin": root + "/bin/iglu-admin", "release": root + "/share/iglu/release"}
	if err := os.MkdirAll(root+"/bin", 0o700); err != nil {
		t.Fatal(err)
	}
	restarts := 0
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name+" "+strings.Join(args, " ") != "systemctl restart iglu-server" {
			t.Errorf("ran %s %v", name, args)
		}
		restarts++
		return nil, nil
	}
	has := func(server, agent string) {
		t.Helper()
		got, _ := os.ReadFile(installed["iglu-server"])
		signed, _ := os.ReadFile(installed["release"] + "/iglu-agent")
		if string(got) != server || string(signed) != agent {
			t.Errorf("installed are server %q and agent %q, want %q and %q", got, signed, server, agent)
		}
	}
	start := func(version string, signed bool) Host {
		t.Helper()
		h := Systemd(folder(t, version, signed), installed, run, nil)
		if err := h.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		return h
	}
	if err := os.WriteFile(installed["iglu-server"], []byte("v1.2.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := start("v1.3.0", true) // by hand, v1.2.0 came without the folder of signed programs
	has("v1.3.0", "v1.3.0")
	if err := first.Back(t.Context()); err != nil {
		t.Fatal(err)
	}
	has("v1.2.0", "")
	start("v1.4.0", true)
	has("v1.4.0", "v1.4.0")
	h := start("v1.5.0", true)
	has("v1.5.0", "v1.5.0")
	if info, err := os.Stat(installed["iglu-server"]); err != nil || info.Mode().Perm()&0o555 != 0o555 {
		t.Errorf("the server cannot be run: %v %v", info, err)
	}
	if err := h.Back(t.Context()); err != nil {
		t.Fatal(err)
	}
	has("v1.4.0", "v1.4.0")

	// iglu-admin upgrade rollback comes from another run of the program.
	start("v1.5.0", false)
	has("v1.5.0", "")
	if err := Systemd("", installed, run, nil).Back(t.Context()); err != nil {
		t.Fatal(err)
	}
	has("v1.4.0", "v1.4.0")

	// Wherever either was cut off, the same command ends it, and again harms nothing.
	start("v1.5.0", true)
	for _, cut := range []func() error{
		func() error { return os.Rename(installed["iglu-server"], installed["iglu-server"]+".new") },
		func() error { return nil }, // it had ended after all
		func() error { // while it put v1.5.0 in place, the server first
			return errors.Join(os.Rename(installed["iglu-server"], installed["iglu-server"]+".previous"), os.RemoveAll(installed["release"]+".previous"))
		},
	} {
		if err := cut(); err != nil {
			t.Fatal(err)
		}
		if err := Systemd("", installed, run, nil).Back(t.Context()); err != nil {
			t.Fatal(err)
		}
		has("v1.4.0", "v1.4.0")
	}

	// A release that is not whole replaces nothing and stops nothing.
	restarts = 0
	h = Systemd(t.TempDir(), installed, run, nil)
	if err := h.Start(t.Context()); err == nil {
		t.Error("an empty folder was installed")
	}
	if err := h.Back(t.Context()); err != nil || restarts != 0 {
		t.Errorf("Back = %v after %d restarts", err, restarts)
	}
	has("v1.4.0", "v1.4.0")
}

func TestComposeKeepsTheImageBefore(t *testing.T) {
	var ran []string
	missing := false
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if missing {
			return []byte("No such image"), errors.New("exit status 1")
		}
		return nil, nil
	}
	h := Compose("iglu:v1.5.0", []string{"--file", "c.yml"}, run, nil)
	if err := errors.Join(h.Start(t.Context()), h.Back(t.Context())); err != nil {
		t.Fatal(err)
	}
	up := "docker compose --file c.yml --profile iglu up --detach --no-build --no-deps iglu"
	want := []string{"docker image inspect iglu:v1.5.0", "docker tag iglu iglu:previous", "docker tag iglu:v1.5.0 iglu", up, "docker tag iglu:previous iglu", up}
	if !slices.Equal(ran, want) {
		t.Errorf("ran %q", ran)
	}
	ran, missing = nil, true
	h = Compose("iglu:v1.5.0", nil, run, nil)
	if err := h.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "No such image") {
		t.Errorf("Start = %v", err)
	}
	if err := h.Back(t.Context()); err != nil || len(ran) != 1 {
		t.Errorf("Back = %v after %q", err, ran)
	}
}

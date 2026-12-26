package main

import (
	"context"
	"net"
	"net/netip"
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
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestTheDemoStoryIsSeededOnceAndItsIgloosRun(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	keys, err := keyring.Parse(testKeys)
	must(err)
	entries, err := roles.ParseRoleMap(mock.RoleMap())
	must(err)
	must(store.Prepare(ctx, pool))
	must(roles.Sync(ctx, pool))
	must(groups.Sync(ctx, pool))
	must(policies.Sync(ctx, pool))
	_, err = roles.ImportRoleMap(ctx, pool, entries)
	must(err)
	must(seedMockOrganisation(ctx, pool, keys))
	must(store.New(pool).SeedSetting(ctx, store.SeedSettingParams{Key: "hosting.web_zone", ValueJson: []byte(`"apps.localhost"`)}))
	must(store.New(pool).SeedSetting(ctx, store.SeedSettingParams{Key: "saving.archive_storage", ValueJson: []byte(`"pbs-archive"`)}))
	config := settings.New(pool)
	must(config.Load(ctx))
	must(registerMockTemplate(ctx, pool))
	must(seedMockRuntimes(ctx, pool))

	fake := proxmox.NewFake(mockTemplate, demoPythonTemplate, demoBlockedTemplate, mockGPUTemplate)
	log, ents := audit.New(pool, keys), entitlements.NewService(pool, config)
	svc := igloos.New(pool, fake, log, keys, 20000, 20099)
	svc.Entitlements, svc.Settings, svc.Dial, svc.Groups = ents, config, (&mockEditors{dir: t.TempDir()}).dial, groups.New(pool)
	svc.TemplateKey = func() string { return mockEnrolKey }
	_, err = pki.Load(ctx, pool, keys)
	must(err)
	checker := &datasources.Checker{Catalog: datasources.NewCatalog(pool, nil), Access: datasources.NewAccess(pool), Fields: ents, Decode: config.Decode}
	d := demo{pool: pool, igloos: svc, access: roles.New(pool), jobs: newJobs(pool, config, svc, ents, log, notify.New(pool)),
		sites: newSites(pool, keys, config, ents, log, notify.New(pool), checker)}

	fake.ShareStorage()
	fake.AddNode("pve-mock-2", 16, 64)
	fake.AddBackupStorage("pbs-archive", true)
	hosts := hostapi.NewFake()
	hosts.Scan = mockTemplateScan
	mockGPUs(hosts, fake)
	svc.Drives = &datasources.Drives{Hosts: hosts.Hosts(), Broker: &datasources.Broker{Vault: mockVault, Checker: checker}}
	must(capacity.New(pool).Sample(ctx, fake.Resources, proxmox.FakeStorage, time.Now()))
	must(svc.TendGPUs(ctx))
	finish, err := seedDemo(ctx, d)
	must(err)
	if finish == nil {
		t.Fatal("the first run seeds")
	}
	subnet := network.Config{
		Subnet: netip.MustParsePrefix("10.77.0.0/24"), Bridge: "vmbr1", Gateway: netip.MustParseAddr("10.77.0.1"),
		Internal: netip.MustParseAddr("10.77.0.2"), DNS: netip.MustParseAddr("10.77.0.1"),
	}
	p := igloos.NewProvisioner(svc, subnet, "", "")
	for range 14 { // old-python and the six, each in two halves
		_, err := p.Next(ctx)
		must(err)
		must(bootMockAgents(ctx, pool, svc))
	}
	go runMockAgents(ctx, pool, svc)
	go func() {
		for ; ctx.Err() == nil; time.Sleep(100 * time.Millisecond) {
			if err := p.TendPublishes(ctx); err != nil && ctx.Err() == nil {
				t.Error(err)
			}
		}
	}()
	must(finish(ctx))
	for count := 0; count == 0; time.Sleep(100 * time.Millisecond) { // the second version waits for its answer
		must(pool.QueryRow(ctx, `SELECT count(*) FROM template_publishes WHERE status = 'waiting'`).Scan(&count))
	}

	count := func(query string) (n int) {
		t.Helper()
		must(pool.QueryRow(ctx, query).Scan(&n))
		return n
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM igloos WHERE status = 'running'`:                            5,
		`SELECT count(*) FROM gpu_allocations WHERE slice <> ''`:                          1,
		`SELECT count(*) FROM igloos WHERE status = 'archived' AND archive_ref <> ''`:     1,
		`SELECT count(*) FROM igloos WHERE status = 'saved'`:                              1,
		`SELECT count(*) FROM templates WHERE scope = 'team' AND status = 'current'`:      1,
		`SELECT count(*) FROM sites WHERE ended_at IS NULL`:                               3,
		`SELECT count(*) FROM sites WHERE name = 'ops-docs' AND state = 'live'`:           1,
		`SELECT count(*) FROM site_names WHERE name = 'old-report' AND kind = 'cooldown'`: 1,
		`SELECT count(*) FROM jobs`:                                                       3,
		`SELECT count(*) FROM job_runs WHERE status = 'failed'`:                           1,
		`SELECT count(*) FROM projects`:                                                   2,
		`SELECT count(*) FROM templates WHERE status = 'blocked'`:                         1,
		`SELECT count(*) FROM roles WHERE name IN ('team_lead', 'data_steward')`:          2,
		`SELECT count(*) FROM status_incidents WHERE resolved_at IS NOT NULL`:             1,
		`SELECT count(*) FROM status_incidents WHERE kind = 'maintenance'`:                1,
		`SELECT count(*) FROM command_export_requests WHERE decided_at IS NULL`:           1,
		`SELECT count(*) FROM shares`:                                                     2,
		`SELECT count(*) FROM tutorial_progress`:                                          4,
		`SELECT count(*) FROM egress_sets`:                                                3,
		`SELECT count(*) FROM package_registries`:                                         4,
		`SELECT count(*) FROM package_profiles`:                                           2,
		`SELECT count(*) FROM naming_rules WHERE id IN ('quant-repos', 'site-names')`:     2,
	} {
		if got := count(query); got != want {
			t.Errorf("%s = %d, want %d", query, got, want)
		}
	}

	// Mock Proxmox is in memory: after a restart the containers are put back, so
	// recovery does not find the demo's igloos missing.
	restarted := proxmox.NewFake(mockTemplate, demoPythonTemplate, demoBlockedTemplate, mockGPUTemplate)
	must(restoreDemoContainers(ctx, pool, restarted))
	after := igloos.New(pool, restarted, log, keys, 20000, 20099)
	recovered, err := after.Recover(ctx)
	must(err)
	if len(recovered.Missing) != 0 || count(`SELECT count(*) FROM igloos WHERE status = 'running'`) != 5 {
		t.Errorf("after a restart: %d missing", len(recovered.Missing))
	}
	after.Settings = config
	lost, err := after.Lost(ctx)
	must(err)
	for _, ig := range lost {
		if ig.Status != "archived" { // its archive was in memory too
			t.Errorf("after a restart, %s is lost: %s", ig.Name, ig.Why)
		}
	}

	// The proxy judges the mock igloos' requests by their own rules.
	allowed, refused := 0, 0
	proxy := &egress.Proxy{Igloo: egress.Lookup(store.New(pool), config, ents, nil, false), Decided: func(_ egress.Igloo, _ string, _ int, reason string) {
		if reason == "" {
			allowed++
		} else {
			refused++
		}
	}}
	demoUpstream(ctx, proxy)
	for n := range len(demoRequests) {
		must(demoTraffic(ctx, pool, proxy, n))
	}
	if allowed == 0 || refused == 0 {
		t.Errorf("demo traffic: %d allowed, %d refused; want some of each", allowed, refused)
	}

	// A second start changes nothing, and what was deleted stays deleted.
	must(packages.NewProfiles(pool).Delete(ctx, "firm-web"))
	again, err := seedDemo(ctx, d)
	must(err)
	if again != nil || count(`SELECT count(*) FROM package_profiles`) != 1 || count(`SELECT count(*) FROM igloos`) != 7 {
		t.Error("a second start seeded again")
	}

	// The bundle is signed and holds what this instance does not.
	exporter := &configio.Exporter{Keys: configio.NewKeys(pool, keys), Settings: config, Policies: policies.New(pool), Groups: groups.New(pool),
		Roles: d.access, Pool: pool, Now: time.Now, EgressSets: egress.NewSets(pool), Registries: packages.NewRegistries(pool),
		Profiles: packages.NewProfiles(pool)}
	dir := t.TempDir()
	must(writeDemoBundle(ctx, exporter, dir))
	bundle, err := os.ReadFile(filepath.Join(dir, "iglu-demo-config.zip")) // #nosec G304 -- the test's own temp dir
	must(err)
	_, files, signed, err := configio.Read(bundle)
	must(err)
	if !signed || files["groups/data-science.yaml"] == nil || files["policies/data-science-sandbox.yaml"] == nil {
		t.Errorf("bundle: signed %v, %d files", signed, len(files))
	}

	stop() // the mock agents
	comesBackWhole(t, pool)
}

func TestTheDemoSetupIsHalfDoneOnce(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := seedDemoFresh(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := store.New(pool).SetupProgress(ctx)
	if err != nil || !strings.Contains(string(raw), `"storage"`) || !strings.Contains(string(raw), `"security"`) {
		t.Errorf("setup progress = %s, %v", raw, err)
	}
}

// A demo makes a database of its own, and make demo-oidc moves everybody from
// Entra to the mock OpenID Connect provider, once.
func TestTheDemoWithoutMicrosoftHasItsOwnDatabaseAndNobodyFromEntra(t *testing.T) {
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	cfg := admin.Config().ConnConfig
	name := cfg.Database + "_oidc"
	u := &url.URL{Scheme: "postgres", User: url.UserPassword(cfg.User, cfg.Password), Host: net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))), Path: "/" + name, RawQuery: "sslmode=disable"}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	for range 2 {
		if err := demoDatabase(ctx, u.String()); err != nil {
			t.Fatal(err)
		}
	}
	pool, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		WITH u AS (INSERT INTO users (display_name) VALUES ('Ada') RETURNING id)
		INSERT INTO identities (user_id, provider, subject, login) SELECT id, 'microsoft', 'mock-oid-admin', 'ada@firm.example' FROM u`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := seedDemoOIDC(ctx, pool, mock.MockIssuer); err != nil {
			t.Fatal(err)
		}
	}
	var provider, subject string
	if err := pool.QueryRow(ctx, `SELECT provider, subject FROM identities`).Scan(&provider, &subject); err != nil || provider != "oidc" || subject != mock.MockIssuer+" mock-sub-admin" {
		t.Errorf("identity = %s %q, %v", provider, subject, err)
	}
}

package igloos

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"log/slog"
	"maps"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/metrics/metricstest"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// ents is a person's entitlements, by setting.
type ents map[string]string

func (e ents) For(context.Context, string) (map[string]entitlements.Field, error) {
	out := map[string]entitlements.Field{}
	for k, v := range e {
		out[k] = entitlements.Field{Value: json.RawMessage(v)}
	}
	return out, nil
}

var generous = ents{"igloos.cores": "8", "igloos.memory_mb": "8192", "igloos.disk_gb": "50", "features.sudo": "true"}

// running builds an igloo to running, then gives it sudo, as if the owner
// had edited its settings, and returns a reconciler for it.
func (f *fixture) running(t *testing.T, e ents) (pgtype.UUID, *dialled, *Reconciler) {
	t.Helper()
	d := &dialled{}
	id := f.built(t, d)
	if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET settings_json = settings_json || '{"features.sudo": true}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	r := NewReconciler(f.Service, testNetwork, e, notify.New(f.pool))
	return id, d, r
}

func (f *fixture) fixes(t *testing.T, id pgtype.UUID) []string {
	t.Helper()
	var out []string
	for _, e := range f.events(t, id, "reconcile.fixed") {
		out = append(out, e["what"].(string))
	}
	return out
}

func TestReconcileAppliesChangedSettingsToTheAgentOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, d, r := f.running(t, generous)
	d.applied = nil

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.applied) != 1 || !reflect.DeepEqual(d.applied[0], agentapi.Config{Sudo: true, Packages: []agentapi.PackageFile{}, ExtensionsAllowed: map[string]bool{}}) {
		t.Fatalf("applied %v", d.applied)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.applied) != 1 {
		t.Errorf("an igloo in line was configured again: %v", d.applied)
	}
	if got := f.fixes(t, id); len(got) != 1 || got[0] != "agent_config" || f.audits(t, "igloo.reconcile", "success") != 1 {
		t.Errorf("fixes %v", got)
	}
}

func TestReconcileTellsTheAgentWhoElseIsInTheIgloo(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id, d, r := f.running(t, generous)
	in := agentapi.Collab{People: []agentapi.CollabPerson{}}
	r.Inside = func(_ context.Context, igloo pgtype.UUID) (agentapi.Collab, error) {
		if igloo != id {
			t.Errorf("asked about %v", igloo)
		}
		return in, nil
	}
	pass := func(want int) {
		t.Helper()
		for range 2 {
			if err := r.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if len(d.inside) != want {
			t.Errorf("told %d times, want %d: %+v", len(d.inside), want, d.inside)
		}
	}
	pass(0) // nobody was ever in it
	in.People = append(in.People, agentapi.CollabPerson{ID: "u-bob", Name: "Bob", Role: agentapi.CollabWatch, Editor: true})
	d.old = true
	pass(0) // an agent that does not know of guests
	d.old = false
	pass(1)
	in.People = []agentapi.CollabPerson{}
	pass(2) // the last one's editor is closed
}

func TestReconcileTightensSettingsWhenEntitlementsShrink(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	shrunk := ents{"igloos.cores": "8", "igloos.memory_mb": "8192", "igloos.disk_gb": "50", "features.sudo": "false"}
	id, d, r := f.running(t, shrunk)
	d.applied = nil

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var sudo bool
	if err := f.pool.QueryRow(ctx, `SELECT (settings_json->>'features.sudo')::bool FROM igloos WHERE id = $1`, id).Scan(&sudo); err != nil {
		t.Fatal(err)
	}
	if sudo {
		t.Error("sudo is still on after the entitlement was taken away")
	}
	got := f.fixes(t, id)
	if len(got) != 1 || got[0] != "settings" {
		t.Errorf("fixes %v", got)
	}
	if len(d.applied) != 0 {
		t.Errorf("the agent was sent %v, but it already had sudo off", d.applied)
	}
	var notices int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooTightened).Scan(&notices); err != nil || notices != 1 {
		t.Errorf("owner notices %d, %v", notices, err)
	}
	ev := f.events(t, id, "reconcile.fixed")[0]["changes"].(map[string]any)["features.sudo"].(map[string]any)
	if ev["before"] != true || ev["after"] != false {
		t.Errorf("recorded change %v", ev)
	}
}

func TestReconcileRestoresTheBaselineFirewall(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	before, _ := f.fake.FirewallRules(ctx, "pve-mock", vmid)
	if err := f.fake.DeleteFirewallRule(ctx, "pve-mock", vmid, 0); err != nil {
		t.Fatal(err)
	}
	fixed, passes := metricstest.Total(metrics.ReconcileCorrections, "kind", "firewall"), metricstest.Total(metrics.ReconcileDuration)

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if metricstest.Total(metrics.ReconcileCorrections, "kind", "firewall") < fixed+1 || metricstest.Total(metrics.ReconcileDuration) < passes+1 {
		t.Error("the correction and the pass were not counted for /metrics")
	}
	after, _ := f.fake.FirewallRules(ctx, "pve-mock", vmid)
	if len(after) != len(before) {
		t.Errorf("rules %d after, %d before", len(after), len(before))
	}
	got := f.fixes(t, id)
	if len(got) != 2 || got[1] != "firewall" {
		t.Errorf("fixes %v", got)
	}
}

// §7.4: an igloo built before it had the igloo resolver gets it.
func TestReconcilePointsTheIglooAtTheIglooResolver(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	if err := f.fake.Configure(ctx, "pve-mock", vmid, url.Values{"nameserver": {"192.168.1.1"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if ct, _ := f.fake.Container(vmid); ct.Config.Get("nameserver") != "10.77.0.1" {
		t.Errorf("nameserver %q", ct.Config.Get("nameserver"))
	}
	if n := len(slices.DeleteFunc(f.fixes(t, id), func(w string) bool { return w != "nameserver" })); n != 1 {
		t.Errorf("corrected %d times", n)
	}
}

// §7.4: a name that resolves somewhere new moves its rule, and is audited.
func TestReconcileAuditsADataNameThatResolvesElsewhere(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	src, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "db.firm.example", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	on := true
	pass := func(addr string) {
		t.Helper()
		// A new Delivery each time: an answer is otherwise kept for five minutes.
		r.Data = &datasources.Delivery{Allowed: allowed,
			Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }},
			Resolve: func(context.Context, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr(addr)}, nil
			}}
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	audited := func() []string {
		t.Helper()
		var got []string
		if err := f.pool.QueryRow(ctx, `SELECT coalesce(array_agg((details_json->'changes'->>'source') || ' ' || (details_json->'changes'->>'old') || ' ' || (details_json->'changes'->>'new') ORDER BY id), '{}')
			FROM audit_events WHERE action = 'igloo.reconcile' AND details_json->>'what' = 'data_firewall' AND target_id = $1`, id.String()).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	pass("10.20.1.5")
	before := audited()
	pass("10.20.1.5")
	if got := audited(); len(got) != len(before) {
		t.Errorf("an unchanged address was audited: %v", got)
	}
	pass("10.20.1.9")
	if got := audited(); len(got) != len(before)+1 || got[len(got)-1] != `warehouse ["10.20.1.5:5432"] ["10.20.1.9:5432"]` {
		t.Errorf("audited %q", got)
	}
	if slices.Contains(f.fixes(t, id), "firewall") {
		t.Error("a re-resolved name is not drift")
	}
}

// cluster answers only what syncServices asks of Proxmox: no IPSet rights,
// and one node that is off.
type cluster struct {
	proxmox.API
	denied bool
}

func (c cluster) IPSets(context.Context) ([]string, error) {
	if c.denied {
		return nil, &proxmox.Error{Kind: proxmox.Denied, Op: "GET ipset"}
	}
	return []string{infraIPSet, ServicesIPSet}, nil
}

func (cluster) IPSet(context.Context, string) ([]proxmox.IPSetEntry, error) {
	return []proxmox.IPSetEntry{{CIDR: "10.20.1.5", Comment: servicesComment}}, nil
}

func (cluster) Resources(context.Context, string) ([]proxmox.Resource, error) {
	return []proxmox.Resource{{Node: "pve1", Status: "online"}, {Node: "pve2", Status: "offline"}}, nil
}

func TestTheServicesIPSetNeedsRightsOnlyForDirectDataAndSkipsNodesThatAreOff(t *testing.T) {
	ctx := context.Background()
	r := &Reconciler{svc: &Service{pve: cluster{denied: true}}}
	if err := r.syncServices(ctx); err != nil {
		t.Errorf("with no data reached directly: %v", err)
	}
	r.services.at = map[netip.Addr]bool{netip.MustParseAddr("10.20.1.5"): true}
	if err := r.syncServices(ctx); err == nil {
		t.Error("a token that cannot open the gateway must be told")
	}
	r.svc.pve = cluster{}
	var asked []string
	gateway := hostapi.NewFake()
	r.Hosts = func(node string) (hostapi.Host, error) {
		asked = append(asked, node)
		return gateway.Hosts()(node)
	}
	if err := r.syncServices(ctx); err != nil || !slices.Equal(asked, []string{"pve1"}) {
		t.Errorf("gateways asked: %v, %v", asked, err)
	}
}

// §7.2: an exclusion has no counterpart in the gateway's set, so whatever it
// touches stays out.
func TestGatewayElementsLeaveOutWhatTheSetCannotHold(t *testing.T) {
	got := gatewayElements(context.Background(), []proxmox.IPSetEntry{{CIDR: "10.20.1.5"}, {CIDR: "10.30.0.0/24"},
		{CIDR: "10.30.0.7", NoMatch: 1}, {CIDR: "dc/some-alias"}, {CIDR: "fd00::/8"}, {CIDR: "10.40.0.0/24"}})
	if !slices.Equal(got, []string{"10.20.1.5", "10.40.0.0/24"}) {
		t.Errorf("elements %v", got)
	}
}

// shaped is generous entitlements, with the policy version that granted the cores.
type shaped struct{ version int }

func (s *shaped) For(ctx context.Context, user string) (map[string]entitlements.Field, error) {
	out, _ := generous.For(ctx, user)
	f := out["igloos.cores"]
	f.Steps = []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Dev-Standard", PolicyID: "p1", Version: s.version, Changed: true}}
	out["igloos.cores"] = f
	return out, nil
}

func TestReconcileRecordsThePolicyVersionsBehindAnIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	e := &shaped{version: 7}
	id, _, r := f.running(t, generous)
	r.ents = e
	recorded := func() string {
		t.Helper()
		var got string
		if err := f.pool.QueryRow(ctx, `SELECT policy_versions_json::text FROM igloos WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := recorded(); got != `[{"id": "p1", "name": "Dev-Standard", "version": 7}]` {
		t.Errorf("recorded %s", got)
	}
	if n := len(f.events(t, id, "reconcile.policies")); n != 1 {
		t.Errorf("%d events for one set of versions, want 1", n)
	}

	e.version = 8
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	events := f.events(t, id, "reconcile.policies")
	if len(events) != 2 || !strings.Contains(recorded(), `"version": 8`) {
		t.Fatalf("after the policy changed: %s, events %v", recorded(), events)
	}
	if before := events[1]["before"].([]any)[0].(map[string]any)["version"]; before != float64(7) {
		t.Errorf("the event's before = %v, want version 7", before)
	}
}

func TestReconcileLocksPackageSettingsAndAuditsDrift(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	locked := ents{"packages.package_config_locked": "true"}
	maps.Copy(locked, generous)
	id, d, r := f.running(t, locked)
	f.Entitlements = locked
	d.applied = nil
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.applied) != 1 || !d.applied[0].PackagesLocked {
		t.Fatalf("applied %v", d.applied)
	}

	// The agent put back a file the person changed: that is audited once.
	d.drift = []string{"~/.npmrc"}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.fixes(t, id); !slices.Equal(got, []string{"agent_config", "package_config"}) {
		t.Errorf("fixes %v", got)
	}
}

func TestReconcileDeliversSecretsAgainWhenWhatIsAllowedChanges(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	catalog := secrets.NewCatalog(f.pool)
	for _, e := range []struct{ id, env string }{{"market-data", "MARKET_DATA_KEY"}, {"trades-uat", "TRADES_UAT"}} {
		if _, err := catalog.Create(ctx, e.id, secrets.Draft{Name: e.id, VaultName: e.id, EnvVar: e.env}); err != nil {
			t.Fatal(err)
		}
	}
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{"market-data": "md", "trades-uat": "tu"}}
	e := ents{"secrets.secret_names": `["market-data", "trades-*"]`} //nolint:gosec // G101: secret names, no values
	maps.Copy(e, generous)
	f.Entitlements = e
	id, d, r := f.running(t, e)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"secrets.secret_names": ["market-data", "trades-uat"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	d.secrets = nil

	// Chosen after it was built: the next pass hands both over, once.
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(d.secrets) != 1 || len(d.secrets[0].Secrets) != 2 {
		t.Fatalf("delivered %+v", d.secrets)
	}

	// The policy no longer grants trades-*: the choice is clamped and the
	// secret taken away.
	e["secrets.secret_names"] = `["market-data"]`
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.secrets) != 2 || !slices.Equal(d.secrets[1].Secrets, []agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: "md"}}) {
		t.Fatalf("after the policy change %+v", d.secrets)
	}
	if got := f.fixes(t, id); !slices.Contains(got, "secrets") || !slices.Contains(got, "settings") {
		t.Errorf("fixes %v", got)
	}

	// Refresh secrets fetches a rotated value at once, and is audited.
	f.Secrets.Vault = secrets.Fake{"market-data": "md-rotated"}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.RefreshSecrets(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	if len(d.secrets) != 3 || d.secrets[2].Secrets[0].Value != "md-rotated" || f.audits(t, "igloo.refresh_secrets", "success") != 1 {
		t.Errorf("after the refresh %+v", d.secrets)
	}
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	var busy *Busy
	if _, err := f.RefreshSecrets(ctx, id.String(), by); !errors.As(err, &busy) {
		t.Errorf("refreshing a stopped igloo: %v", err)
	}
}

func TestPersonalSecretsReachTheirIgloosAndFollowChanges(t *testing.T) {
	ctx := context.Background()
	// Every value below begins with s3cr3t, so none may turn up in a log line
	// or a table (spec §32.6).
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(was)
	f := newFixture(t, 20000, 20099)
	catalog := secrets.NewCatalog(f.pool)
	if _, err := catalog.Create(ctx, "market-data", secrets.Draft{Name: "Market data", VaultName: "md", EnvVar: "MARKET_DATA_KEY"}); err != nil {
		t.Fatal(err)
	}
	f.Secrets = &secrets.Delivery{Catalog: catalog, Vault: secrets.Fake{"md": "s3cr3t-md"}}
	f.Personal = secrets.NewPersonal(f.pool, f.keys)
	e := ents{"secrets.secret_names": `["market-data"]`, "secrets.personal": "true"} //nolint:gosec // G101: secret names, no values
	maps.Copy(e, generous)
	f.Entitlements = e
	id, d, r := f.running(t, e)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"secrets.secret_names": ["market-data"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	other := "0b6d1c2e-3f4a-4b5c-8d9e-0f1a2b3c4d5e"
	for _, p := range []secrets.PersonalDraft{
		{Name: "MY_TOKEN", Value: "s3cr3t-mine", Delivery: "env"},
		{Name: "MY_PEM", Value: "s3cr3t-pem", Delivery: "file"},
		{Name: "ELSEWHERE", Value: "s3cr3t-no", Delivery: "env", Igloos: []string{other}},
		{Name: "MARKET_DATA_KEY", Value: "s3cr3t-clash", Delivery: "env"}, // the catalogue's variable wins
	} {
		if _, err := f.Personal.Create(ctx, f.owner, 10, p); err != nil {
			t.Fatal(err)
		}
	}
	d.secrets = nil
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	want := []agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: "s3cr3t-md"}, {Name: "MY_PEM", Value: "s3cr3t-pem", File: true, Personal: true}, {Name: "MY_TOKEN", Value: "s3cr3t-mine", Personal: true}}
	if len(d.secrets) != 1 || !slices.Equal(d.secrets[0].Secrets, want) {
		t.Fatalf("delivered %+v", d.secrets)
	}
	if f.audits(t, "personal_secret.inject", "success") != 2 || f.audits(t, "personal_secret.inject", "failure") != 1 {
		t.Errorf("inject audits wrong")
	}

	// A rotation reaches the igloo at the next pass, by itself.
	list, _ := f.Personal.List(ctx, f.owner)
	tokenID := list[slices.IndexFunc(list, func(p secrets.PersonalSecret) bool { return p.Name == "MY_TOKEN" })].ID
	if _, rotated, err := f.Personal.Change(ctx, f.owner, tokenID, secrets.PersonalDraft{Value: "s3cr3t-mine-2", Delivery: "env"}); err != nil || !rotated {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.secrets) != 2 || !slices.Contains(d.secrets[1].Secrets, agentapi.Secret{Name: "MY_TOKEN", Value: "s3cr3t-mine-2", Personal: true}) {
		t.Fatalf("after the rotation %+v", d.secrets)
	}

	// An igloo that cannot be reached is logged, without what it was to get.
	d.down = true
	if _, _, err := f.Personal.Change(ctx, f.owner, tokenID, secrets.PersonalDraft{Value: "s3cr3t-mine-3", Delivery: "env"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	d.down, d.secrets = false, d.secrets[:2]
	if !strings.Contains(logs.String(), id.String()) || strings.Contains(logs.String(), "s3cr3t") {
		t.Errorf("logged: %s", logs.String())
	}
	var holds string
	if err := f.pool.QueryRow(ctx, `SELECT coalesce(string_agg(table_name, ', '), '') FROM information_schema.tables
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'
			AND xpath_exists('//row', query_to_xml(format($q$SELECT 1 FROM %I x WHERE x::text LIKE '%%s3cr3t%%'$q$, table_name), false, false, ''))`).Scan(&holds); err != nil || holds != "" {
		t.Errorf("a secret's value is in table %q (%v)", holds, err)
	}

	// Without secrets.personal, they are taken away.
	e["secrets.personal"] = "false"
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(d.secrets) != 3 || !slices.Equal(d.secrets[2].Secrets, []agentapi.Secret{{Name: "MARKET_DATA_KEY", Value: "s3cr3t-md"}}) {
		t.Fatalf("after the entitlement went %+v", d.secrets)
	}

	// Suspended long enough, the person's personal secrets go with their igloos.
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual', suspended_at = now() - interval '400 days' WHERE id = $1`, f.owner); err != nil {
		t.Fatal(err)
	}
	r.deleteLongSuspended(ctx)
	f.actions.Wait()
	if left, _ := f.Personal.List(ctx, f.owner); len(left) != 0 || f.audits(t, "personal_secret.delete", "success") != 4 {
		t.Errorf("left %+v", left)
	}
}

func TestReconcileTellsTheOwnerOnceOfANewerTemplate(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	_, _, r := f.running(t, generous)
	count := func() int {
		var n int
		if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE kind = $1", notify.IglooUpdateAvailable).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := r.Pass(ctx); err != nil || count() != 0 {
		t.Fatalf("no newer version: %d notices, %v", count(), err)
	}
	// A newer deprecated build is no update; a newer current one is, once.
	if _, err := f.pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid, built_at)
		SELECT id, 'newer', name, flavour, 'deprecated', vmid + 1, now() + interval '1 day' FROM templates`); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil || count() != 0 {
		t.Fatalf("newer but deprecated: %d notices, %v", count(), err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE templates SET status = 'current' WHERE version = 'newer'"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if count() != 1 {
		t.Errorf("%d update notices, want 1", count())
	}
}

// dataRules lets the owner read the "warehouse" source without asking, or
// nothing once it is false.
type dataRules struct{ on *bool }

func (d dataRules) For(context.Context, string) (map[string]entitlements.Field, error) {
	if !*d.on {
		return nil, nil
	}
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{{Layer: entitlements.LayerGrant, Policy: "Data",
		Value: json.RawMessage(`[{"source": "slug:warehouse", "mode": "read", "auth_mode": "user_password"},
			{"source": "slug:prices", "mode": "read", "auth_mode": "anonymous"}]`)}}}}, nil
}

func TestReconcileOpensTheFirewallToAttachedDataAndClosesItWhenAccessEnds(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, agent, r := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	// The source's own CA bundle must reach the igloo's trust store (§8.1).
	tlsServer := httptest.NewTLSServer(nil)
	t.Cleanup(tlsServer.Close)
	if _, err := packages.NewCABundles(f.pool).Create(ctx, "warehouse-ca", packages.CABundleDraft{Name: "Warehouse CA",
		PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))}); err != nil {
		t.Fatal(err)
	}
	src, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Database: "w", CABundle: "warehouse-ca"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	prices, err := catalog.Create(ctx, "prices", datasources.Draft{Name: "Prices", Type: "http_api", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{BaseURLs: []string{"https://prices.firm.example/v1", "https://ticks.firm.example:8443/"}, AuthStyle: "none"},
		AuthModes: []string{"anonymous"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), prices, datasources.Use{Mode: "read", AuthMode: "anonymous"}); err != nil {
		t.Fatal(err)
	}
	on := true
	r.Data = &datasources.Delivery{Allowed: allowed,
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
	f.Data = &datasources.Broker{Checker: r.Data.Checker}
	f.Internal = testNetwork.Internal
	gateway := hostapi.NewFake()
	r.Hosts = gateway.Hosts()
	var flushed []hostapi.Flows
	r.Flush = func(_ context.Context, _ string, fl hostapi.Flows) error { flushed = append(flushed, fl); return nil }
	dataRule := func() *proxmox.Rule {
		rules, _ := f.fake.FirewallRules(ctx, "pve-mock", vmid)
		for _, x := range rules {
			if network.IsData(x) {
				return &x
			}
		}
		return nil
	}

	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if x := dataRule(); x == nil || x.Dest != "10.20.1.5" || x.Dport != "5432" || x.Type != "out" {
		t.Fatalf("the data rule %+v", x)
	}
	// An HTTPS API goes through the egress proxy, not the firewall.
	if hosts, err := r.Data.Checker.Proxied(ctx, id.String()); err != nil || !maps.Equal(hosts, map[string]string{"prices.firm.example": "prices", "ticks.firm.example:8443": "prices"}) {
		t.Errorf("proxied %v %v", hosts, err)
	}
	if got := f.fixes(t, id); slices.Contains(got, "firewall") || slices.Contains(got, "data") {
		t.Errorf("opening attached data is not drift: %v", got)
	}
	// The agent writes the connection files, once while nothing changes.
	if len(agent.data) != 1 || len(agent.data[0].Sources) != 2 {
		t.Fatalf("data sent %+v", agent.data)
	}
	ws := agent.data[0].Sources
	if w := ws[slices.IndexFunc(ws, func(x agentapi.DataSource) bool { return x.Slug == "warehouse" })]; w.Host != "10.20.1.5" || w.Port != 5432 || w.Mode != "read" || w.AuthMode != "user_password" || w.Settings["sslmode"] != "verify-full" {
		t.Errorf("warehouse file %+v", w)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(agent.data) != 1 {
		t.Errorf("unchanged data sent again: %d", len(agent.data))
	}
	// §7.5: a source reached directly skips the proxy; an HTTPS API does not.
	if got := agent.applied[len(agent.applied)-1].NoProxy; got != "localhost,127.0.0.1,::1,10.77.0.2,10.20.1.5" {
		t.Errorf("no_proxy %q", got)
	}
	if got := agent.applied[len(agent.applied)-1].Packages; len(got) != 1 || got[0].Path != agentapi.CADir+"warehouse-ca-1.crt" {
		t.Errorf("CA files %+v", got)
	}
	// The gateway forwards to the address; an entry added by hand stays.
	if set, _ := f.fake.IPSet(ctx, ServicesIPSet); len(set) != 1 || set[0] != (proxmox.IPSetEntry{CIDR: "10.20.1.5", Comment: "iglu:data"}) {
		t.Errorf("iglu_services %+v", set)
	}
	// §7.2: the sets are made when missing, and the gateway's follows.
	if set, _ := f.fake.IPSet(ctx, "iglu_infra"); len(set) != 1 || set[0].CIDR != "10.77.0.2" {
		t.Errorf("iglu_infra %+v", set)
	}
	if got := gateway.Services("pve-mock"); !slices.Equal(got, []string{"10.20.1.5"}) {
		t.Errorf("the gateway was given %v", got)
	}
	if err := f.fake.AddToIPSet(ctx, ServicesIPSet, proxmox.IPSetEntry{CIDR: "fd00::1", Comment: "not for an IPv4 set"}); err != nil {
		t.Fatal(err)
	}
	if err := f.fake.AddToIPSet(ctx, ServicesIPSet, proxmox.IPSetEntry{CIDR: "10.30.0.0/24", Comment: "by hand"}); err != nil {
		t.Fatal(err)
	}

	on = false // the rule behind the attachment is gone
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if x := dataRule(); x != nil {
		t.Errorf("the rule stayed: %+v", x)
	}
	if hosts, err := r.Data.Checker.Proxied(ctx, id.String()); err != nil || len(hosts) != 0 {
		t.Errorf("proxied after %v %v", hosts, err)
	}
	if set, _ := f.fake.IPSet(ctx, ServicesIPSet); len(set) != 2 || set[1].CIDR != "10.30.0.0/24" {
		t.Errorf("iglu_services after %+v", set)
	}
	// The detached address leaves the gateway; the hand-kept one stays.
	if got := gateway.Services("pve-mock"); !slices.Equal(got, []string{"10.30.0.0/24"}) {
		t.Errorf("the gateway was left with %v", got)
	}
	if n := len(agent.data); n != 2 || len(agent.data[1].Sources) != 0 {
		t.Errorf("the files were not removed: %+v", agent.data)
	}
	if len(flushed) != 1 || flushed[0].Target != "10.20.1.5" || flushed[0].Port != 5432 || flushed[0].Protocol != "tcp" {
		t.Errorf("flows ended %+v", flushed)
	}
	if got := f.fixes(t, id); !slices.Contains(got, "data") {
		t.Errorf("fixes %v", got)
	}
	at, err := access.Attachments(ctx, id.String())
	if err != nil || len(at) != 2 || at[0].Status != "expired" || at[1].Status != "expired" {
		t.Errorf("attachment %+v %v", at, err)
	}

	// With several Iglu instances, passes alternate between them: a detach
	// sent by one and an attach again must still reach the agent through the
	// other.
	on = true
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	other := NewReconciler(f.Service, testNetwork, generous, notify.New(f.pool))
	other.Data = r.Data
	if err := access.Detach(ctx, id.String(), prices); err != nil {
		t.Fatal(err)
	}
	if err := other.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), prices, datasources.Use{Mode: "read", AuthMode: "anonymous"}); err != nil {
		t.Fatal(err)
	}
	sent := len(agent.data)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if len(agent.data) != sent+1 || len(agent.data[sent].Sources) != 2 {
		t.Errorf("the attach again did not reach the agent: %d sends after %d", len(agent.data), sent)
	}
}

// Spec §29.3: a practice igloo keeps to the practice limits whatever its
// owner may have, and is deleted a day after it was made.
func TestReconcileHoldsAPracticeIglooToItsLimitsAndDeletesItAfterADay(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo',
		settings_json = settings_json || '{"igloos.cores": 4, "network.network_mode": "open"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	var cores int
	var mode string
	if err := f.pool.QueryRow(ctx, `SELECT (settings_json->>'igloos.cores')::int, settings_json->>'network.network_mode' FROM igloos WHERE id = $1`, id).Scan(&cores, &mode); err != nil {
		t.Fatal(err)
	}
	if cores != 1 || mode != "none" {
		t.Errorf("practice igloo has %d cores and network %q, want 1 and none", cores, mode)
	}

	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET created_at = now() - interval '25 hours' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	r.deleteExpiredPractice(ctx)
	f.actions.Wait()
	var status string
	if err := f.pool.QueryRow(ctx, `SELECT status FROM igloos WHERE id = $1`, id).Scan(&status); err == nil && status != "deleting" && status != "deleted" {
		t.Errorf("a day-old practice igloo is %s", status)
	}
	if f.audits(t, "igloo.delete", "success") != 1 {
		t.Error("the deletion was not audited")
	}
}

// Spec §8.6: Reset puts back a disk without the data files, so they are sent
// again though nothing about them changed.
func TestReconcileSendsDataFilesAgainAfterAReset(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, agent, r := f.running(t, generous)
	allowed := func() []netip.Prefix { return nil }
	r.Data = &datasources.Delivery{Allowed: allowed, Checker: &datasources.Checker{Catalog: datasources.NewCatalog(f.pool, allowed),
		Access: datasources.NewAccess(f.pool), Fields: dataRules{new(bool)}, Decode: func(string, any) error { return nil }}}
	pass := func(want int) {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		if len(agent.data) != want {
			t.Fatalf("data files sent %d times, want %d", len(agent.data), want)
		}
	}
	pass(1)
	pass(1)
	if _, err := f.Reset(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	pass(2)
}

// Spec §12.5: the igloo's owner can make its agent fail, so that must not
// keep data reachable after it was taken away.
func TestReconcileClosesDataThoughTheAgentDoesNotAnswer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, agent, r := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	// The source's own CA bundle must reach the igloo's trust store (§8.1).
	tlsServer := httptest.NewTLSServer(nil)
	t.Cleanup(tlsServer.Close)
	if _, err := packages.NewCABundles(f.pool).Create(ctx, "warehouse-ca", packages.CABundleDraft{Name: "Warehouse CA",
		PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tlsServer.Certificate().Raw}))}); err != nil {
		t.Fatal(err)
	}
	src, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Database: "w", CABundle: "warehouse-ca"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	on := true
	r.Data = &datasources.Delivery{Allowed: allowed,
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	if set, _ := f.fake.IPSet(ctx, ServicesIPSet); len(set) != 1 {
		t.Fatalf("iglu_services %+v", set)
	}

	agent.down, on = true, false
	var logs bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(was)
	if err := r.Pass(ctx); err != nil {
		t.Fatal(err)
	}
	rules, _ := f.fake.FirewallRules(ctx, "pve-mock", vmid)
	if slices.ContainsFunc(rules, network.IsData) {
		t.Errorf("the data rule stayed: %+v", rules)
	}
	if set, _ := f.fake.IPSet(ctx, ServicesIPSet); len(set) != 0 {
		t.Errorf("iglu_services after %+v", set)
	}
	if got := logs.String(); !strings.Contains(got, "reconcile.failed") || !strings.Contains(got, "connection refused") {
		t.Errorf("the agent's failure was not logged: %s", got)
	}
}

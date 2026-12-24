package egress

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

type ents map[string]bool

func (e ents) For(_ context.Context, user string) (map[string]entitlements.Field, error) {
	v, _ := json.Marshal(e[user])
	return map[string]entitlements.Field{"packages.allow_public_registries": {Value: v}}, nil
}

func TestTheIglooIsFoundByItsActiveAddress(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	global := settings.New(pool)
	if err := global.Set(ctx, "network.egress_blocklist", json.RawMessage(`["*.pastebin.com"]`)); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	add := func(status, ip, settings string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'igloo-'||substr(md5(random()::text), 1, 8), $2, $3) RETURNING id::text`,
			owner, status, settings).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO ip_allocations (ip, igloo_id) VALUES ($1, $2)`, ip, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if _, err := pool.Exec(ctx, `INSERT INTO egress_sets (id, name, domains, review_due_at) VALUES ('ms-docs', 'Microsoft docs', '{learn.microsoft.com}', '2027-01-01')`); err != nil {
		t.Fatal(err)
	}
	running := add("running", "10.77.0.10", `{"network.network_mode": "allowlist", "network.extra_domains": ["docs.python.org"], "network.egress_sets": ["ms-docs", "gone"]}`)
	add("quarantined", "10.77.0.11", `{"network.network_mode": "open"}`)
	add("stopped", "10.77.0.12", `{"network.network_mode": "open"}`)
	bare := add("running", "10.77.0.13", `{}`)

	lookup := Lookup(store.New(pool), global, ents{owner: true}, nil, false)
	ig, err := lookup(ctx, netip.MustParseAddr("10.77.0.10"))
	if err != nil {
		t.Fatal(err)
	}
	if ig.ID != running || ig.Owner != owner || ig.Rules.Mode != "allowlist" || !ig.Rules.PublicRegistries ||
		len(ig.Rules.Domains) != 2 || ig.Rules.Domains[1] != "learn.microsoft.com" || len(ig.Rules.Blocklist) != 1 || len(ig.Rules.Registries) == 0 {
		t.Errorf("got %+v", ig)
	}
	// §12.19: the collaboration server is reached only while someone is
	// invited, and never with no network access.
	if err := global.Set(ctx, "collab.server_url", json.RawMessage(`"http://Collab.firm.example:8100"`)); err != nil {
		t.Fatal(err)
	}
	collabOf := func(ip string) string {
		ig, err := lookup(ctx, netip.MustParseAddr(ip))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(ig.Rules.Collab, " ")
	}
	if got := collabOf("10.77.0.10"); got != "" {
		t.Errorf("nobody is invited, and the igloo reaches %q", got)
	}
	for _, id := range []string{running, bare} {
		if _, err := pool.Exec(ctx, `INSERT INTO collab_sessions (igloo_id, started_at, ends_at) VALUES ($1, now(), now() + interval '1 hour')`, id); err != nil {
			t.Fatal(err)
		}
	}
	if got := collabOf("10.77.0.10"); got != "collab.firm.example:8100" {
		t.Errorf("with someone invited the igloo reaches %q", got)
	}
	if got := collabOf("10.77.0.13"); got != "" {
		t.Errorf("an igloo with no network access reaches %q", got)
	}
	for _, ip := range []string{"10.77.0.11", "10.77.0.12", "10.77.0.99"} {
		if _, err := lookup(ctx, netip.MustParseAddr(ip)); !errors.Is(err, ErrUnknownIgloo) {
			t.Errorf("%s: %v, want ErrUnknownIgloo", ip, err)
		}
	}
	ig, err = lookup(ctx, netip.MustParseAddr("10.77.0.13"))
	if err != nil || ig.ID != bare || ig.Rules.Mode != "none" {
		t.Errorf("an igloo without a stored mode: %+v, %v", ig, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE ip_allocations SET released_at = now() WHERE igloo_id = $1`, running); err != nil {
		t.Fatal(err)
	}
	if _, err := lookup(ctx, netip.MustParseAddr("10.77.0.10")); !errors.Is(err, ErrUnknownIgloo) {
		t.Errorf("a released address still found its igloo: %v", err)
	}
}

func TestUsageIsAddedUpAndPurged(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	const igloo, user = "00000000-0000-0000-0000-000000000001", "00000000-0000-0000-0000-000000000002"
	row := UsageRow{Igloo: igloo, Owner: user, Host: "pypi.org", Minute: now, Connections: 1, BytesUp: 10, BytesDown: 100}
	write := WriteUsage(store.New(pool))
	if err := write(ctx, []UsageRow{row}); err != nil {
		t.Fatal(err)
	}
	if err := write(ctx, []UsageRow{row}); err != nil {
		t.Fatal(err)
	}
	var hosts string
	var conns, up, down int64
	if err := pool.QueryRow(ctx, `SELECT string_agg(host, ','), sum(connections), sum(bytes_up), sum(bytes_down) FROM egress_usage`).Scan(&hosts, &conns, &up, &down); err != nil {
		t.Fatal(err)
	}
	if hosts != "pypi.org" || conns != 2 || up != 20 || down != 200 {
		t.Errorf("usage = %s %d %d %d, want pypi.org added up twice", hosts, conns, up, down)
	}
}

func TestTheIgloosProfilesOpenTheirRegistryHosts(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var owner, igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO package_registries (id, name, ecosystem, url, enabled, trusted_host) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/pypi/simple/', true, false),
			('old-npm', 'Old npm', 'npm', 'http://npm.firm.example:8081/', true, true),
			('off-npm', 'Off npm', 'npm', 'https://off.firm.example/', false, false),
			('scoped', 'Scoped npm', 'npm', 'https://scoped.firm.example:8443/npm/', true, false),
			('unused', 'Unused', 'pip', 'https://unused.firm.example/', true, false)`,
		`INSERT INTO package_profiles (id, name, entries_json, extra_config_json) VALUES
			('ds', 'Data science', '{"pip": ["nexus-pypi"], "npm": ["old-npm", "off-npm"]}',
			 '{"npm": {"scopes": {"@firm": "scoped"}}, "conda": {"custom_channels": {"firm": "https://conda.firm.example/firm"}}}'),
			('other', 'Other', '{"pip": ["unused"]}', '{}')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'igloo-pkgs', 'running', '{"network.network_mode": "none", "packages.package_profiles": ["ds"]}') RETURNING id::text`,
		owner).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ip_allocations (ip, igloo_id) VALUES ('10.77.0.20', $1)`, igloo); err != nil {
		t.Fatal(err)
	}
	ig, err := Lookup(store.New(pool), settings.New(pool), ents{owner: false}, nil, false)(ctx, netip.MustParseAddr("10.77.0.20"))
	if err != nil {
		t.Fatal(err)
	}
	// Enabled registries of the igloo's profiles, as entries and scopes, and
	// conda channels: reachable even with no network access, at their ports.
	for host, port := range map[string]int{"nexus.firm.example": 443, "npm.firm.example": 8081, "scoped.firm.example": 8443, "conda.firm.example": 443} {
		if ok, why := ig.Rules.Allows(host, port); !ok {
			t.Errorf("%s:%d refused (%s); always = %v", host, port, why, ig.Rules.Always)
		}
	}
	if !slices.Contains(ig.Rules.Internal, "nexus.firm.example") || !slices.Contains(ig.Rules.Internal, "npm.firm.example:8081") {
		t.Errorf("profile hosts may be inside the firm; internal = %v", ig.Rules.Internal)
	}
	for _, host := range []string{"off.firm.example", "unused.firm.example"} {
		if ok, _ := ig.Rules.Allows(host, 443); ok {
			t.Errorf("%s allowed; always = %v", host, ig.Rules.Always)
		}
	}
}

// §7.5 none: only the source-control hosts the igloo's own repositories need.
func TestNoneModeAllowsOnlyTheHostsOfTheIglooRepositories(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, display_name) VALUES ('00000000-0000-4000-8000-000000000001', 'Olga')`,
		`INSERT INTO igloos (id, owner_id, name, status, settings_json) VALUES ('00000000-0000-4000-8000-000000000a11',
			'00000000-0000-4000-8000-000000000001', 'igloo-scm', 'running', '{"network.network_mode": "none"}')`,
		`INSERT INTO ip_allocations (ip, igloo_id) VALUES ('10.77.0.40', '00000000-0000-4000-8000-000000000a11')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	noMicrosoft := false
	check := func(providers string, want map[string]bool) {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE igloos SET scm_providers = $1`, providers); err != nil {
			t.Fatal(err)
		}
		ig, err := Lookup(store.New(pool), settings.New(pool), ents{}, nil, noMicrosoft)(ctx, netip.MustParseAddr("10.77.0.40"))
		if err != nil {
			t.Fatal(err)
		}
		for host, ok := range want {
			if got, why := ig.Rules.Allows(host, 443); got != ok {
				t.Errorf("%s with %s: %v %s", host, providers, got, why)
			}
		}
	}
	check("{}", map[string]bool{"github.com": false, "dev.azure.com": false})
	check("{github}", map[string]bool{"github.com": true, "objects.githubusercontent.com": true, "dev.azure.com": false})
	check("{azure_devops}", map[string]bool{"github.com": false, "dev.azure.com": true, "firm.visualstudio.com": true})
	noMicrosoft = true // extension spec §38.3
	check("{github,azure_devops}", map[string]bool{"github.com": true, "dev.azure.com": false, "firm.visualstudio.com": false})
}

type aiEnts []string

func (e aiEnts) For(context.Context, string) (map[string]entitlements.Field, error) {
	v, _ := json.Marshal([]string(e))
	return map[string]entitlements.Field{"ai.ai_providers": {Value: v}}, nil
}

// Spec §12.11: a provider the igloo did not choose, or may no longer use, is
// blocked in every mode, open included; gateway-only closes direct ones.
func TestAIProvidersAreOpenOnlyWhereChosenAndAllowed(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO ai_providers (id, name, egress_domains, via_gateway, enabled) VALUES
			('gw', 'Gateway', '{ai.firm.example}', true, true),
			('copilot', 'Copilot', '{*.githubcopilot.com,copilot-proxy.githubusercontent.com}', false, true),
			('off', 'Off', '{off.example}', true, false)`,
		`INSERT INTO igloos (id, owner_id, name, status, settings_json) VALUES ('00000000-0000-4000-8000-000000000a11', '` + owner + `', 'igloo-ai', 'running',
			'{"network.network_mode": "open", "ai.ai_providers": ["gw", "copilot", "off"]}')`,
		`INSERT INTO ip_allocations (ip, igloo_id) VALUES ('10.77.0.30', '00000000-0000-4000-8000-000000000a11')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	global := settings.New(pool)
	check := func(entitled aiEnts, want map[string]string) {
		t.Helper()
		ig, err := Lookup(store.New(pool), global, entitled, nil, false)(ctx, netip.MustParseAddr("10.77.0.30"))
		if err != nil {
			t.Fatal(err)
		}
		for host, reason := range want {
			if ok, why := ig.Rules.Allows(host, 443); ok != (reason == "") || why != reason {
				t.Errorf("%s: %v %q, want %q", host, ok, why, reason)
			}
		}
	}
	open, err := Lookup(store.New(pool), global, aiEnts{"gw", "copilot"}, nil, false)(ctx, netip.MustParseAddr("10.77.0.30"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(open.Rules.Internal)
	if want := []string{"ai.firm.example", "copilot-proxy.githubusercontent.com"}; !slices.Equal(open.Rules.Internal, want) {
		t.Errorf("internal = %v, want %v (never a wildcard)", open.Rules.Internal, want)
	}
	check(aiEnts{"gw", "copilot", "off"}, map[string]string{"ai.firm.example": "", "x.githubcopilot.com": "", "off.example": DenyAIProvider, "example.org": ""})
	// Allowed, but not chosen for this igloo.
	if _, err := pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"ai.ai_providers": ["gw"]}'`); err != nil {
		t.Fatal(err)
	}
	check(aiEnts{"gw", "copilot"}, map[string]string{"ai.firm.example": "", "x.githubcopilot.com": DenyAIProvider})
	if _, err := pool.Exec(ctx, `UPDATE igloos SET settings_json = settings_json || '{"ai.ai_providers": ["gw", "copilot", "off"]}'`); err != nil {
		t.Fatal(err)
	}
	// The policy no longer allows Copilot: it closes at once, even its host under the always-open *.githubusercontent.com.
	check(aiEnts{"gw"}, map[string]string{"ai.firm.example": "", "x.githubcopilot.com": DenyAIProvider, "copilot-proxy.githubusercontent.com": DenyAIProvider})
	// Gateway-only needs the gateway's address too.
	if err := global.Set(ctx, "ai.gateway_only", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	check(aiEnts{"gw", "copilot"}, map[string]string{"x.githubcopilot.com": ""})
	if err := global.Set(ctx, "ai.gateway_url", json.RawMessage(`"https://ai.firm.example"`)); err != nil {
		t.Fatal(err)
	}
	check(aiEnts{"gw", "copilot"}, map[string]string{"ai.firm.example": "", "x.githubcopilot.com": DenyAIProvider})
}

// A program that keeps asking for what it may not have must not queue
// everybody's audited actions behind its own.
func TestARetryingIglooIsAuditedOnceAMinute(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	log := audit.New(pool, keys)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	log.Now = func() time.Time { return now }
	denied := AuditDenied(log)
	rows := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'egress.deny'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	one, two := Igloo{ID: "ig1"}, Igloo{ID: "ig2"}
	for range 50 {
		denied(ctx, one, "blocked.example", 443, DenyNotAllowed)
	}
	if n := rows(); n != 1 {
		t.Fatalf("%d events for one address, want 1", n)
	}
	for i := range 100 { // new names do not get round it
		denied(ctx, one, fmt.Sprintf("h%d.example", i), 443, DenyNotAllowed)
	}
	if n := rows(); n != maxDenied {
		t.Fatalf("%d events for one igloo, want %d", n, maxDenied)
	}
	denied(ctx, two, "blocked.example", 443, DenyNotAllowed)
	now = now.Add(time.Minute)
	denied(ctx, one, "blocked.example", 443, DenyNotAllowed)
	if n := rows(); n != maxDenied+2 {
		t.Fatalf("%d events, want one more for the other igloo and one for the next minute", n)
	}
}

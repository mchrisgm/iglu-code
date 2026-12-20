package egress

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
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

	lookup := Lookup(store.New(pool), global, ents{owner: true})
	ig, err := lookup(ctx, netip.MustParseAddr("10.77.0.10"))
	if err != nil {
		t.Fatal(err)
	}
	if ig.ID != running || ig.Owner != owner || ig.Rules.Mode != "allowlist" || !ig.Rules.PublicRegistries ||
		len(ig.Rules.Domains) != 2 || ig.Rules.Domains[1] != "learn.microsoft.com" || len(ig.Rules.Blocklist) != 1 || len(ig.Rules.Registries) == 0 {
		t.Errorf("got %+v", ig)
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
	old := UsageRow{Igloo: igloo, Owner: user, Host: "old.example", Minute: now.Add(-UsageKept - time.Hour), Connections: 1}
	write := WriteUsage(store.New(pool))
	if err := write(ctx, []UsageRow{row, old}); err != nil {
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
		t.Errorf("usage = %s %d %d %d, want pypi.org added up twice and the old row purged", hosts, conns, up, down)
	}
}

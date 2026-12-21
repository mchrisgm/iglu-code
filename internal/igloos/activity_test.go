package igloos

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestDataTrafficIsCountedFromTheGatewayAndTheProxy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20200, 20299)
	id, _, _ := f.running(t, generous)
	igloo := id.String()
	ig, err := f.Get(ctx, igloo)
	if err != nil {
		t.Fatal(err)
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	trades, err := catalog.Create(ctx, "trades", datasources.Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Port: 5432, Database: "trades"},
		AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "trades-svc"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	lake, err := catalog.Create(ctx, "lake", datasources.Draft{Name: "Lake", Type: "databricks", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "adb-1.azuredatabricks.net", HTTPPath: "/sql/1.0/warehouses/a"},
		AuthModes: []string{"entra_token"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []datasources.Source{trades, lake} {
		if _, err := access.Attach(ctx, igloo, s, datasources.Use{Mode: "read", AuthMode: s.AuthModes[0]}); err != nil {
			t.Fatal(err)
		}
	}
	checker := &datasources.Checker{Catalog: catalog, Access: access}
	activity := datasources.NewActivity(f.pool, checker)
	node := hostapi.NewFake()
	r := &Reconciler{svc: f.Service, Hosts: node.Hosts(), Activity: activity}
	ip := netip.MustParseAddr("10.77.0.40")
	targets := []store.ReconcileTargetsRow{{ID: ig.ID, OwnerID: ig.OwnerID, Node: ig.Node, Ip: &ip}}
	r.dataTargets.Store(igloo, map[netip.AddrPort]string{netip.MustParseAddrPort("10.20.1.5:5432"): "trades"})
	now := time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC)
	read := func(conns, up, down int64) {
		t.Helper()
		node.SetFlows(hostapi.FlowCounts{Gateway: true, Flows: []hostapi.FlowCount{
			{Igloo: "10.77.0.40", Target: "10.20.1.5", Port: 5432, Connections: conns, BytesUp: up, BytesDown: down},
			{Igloo: "10.77.0.40", Target: "10.20.9.9", Port: 1433, BytesUp: 999}, // not attached
		}})
		r.countFlows(ctx, targets, now)
	}
	usage := func(slug string) (conns, up, down int64) {
		t.Helper()
		err := f.pool.QueryRow(ctx, `SELECT coalesce(sum(connections), 0), coalesce(sum(bytes_up), 0), coalesce(sum(bytes_down), 0)
			FROM data_usage u JOIN data_sources s ON s.id = u.source_id WHERE s.slug = $1 AND u.igloo_id = $2`, slug, igloo).Scan(&conns, &up, &down)
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	read(5, 1000, 50000) // where counting starts
	if c, u, d := usage("trades"); c+u+d != 0 {
		t.Errorf("the first read counted %d %d %d", c, u, d)
	}
	read(6, 1500, 80000)
	if c, u, d := usage("trades"); c != 1 || u != 500 || d != 30000 {
		t.Errorf("after the second read: %d %d %d", c, u, d)
	}
	read(1, 200, 4000) // forgotten by the gateway and counted again from 0
	if c, u, d := usage("trades"); c != 2 || u != 700 || d != 34000 {
		t.Errorf("after the counters restarted: %d %d %d", c, u, d)
	}

	err = activity.FromProxy(ctx, []egress.UsageRow{
		{Igloo: igloo, Owner: f.owner, Host: "adb-1.azuredatabricks.net", Minute: now, Connections: 2, BytesUp: 10, BytesDown: 700},
		{Igloo: igloo, Owner: f.owner, Host: "pypi.org", Minute: now, Connections: 9, BytesUp: 1, BytesDown: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if c, u, d := usage("lake"); c != 2 || u != 10 || d != 700 {
		t.Errorf("proxied: %d %d %d", c, u, d)
	}
}

// flowsFixture is one running igloo with the trades source on 10.20.1.5:5432,
// a gateway whose counter for it reads what sent says, and the usage recorded.
func flowsFixture(t *testing.T) (reconciler func() *Reconciler, targets []store.ReconcileTargetsRow, sent func(int64), recorded func() int64) {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t, 20200, 20299)
	id, _, _ := f.running(t, generous)
	ig, err := f.Get(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	if _, err := catalog.Create(ctx, "trades", datasources.Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, Config: datasources.Config{Host: "10.20.1.5", Port: 5432, Database: "trades"},
		AuthModes: []string{"service"}, Secrets: datasources.SecretRefs{Read: "trades-svc"}, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	node := hostapi.NewFake()
	activity := datasources.NewActivity(f.pool, &datasources.Checker{Catalog: catalog, Access: access})
	ip := netip.MustParseAddr("10.77.0.40")
	reconciler = func() *Reconciler {
		r := &Reconciler{svc: f.Service, Hosts: node.Hosts(), Activity: activity}
		r.dataTargets.Store(id.String(), map[netip.AddrPort]string{netip.MustParseAddrPort("10.20.1.5:5432"): "trades"})
		return r
	}
	sent = func(up int64) {
		node.SetFlows(hostapi.FlowCounts{Gateway: true, Flows: []hostapi.FlowCount{{Igloo: "10.77.0.40", Target: "10.20.1.5", Port: 5432, BytesUp: up}}})
	}
	recorded = func() (up int64) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT coalesce(sum(bytes_up), 0) FROM data_usage`).Scan(&up); err != nil {
			t.Fatal(err)
		}
		return up
	}
	return reconciler, []store.ReconcileTargetsRow{{ID: ig.ID, OwnerID: ig.OwnerID, Node: ig.Node, Ip: &ip}}, sent, recorded
}

// Spec §8.7, §15.3: each Iglu instance takes passes in turn, and what one
// read last is where the next one counts from.
func TestDataTrafficIsCountedOnceAcrossServers(t *testing.T) {
	ctx := context.Background()
	reconciler, targets, sent, recorded := flowsFixture(t)
	two := []*Reconciler{reconciler(), reconciler()}
	for i := range 6 {
		sent(int64(i * 100))
		two[i%2].countFlows(ctx, targets, time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC))
	}
	if up := recorded(); up != 500 {
		t.Errorf("sent 500 bytes, recorded %d", up)
	}
	// A server started later counts from there too, and loses nothing.
	sent(650)
	reconciler().countFlows(ctx, targets, time.Date(2026, 12, 21, 9, 40, 0, 0, time.UTC))
	if up := recorded(); up != 650 {
		t.Errorf("sent 650 bytes, recorded %d", up)
	}
}

// The gateway keeps a counter for three hours after its igloo stops; with no
// igloo running the node is not read, and what was counted stays counted.
func TestDataTrafficIsNotCountedAgainAfterAStop(t *testing.T) {
	ctx := context.Background()
	reconciler, targets, sent, recorded := flowsFixture(t)
	r, at := reconciler(), time.Date(2026, 12, 21, 9, 30, 0, 0, time.UTC)
	sent(0)
	r.countFlows(ctx, targets, at)
	sent(100)
	r.countFlows(ctx, targets, at)
	r.countFlows(ctx, nil, at) // stopped: nothing runs on the node
	sent(150)
	r.countFlows(ctx, targets, at)
	if up := recorded(); up != 150 {
		t.Errorf("sent 150 bytes, recorded %d", up)
	}
}

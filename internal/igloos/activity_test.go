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

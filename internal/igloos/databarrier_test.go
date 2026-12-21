package igloos

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/network"
)

func TestAPersonWhoCrossesToTheOtherSideLosesASidedSourceAtTheNextReconcile(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, r := f.running(t, generous)
	vmid := f.vmidOf(t, id)
	group := func(name string) (out string) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ($1) RETURNING id::text`, name).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	research, trading := group("Research"), group("Trading")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, s.side, s.g FROM b, (VALUES ('a', $1::uuid), ('b', $2::uuid)) s(side, g)`, research, trading)

	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	on := true
	checker := &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}
	f.Data = &datasources.Broker{Checker: checker}
	r.Data = &datasources.Delivery{Allowed: allowed, Checker: checker}
	prices, err := catalog.Create(ctx, "prices", datasources.Draft{Name: "Prices", Type: "http_api", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, BarrierSide: research, Config: datasources.Config{BaseURLs: []string{"https://prices.firm.example/v1"}, AuthStyle: "none"},
		AuthModes: []string{"anonymous"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	warehouse, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, BarrierSide: research, Config: datasources.Config{Host: "10.20.1.5", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for src, mode := range map[*datasources.Source]string{&prices: "anonymous", &warehouse: "user_password"} {
		if _, err := access.Attach(ctx, id.String(), *src, datasources.Use{Mode: "read", AuthMode: mode}); err != nil {
			t.Fatal(err)
		}
	}
	state := func() (rule bool, status, reason string) {
		t.Helper()
		if err := r.Pass(ctx); err != nil {
			t.Fatal(err)
		}
		rules, _ := f.fake.FirewallRules(ctx, "pve-mock", vmid)
		for _, x := range rules {
			rule = rule || network.IsData(x)
		}
		if err := f.pool.QueryRow(ctx, `SELECT status, status_reason FROM data_attachments WHERE igloo_id = $1 AND source_id = $2`, id, warehouse.ID).Scan(&status, &reason); err != nil {
			t.Fatal(err)
		}
		return rule, status, reason
	}

	if rule, status, _ := state(); !rule || status != "attached" {
		t.Fatalf("on no side: rule %v, %s", rule, status)
	}
	if _, err := f.DataCredential(ctx, id.String(), "prices", "env"); err != nil {
		t.Fatalf("on no side: %v", err)
	}

	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, f.owner)
	_, err = f.DataCredential(ctx, id.String(), "prices", "env") // before the reconcile loop runs
	var p *datasources.Problem
	if !errors.As(err, &p) || p.Code != "refused" || p.Message != "This data source is on the other side of an information barrier." {
		t.Errorf("credential across the barrier: %v", err)
	}
	if rule, status, reason := state(); rule || status != "expired" || reason != "This data source is on the other side of an information barrier." {
		t.Errorf("across the barrier: rule %v, %s %q", rule, status, reason)
	}
	if hosts, err := checker.Proxied(ctx, id.String()); err != nil || len(hosts) != 0 {
		t.Errorf("proxied across the barrier: %v %v", hosts, err)
	}
}

func TestABarrierClosesABoundDrive(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, _, _ := f.running(t, generous)
	var research, trading string
	if err := f.pool.QueryRow(ctx, `WITH g AS (INSERT INTO groups (name) VALUES ('Research'), ('Trading') RETURNING id, name)
		SELECT (SELECT id::text FROM g WHERE name = 'Research'), (SELECT id::text FROM g WHERE name = 'Trading')`).Scan(&research, &trading); err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
			INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, s.side, s.g FROM b, (VALUES ('a', $1::uuid), ('b', $2::uuid)) s(side, g)`, []any{research, trading}},
		{`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, []any{trading, f.owner}},
	} {
		if _, err := f.pool.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	share, err := catalog.Create(ctx, "share", datasources.Draft{Name: "Share", Type: "smb", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, BarrierSide: research, Config: datasources.Config{UNC: `\\10.20.1.9\research`}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), share, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	on := true
	d := &datasources.Delivery{Allowed: allowed, Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
	drives := map[string]datasources.DriveState{"share": {Bound: true, Names: []string{"share"}}}
	if _, _, err := d.Deliver(ctx, id.String(), f.owner, "base", nil, drives); err != nil {
		t.Fatal(err)
	}
	if !drives["share"].Suspend {
		t.Error("a bound drive across the barrier stays open")
	}
}

// The agent drops a source's cached credential when it takes the data files
// (spec §8.6). A source already out of them can have been cached again since,
// so barring it sends them once more, though they read the same.
func TestBarringASourceAlreadyInErrorSendsTheDataFilesAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id, agent, r := f.running(t, generous)
	var research, trading string
	if err := f.pool.QueryRow(ctx, `WITH g AS (INSERT INTO groups (name) VALUES ('Research'), ('Trading') RETURNING id, name)
		SELECT (SELECT id::text FROM g WHERE name = 'Research'), (SELECT id::text FROM g WHERE name = 'Trading')`).Scan(&research, &trading); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, s.side, s.g FROM b, (VALUES ('a', $1::uuid), ('b', $2::uuid)) s(side, g)`, research, trading); err != nil {
		t.Fatal(err)
	}
	allowed := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} }
	catalog, access := datasources.NewCatalog(f.pool, allowed), datasources.NewAccess(f.pool)
	src, err := catalog.Create(ctx, "warehouse", datasources.Draft{Name: "Warehouse", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{f.owner}, BarrierSide: research, Config: datasources.Config{Host: "gone.firm.example", Database: "w"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := access.Attach(ctx, id.String(), src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	on := true
	r.Data = &datasources.Delivery{Allowed: allowed,
		Resolve: func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("no such host") },
		Checker: &datasources.Checker{Catalog: catalog, Access: access, Fields: dataRules{&on}, Decode: func(string, any) error { return nil }}}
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
	if _, err := f.pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, f.owner); err != nil {
		t.Fatal(err)
	}
	pass(2)
	pass(2)
}

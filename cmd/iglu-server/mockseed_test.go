package main

import (
	"context"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/metering"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

func TestTheMockOrganisationIsSeededOnceAndGrantsWhatSection30Says(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := groups.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := policies.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := seedMockOrganisation(ctx, pool, keys); err != nil {
			t.Fatal(err)
		}
	}
	all, err := groups.New(pool).List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := map[string]string{}
	for _, g := range all {
		if id[g.Name] != "" {
			t.Fatalf("%s seeded twice", g.Name)
		}
		id[g.Name] = g.ID
	}
	ents := entitlements.NewService(pool, settings.New(pool))
	for _, c := range []struct{ group, key, want string }{
		{"Developers", "igloos.cores", "8"},
		{"Developers", "igloos.max_running_igloos", "2"},
		{"Analysts", "igloos.allowed_templates", `["base"]`},
		{"Contractors", "features.file_download", `"off"`},
		{"Contractors", "audit.command_audit", `"commands"`},
		{"Developers", "secrets.personal", "true"},
	} {
		got, err := ents.ForGroup(ctx, id[c.group])
		if err != nil {
			t.Fatal(err)
		}
		if v := string(got[c.key].Value); v != c.want {
			t.Errorf("%s %s = %s, want %s", c.group, c.key, v, c.want)
		}
	}
	// Problem reports become incidents in the simulated ServiceNow (spec §30).
	tickets := ticketing.New(pool, "", nil)
	if connections, err := tickets.Connections(ctx); err != nil || len(connections) != 2 {
		t.Errorf("ticketing connections %+v: %v", connections, err)
	}
	if m, err := tickets.Mapping(ctx, ticketing.ProblemReport); err != nil || !m.CreateTicket || m.Connection != "servicenow" || m.Version != 1 {
		t.Errorf("problem reports become %+v: %v", m, err)
	}
	// Rates, a budget on each team and three months of usage, once (spec §30).
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	meter := metering.New(pool, config)
	budgets, err := meter.Budgets(ctx)
	if err != nil || len(budgets) != 6 {
		t.Fatalf("budgets = %d, %v; want 6", len(budgets), err)
	}
	waiting := 0
	for _, b := range budgets {
		if b.Waiting {
			waiting++
		}
	}
	if waiting != 1 {
		t.Errorf("%d budgets have a top-up to decide, want 1", waiting)
	}
	rows, err := meter.Report(ctx, metering.Filter{Reach: metering.Reach{Everywhere: true}, From: time.Now().AddDate(0, -3, 0), To: time.Now()}, "cost_centre")
	if err != nil || len(rows) != 3 || rows[0].Cost.Total <= 0 || rows[0].Currency != "GBP" {
		t.Errorf("usage by cost centre = %+v, %v; want three, priced in GBP", rows, err)
	}
	alice, err := mockPerson(ctx, pool, "alice")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := secrets.NewPersonal(pool, keys).List(ctx, alice)
	if err != nil || len(mine) != 1 || mine[0].Name != "OPENAI_API_KEY" {
		t.Fatalf("alice's personal secrets = %+v, %v; want OPENAI_API_KEY once", mine, err)
	}
	analysts, err := ents.ForGroup(ctx, id["Analysts"])
	if err != nil {
		t.Fatal(err)
	}
	rules, err := datasources.RulesOf(analysts["data.data_access"])
	if err != nil || len(rules) != 3 || rules[1].Source != "slug:trades-uat" || rules[2].RequiresApproval != "owner" {
		t.Errorf("Analysts' data rules = %+v, %v; want the research drive, trades UAT, and trades PROD on approval", rules, err)
	}
	// The data source catalogue of §30: eight sources, the PROD one restricted, plus the demo database of §29.3 and a service account share for virtual machines (§8.5).
	sources, err := datasources.NewCatalog(pool, nil).List(ctx)
	if err != nil || len(sources) != 10 {
		t.Fatalf("data sources = %d, %v; want 10", len(sources), err)
	}
	for _, s := range sources {
		if s.Slug == "trades-prod" && (s.Classification != "restricted" || s.Discoverable || s.AuthModes[0] != "user_password") {
			t.Errorf("trades-prod = %+v; want restricted, hidden, user_password", s)
		}
	}
	// Test connection passes for every seeded source (spec §30), signed in too.
	gctx, stop := context.WithCancel(ctx)
	defer stop()
	gateway, err := newMockGateway(gctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog := datasources.NewCatalog(pool, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")} })
	catalog.Gateway = gateway.use
	prober := catalog.Prober(nil)
	for _, s := range sources {
		results := prober.Test(ctx, s)
		if slices.Contains(s.AuthModes, "service") {
			results = append(results, prober.SignIn(ctx, s, datasources.Issue{Username: "u", Password: "p", Token: "t"}))
		}
		for _, r := range results {
			if !r.OK && !r.Skipped {
				t.Errorf("%s %s: %s", s.Slug, r.Check, r.Detail)
			}
		}
	}
	if _, err := mockResolve(ctx, datasources.DemoSource); err != nil {
		t.Errorf("the demo database does not resolve: %v", err)
	}
	var barrier, crossing string
	if err := pool.QueryRow(ctx, `SELECT b.name, c.status FROM barriers b JOIN barrier_crossings c ON c.barrier_id = b.id`).Scan(&barrier, &crossing); err != nil ||
		barrier != "Research and Trading" || crossing != "approved" {
		t.Errorf("mock barrier = %q with a %q crossing, %v", barrier, crossing, err)
	}
	var pooled string
	if err := pool.QueryRow(ctx, `SELECT string_agg(g.name || ':' || q.running_cores, ',' ORDER BY g.name) FROM group_quotas q JOIN groups g ON g.id = q.group_id`).Scan(&pooled); err != nil ||
		pooled != "Developers:16,Technology:40" {
		t.Errorf("mock quotas = %q, %v", pooled, err)
	}
}

package main

import (
	"context"
	"net/netip"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// dataRules gives everyone the same data access rules.
type dataRules string

func (h dataRules) For(context.Context, string) (map[string]entitlements.Field, error) {
	return map[string]entitlements.Field{"data.data_access": {Steps: []entitlements.Step{
		{Layer: entitlements.LayerGrant, Policy: "Data", Value: []byte(h)}}}}, nil
}

// The hosted sites read their data cap from the data rules (spec §8.3, §24.3).
func TestSitesAreCappedByTheDataRules(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var owner, id string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Olga') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, settings_json) VALUES ($1, 'risk', '{"network.network_mode": "open"}') RETURNING id::text`, owner).Scan(&id); err != nil {
		t.Fatal(err)
	}
	catalog := datasources.NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := catalog.Create(ctx, "trades", datasources.Draft{Name: "Trades", Type: "postgres", Environment: "uat", Classification: "confidential",
		Owners: []string{owner}, Config: datasources.Config{Host: "trades.db.firm.example", Database: "t"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	// One rule caps sites at private; another, for igloos with an open
	// network, does not. Which holds depends on the settings the hook hands on.
	check := &datasources.Checker{Catalog: catalog, Access: datasources.NewAccess(pool), Decode: func(string, any) error { return nil },
		Fields: dataRules(`[{"source":"slug:trades","mode":"read","auth_mode":"user_password","conditions":{"network_modes":["open"]}},
			{"source":"slug:trades","mode":"read","auth_mode":"user_password","conditions":{"max_site_exposure":"private"}}]`)}
	if _, err := check.Access.Attach(ctx, id, src, datasources.Use{Mode: "read", AuthMode: "user_password"}); err != nil {
		t.Fatal(err)
	}
	var iglooID pgtype.UUID
	if err := iglooID.Scan(id); err != nil {
		t.Fatal(err)
	}
	ig, err := store.New(pool).IglooByID(ctx, iglooID)
	if err != nil {
		t.Fatal(err)
	}
	sites := newSites(pool, nil, nil, nil, nil, nil, check)
	if got, source, err := sites.DataCap(ctx, ig); err != nil || got != "" {
		t.Errorf("open network: cap = %q by %q, %v; want none", got, source, err)
	}
	ig.SettingsJson = []byte(`{"network.network_mode": "allowlist"}`)
	if got, source, err := sites.DataCap(ctx, ig); err != nil || got != "private" || source != "trades" {
		t.Errorf("allowlist: cap = %q by %q, %v; want private by trades", got, source, err)
	}
}

// Spec §24.4: a new or changed site is live at once, not at the next minute's pass.
func TestASiteChangeWakesTheReconciler(t *testing.T) {
	sites := hosting.New(nil, nil)
	woken := 0
	followSites(sites, func() { woken++ })
	if sites.Changed == nil {
		t.Fatal("site changes are not heard")
	}
	sites.Changed()
	if woken != 1 {
		t.Errorf("woken %d times", woken)
	}
}

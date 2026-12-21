package datasources

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestSourcesAreKeptCheckedAndVersioned(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var owner, gone string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Olga Owen', 'olga@firm.example') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name, email, status, suspended_reason, suspended_at) VALUES ('Gil Gone', 'gil@firm.example', 'suspended', 'manual', now()) RETURNING id::text`).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	c := NewCatalog(pool, func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("10.30.0.0/16")} })
	trades := Draft{Name: " Trades UAT ", Type: "mssql", Environment: "uat", Classification: "confidential", Owners: []string{owner},
		Config: Config{Host: "10.30.1.9", Database: "Trades"}, AuthModes: []string{"service", "entra_token"},
		Secrets: SecretRefs{Read: "trades-uat-ro", ReadWrite: "trades-uat-rw"}, Tags: []string{"Market-Data"}, Enabled: true}

	s, err := c.Create(ctx, "trades-uat", trades)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Trades UAT" || !s.Discoverable || s.Config.Port != 1433 || s.Config.Encrypt != "Strict" || s.Tags[0] != "market-data" ||
		len(s.Targets) != 1 || s.Targets[0].Host != "10.30.1.9" || s.Version != 1 {
		t.Errorf("created %+v", s)
	}
	_, err = c.Create(ctx, "trades-uat", trades)
	problem(t, err, "slug_taken", "slug")

	// A restricted source is not discoverable unless someone says so (§8.1).
	hr := trades
	hr.Name, hr.Classification, hr.Config = "HR", "restricted", Config{Host: "10.30.2.2", Database: "HR"}
	if s, err := c.Create(ctx, "hr", hr); err != nil || s.Discoverable {
		t.Errorf("restricted: %+v, %v", s, err)
	}

	refusals := []struct {
		field string
		edit  func(*Draft)
	}{
		{"owners", func(d *Draft) { d.Owners = nil }},
		{"owners", func(d *Draft) { d.Owners = []string{gone} }},
		{"config", func(d *Draft) { d.Config.Host = "10.99.0.1" }}, // outside DATA_ALLOWED_CIDRS
		{"auth_modes", func(d *Draft) { d.AuthModes = []string{"anonymous"} }},
		{"secrets", func(d *Draft) { d.Secrets = SecretRefs{} }},
		{"tags", func(d *Draft) { d.Tags = []string{"a b"} }},
	}
	for _, r := range refusals {
		d := trades
		d.Name = "Other"
		r.edit(&d)
		_, err := c.Create(ctx, "other", d)
		problem(t, err, "invalid", r.field)
	}

	trades.Description = "Daily trades"
	changed, err := c.Change(ctx, "trades-uat", 1, trades)
	if err != nil || changed.Version != 2 || changed.Description != "Daily trades" {
		t.Fatalf("change: %+v, %v", changed, err)
	}
	_, err = c.Change(ctx, "trades-uat", 1, trades)
	problem(t, err, "conflict", "")
	trades.Type = "postgres"
	_, err = c.Change(ctx, "trades-uat", 2, trades)
	problem(t, err, "invalid", "type")

	if err := c.Delete(ctx, "trades-uat"); err != nil {
		t.Fatal(err)
	}
	_, err = c.Get(ctx, "trades-uat")
	problem(t, err, "not_found", "")
}

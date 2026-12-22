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

	lost := trades
	lost.Config.CABundle = "no-such-ca"
	var refusal *Problem
	if _, err := c.Create(ctx, "lost-ca", lost); !errors.As(err, &refusal) || refusal.Code != "invalid" {
		t.Errorf("a CA bundle that does not exist: %v", err)
	}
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

// A source someone can still reach is disabled, not deleted: deleting it would
// take its requests, grants and attachments with it (spec §8).
func TestDeleteRefusesASourceInUse(t *testing.T) {
	ctx := context.Background()
	pool, person := accessDB(t)
	olga, rita := person("olga", ""), person("rita", "")
	c := NewCatalog(pool, func() []netip.Prefix { return nil })
	src, err := c.Create(ctx, "legacy", Draft{Name: "Legacy", Type: "postgres", Environment: "uat", Classification: "internal",
		Owners: []string{olga}, Config: Config{Host: "legacy.db.firm.example", Database: "l"}, AuthModes: []string{"user_password"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name) VALUES ($1, 'box') RETURNING id::text`, rita).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	for what, insert := range map[string]string{
		"a pending request": `INSERT INTO data_access_requests (user_id, source_id, mode, auth_mode, justification, days, approval, rule_ref) VALUES ($1, $2, 'read', 'user_password', 'x', 1, 'owner', '{}')`,
		"a live grant":      `INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, expires_at) VALUES ($1, $2, 'read', 'user_password', now() + interval '1 day')`,
		"an attachment":     `INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT id, $2, 'read', 'user_password' FROM igloos WHERE owner_id = $1`,
	} {
		if _, err := pool.Exec(ctx, insert, rita, src.ID); err != nil {
			t.Fatal(what, err)
		}
		var p *Problem
		if err := c.Delete(ctx, "legacy"); !errors.As(err, &p) || p.Code != "in_use" {
			t.Fatalf("%s: delete = %v, want in_use", what, err)
		}
		if _, err := pool.Exec(ctx, `DELETE FROM data_attachments; DELETE FROM data_access_requests`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE data_access_grants SET revoked_at = now()`); err != nil {
			t.Fatal(err)
		}
	}
	// A revoked grant holds nothing back.
	if err := c.Delete(ctx, "legacy"); err != nil {
		t.Fatal(err)
	}
}

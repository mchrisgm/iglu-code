package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func catalogDB(t *testing.T) (*Catalog, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return NewCatalog(pool), pool
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestTheCatalogueKeepsNamesNeverValues(t *testing.T) {
	c, pool := catalogDB(t)
	ctx := context.Background()
	var owner string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name, email) VALUES ('Frank Foster', 'frank@firm.example') RETURNING id::text`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	draft := Draft{Name: " Market data key ", Description: "For the vendor feed", VaultName: "market-data-key", EnvVar: "MARKET_DATA_KEY",
		Owner: owner, Classification: "restricted"}
	got, err := c.Create(ctx, "market-data", draft)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Market data key" || got.OwnerName != "Frank Foster" || got.Version != 1 || got.Classification != "restricted" {
		t.Errorf("created %+v", got)
	}
	_, err = c.Create(ctx, "market-data", draft)
	problem(t, err, "id_taken", "id")
	_, err = c.Create(ctx, "other", Draft{Name: "market DATA key", VaultName: "x", EnvVar: "X_KEY"})
	problem(t, err, "name_taken", "name")
	_, err = c.Create(ctx, "other", Draft{Name: "Other", VaultName: "x", EnvVar: "MARKET_DATA_KEY"})
	problem(t, err, "env_var_taken", "env_var")

	for what, tc := range map[string]struct {
		d     Draft
		field string
	}{
		"no name":            {Draft{VaultName: "x", EnvVar: "A_B"}, "name"},
		"a vault name":       {Draft{Name: "A", VaultName: "has space", EnvVar: "A_B"}, "keyvault_secret_name"},
		"a lower-case var":   {Draft{Name: "A", VaultName: "x", EnvVar: "api_key"}, "env_var"},
		"a reserved var":     {Draft{Name: "A", VaultName: "x", EnvVar: "PATH"}, "env_var"},
		"a reserved prefix":  {Draft{Name: "A", VaultName: "x", EnvVar: "LD_PRELOAD"}, "env_var"},
		"Iglu's own":         {Draft{Name: "A", VaultName: "x", EnvVar: "IGLU_TOKEN"}, "env_var"},
		"a classification":   {Draft{Name: "A", VaultName: "x", EnvVar: "A_B", Classification: "secret"}, "classification"},
		"an unknown owner":   {Draft{Name: "A", VaultName: "x", EnvVar: "A_B", Owner: "00000000-0000-0000-0000-000000000001"}, "owner"},
		"an owner not an id": {Draft{Name: "A", VaultName: "x", EnvVar: "A_B", Owner: "frank"}, "owner"},
		"long notes":         {Draft{Name: "A", VaultName: "x", EnvVar: "A_B", Description: strings.Repeat("a", 2001)}, "description"},
	} {
		_, err := c.Create(ctx, "bad", tc.d)
		if err == nil {
			t.Errorf("%s was accepted", what)
			continue
		}
		problem(t, err, "invalid", tc.field)
	}
	_, err = c.Create(ctx, "Bad_ID", Draft{Name: "B", VaultName: "x", EnvVar: "B_C"})
	problem(t, err, "invalid", "id")

	// Changed at the version read; a stale version is refused.
	draft.Classification = ""
	changed, err := c.Change(ctx, "market-data", 1, draft)
	if err != nil || changed.Version != 2 || changed.Classification != "confidential" {
		t.Errorf("changed %+v, %v", changed, err)
	}
	_, err = c.Change(ctx, "market-data", 1, draft)
	problem(t, err, "conflict", "")
	_, err = c.Change(ctx, "gone", 1, draft)
	problem(t, err, "not_found", "")

	list, err := c.List(ctx)
	if err != nil || len(list) != 1 {
		t.Errorf("list %v, %v", list, err)
	}
	if err := c.Delete(ctx, "market-data"); err != nil {
		t.Fatal(err)
	}
	problem(t, c.Delete(ctx, "market-data"), "not_found", "")
}

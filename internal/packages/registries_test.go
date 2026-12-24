package packages

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func registriesDB(t *testing.T) (*Registries, *pgxpool.Pool) {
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
	return NewRegistries(pool), pool
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestRegistriesAreKeptAndChecked(t *testing.T) {
	r, _ := registriesDB(t)
	ctx := context.Background()
	pypi := RegistryDraft{Name: "Internal PyPI", Ecosystem: "pip", URL: " https://nexus.firm.example/repository/pypi/simple/ ",
		Auth: "basic", SecretName: "nexus-pypi", Notes: "Proxies pypi.org", Enabled: true}

	got, err := r.Create(ctx, "nexus-pypi", pypi)
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://nexus.firm.example/repository/pypi/simple/" || got.Host != "nexus.firm.example" || !got.Enabled || got.Version != 1 {
		t.Errorf("created %+v", got)
	}
	_, err = r.Create(ctx, "nexus-pypi", pypi)
	problem(t, err, "id_taken", "id")
	_, err = r.Create(ctx, "other", pypi)
	problem(t, err, "name_taken", "name")

	bad := map[string]RegistryDraft{
		"ecosystem": {Name: "X", Ecosystem: "pear", URL: "https://x.example/"},
		"url":       {Name: "X", Ecosystem: "npm", URL: "ftp://x.example/"},
		"auth":      {Name: "X", Ecosystem: "npm", URL: "https://x.example/", Auth: "kerberos"},
	}
	for field, d := range bad {
		_, err := r.Create(ctx, "xx", d)
		problem(t, err, "invalid", field)
	}
	// Credentials live in the secrets store, never in the address.
	_, err = r.Create(ctx, "xx", RegistryDraft{Name: "X", Ecosystem: "npm", URL: "https://me:pw@x.example/"}) //nolint:gosec // G101: a fake credential, which the test checks is refused
	problem(t, err, "invalid", "url")
	// Plain http only for a host the admin marked trusted.
	_, err = r.Create(ctx, "xx", RegistryDraft{Name: "X", Ecosystem: "npm", URL: "http://x.example/"})
	problem(t, err, "invalid", "url")
	if _, err := r.Create(ctx, "xx", RegistryDraft{Name: "X", Ecosystem: "npm", URL: "http://x.example:8081/", TrustedHost: true}); err != nil {
		t.Errorf("a trusted http registry: %v", err)
	}
	// Authentication needs the Key Vault secret's name, and a valid one.
	_, err = r.Create(ctx, "yy", RegistryDraft{Name: "Y", Ecosystem: "npm", URL: "https://y.example/", Auth: "bearer"})
	problem(t, err, "invalid", "secret_name")
	_, err = r.Create(ctx, "yy", RegistryDraft{Name: "Y", Ecosystem: "npm", URL: "https://y.example/", Auth: "bearer", SecretName: "no_underscores"})
	problem(t, err, "invalid", "secret_name")

	pypi.Enabled = false
	pypi.Auth = "none"
	changed, err := r.Change(ctx, "nexus-pypi", 1, pypi)
	if err != nil || changed.Enabled || changed.SecretName != "" || changed.Version != 2 {
		t.Fatalf("changed %+v, %v", changed, err)
	}
	_, err = r.Change(ctx, "nexus-pypi", 1, pypi)
	problem(t, err, "conflict", "")

	all, err := r.List(ctx)
	if err != nil || len(all) != 2 || all[0].ID != "nexus-pypi" {
		t.Errorf("List = %+v, %v", all, err)
	}
	if err := r.Delete(ctx, "xx"); err != nil {
		t.Fatal(err)
	}
	_, err = r.Get(ctx, "xx")
	problem(t, err, "not_found", "")
}

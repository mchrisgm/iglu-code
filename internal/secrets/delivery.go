package secrets

import (
	"context"
	"errors"
	"path"
)

// Fetched is one catalogue secret read for an igloo: its value, or why
// there is none.
type Fetched struct {
	Secret Secret
	Value  string
	Err    error
}

// Delivery reads the catalogue secrets an igloo should have (spec §12.10).
type Delivery struct {
	Catalog *Catalog
	// Vault is nil when no secrets store is configured; any secret then fails.
	Vault Vault
}

// ErrNoVault means a secret was asked for and no store is configured.
var ErrNoVault = errors.New("secrets: no secrets store is configured (AZURE_KEYVAULT_URL or IGLU_VAULT_ADDR)")

// Allowed returns every catalogue entry whose id matches one of chosen (the
// igloo's secrets.secret_names) and one of entitled (the owner's), so a
// choice beyond the entitlement, or left after the entitlement went, gets
// nothing. Patterns are path.Match globs on the catalogue id.
func (d *Delivery) Allowed(ctx context.Context, chosen, entitled []string) ([]Secret, error) {
	if len(chosen) == 0 || len(entitled) == 0 {
		return nil, nil
	}
	all, err := d.Catalog.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []Secret
	for _, s := range all {
		if Matches(chosen, s.ID) && Matches(entitled, s.ID) {
			out = append(out, s)
		}
	}
	return out, nil
}

// Fetch reads the value of every secret Allowed returns.
func (d *Delivery) Fetch(ctx context.Context, chosen, entitled []string) ([]Fetched, error) {
	allowed, err := d.Allowed(ctx, chosen, entitled)
	if err != nil {
		return nil, err
	}
	return d.Read(ctx, allowed), nil
}

// Read reads each secret's value from the vault.
func (d *Delivery) Read(ctx context.Context, list []Secret) []Fetched {
	out := make([]Fetched, 0, len(list))
	for _, s := range list {
		f := Fetched{Secret: s, Err: ErrNoVault}
		if d.Vault != nil {
			f.Value, f.Err = d.Vault.Secret(ctx, s.VaultName)
		}
		out = append(out, f)
	}
	return out
}

// Matches reports whether id matches one of patterns. A malformed pattern
// matches nothing.
func Matches(patterns []string, id string) bool {
	for _, p := range patterns {
		if ok, err := path.Match(p, id); ok && err == nil {
			return true
		}
	}
	return false
}

// Package packages keeps the package registries and registry profiles IT
// defines (spec §9) and turns them into what igloos and the egress proxy use.
package packages

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Ecosystems are the package managers Iglu writes configuration for (§9.1).
var Ecosystems = []string{"pip", "npm", "apt", "conda", "maven", "gradle", "nuget", "go", "cargo", "cran", "openvsx"}

// AuthTypes are how a registry wants its credentials.
var AuthTypes = []string{"none", "basic", "bearer", "netrc"}

// Registry is one package source.
type Registry struct {
	ID, Name, Ecosystem, URL string
	Host                     string // the URL's host, for the egress allowlist
	Auth, SecretName, Notes  string
	CABundle                 string // the id of the CA bundle igloos trust for it, or empty
	TrustedHost, Public      bool
	Enabled                  bool
	Version                  int
	UpdatedAt                time.Time
}

// RegistryDraft is a registry as someone wants it to be.
type RegistryDraft struct {
	Name, Ecosystem, URL    string
	Auth, SecretName, Notes string
	CABundle                string
	TrustedHost, Public     bool
	Enabled                 bool
}

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "packages: " + p.Code + ": " + p.Message }

var (
	errRegistryNotFound = &Problem{Code: "not_found", Message: "There is no package registry with that id."}
	slug                = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
	// secretName is what Azure Key Vault accepts as a secret's name.
	secretName = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
)

// Registries reads and changes the registry catalogue.
type Registries struct{ pool *store.DB }

// NewRegistries returns Registries on pool.
func NewRegistries(pool *pgxpool.Pool) *Registries { return &Registries{pool: store.Route(pool)} }

// List returns every registry by name.
func (r *Registries) List(ctx context.Context) ([]Registry, error) {
	rows, err := store.New(r.pool).PackageRegistries(ctx)
	if err != nil {
		return nil, fmt.Errorf("packages: registries: %w", err)
	}
	out := make([]Registry, len(rows))
	for i, row := range rows {
		out[i] = registryOf(row)
	}
	return out, nil
}

// Get returns one registry.
func (r *Registries) Get(ctx context.Context, id string) (Registry, error) {
	row, err := store.New(r.pool).PackageRegistry(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Registry{}, errRegistryNotFound
	}
	if err != nil {
		return Registry{}, fmt.Errorf("packages: registry: %w", err)
	}
	return registryOf(row), nil
}

// Create stores a new registry under id.
func (r *Registries) Create(ctx context.Context, id string, d RegistryDraft) (Registry, error) {
	if !slug.MatchString(id) {
		return Registry{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as nexus-pypi.")
	}
	p, err := checkRegistry(d)
	if err != nil {
		return Registry{}, err
	}
	p.ID = id
	if _, err := store.New(r.pool).InsertPackageRegistry(ctx, p); err != nil {
		return Registry{}, registryWriteError(err, id, p.Name)
	}
	return r.Get(ctx, id)
}

// Change replaces a registry with d, at the version the caller read.
func (r *Registries) Change(ctx context.Context, id string, version int, d RegistryDraft) (Registry, error) {
	if _, err := r.Get(ctx, id); err != nil {
		return Registry{}, err
	}
	p, err := checkRegistry(d)
	if err != nil {
		return Registry{}, err
	}
	_, err = store.New(r.pool).UpdatePackageRegistry(ctx, store.UpdatePackageRegistryParams{ID: id, Name: p.Name, Ecosystem: p.Ecosystem,
		Url: p.Url, AuthType: p.AuthType, AuthSecretName: p.AuthSecretName, CaBundleName: p.CaBundleName, TrustedHost: p.TrustedHost,
		IsPublicUpstream: p.IsPublicUpstream, Notes: p.Notes, Enabled: p.Enabled,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Registry{}, &Problem{Code: "conflict", Message: "Someone else changed this registry. Reload it and make your change again."}
	}
	if err != nil {
		return Registry{}, registryWriteError(err, id, p.Name)
	}
	return r.Get(ctx, id)
}

// Delete removes a registry no profile uses.
func (r *Registries) Delete(ctx context.Context, id string) error {
	reg, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	n, err := store.New(r.pool).DeletePackageRegistry(ctx, id)
	if err != nil {
		return fmt.Errorf("packages: delete registry: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: fmt.Sprintf("%s is used by registry profiles. Take it out of them first.", reg.Name)}
	}
	return nil
}

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

// checkRegistry trims d and checks every field, in the order a form shows them.
func checkRegistry(d RegistryDraft) (store.InsertPackageRegistryParams, error) {
	p := store.InsertPackageRegistryParams{Name: strings.TrimSpace(d.Name), Ecosystem: d.Ecosystem, Url: strings.TrimSpace(d.URL),
		AuthType: d.Auth, AuthSecretName: strings.TrimSpace(d.SecretName), TrustedHost: d.TrustedHost,
		IsPublicUpstream: d.Public, Notes: strings.TrimSpace(d.Notes), Enabled: d.Enabled}
	if bundle := strings.TrimSpace(d.CABundle); bundle != "" {
		p.CaBundleName = pgtype.Text{String: bundle, Valid: true}
	}
	if p.AuthType == "" {
		p.AuthType = "none"
	}
	if p.Name == "" || len(p.Name) > 100 {
		return p, invalid("name", "Give the registry a name of up to 100 characters.")
	}
	if !slices.Contains(Ecosystems, p.Ecosystem) {
		return p, invalid("ecosystem", "Choose the package manager the registry serves.")
	}
	if msg := checkURL(p.Url, p.TrustedHost); msg != "" {
		return p, invalid("url", msg)
	}
	if !slices.Contains(AuthTypes, p.AuthType) {
		return p, invalid("auth", "Choose none, basic, bearer or netrc.")
	}
	if p.AuthType == "none" {
		p.AuthSecretName = ""
	} else if !secretName.MatchString(p.AuthSecretName) {
		return p, invalid("secret_name", "Give the name of the secret in the secrets store that holds the credentials: letters, digits and dashes.")
	}
	if len(p.Notes) > 2000 {
		return p, invalid("notes", "Keep the notes to 2,000 characters.")
	}
	return p, nil
}

// checkURL says what is wrong with a registry address, or nothing.
func checkURL(raw string, trusted bool) string {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || u.Hostname() == "" || len(raw) > 2000:
		return "Give the registry's full address, such as https://nexus.firm.example/repository/pypi/simple/."
	case u.User != nil:
		return "Leave credentials out of the address: name the secret in the secrets store that holds them instead."
	case u.Scheme == "http" && !trusted:
		return "Use https, or mark the host as trusted to allow plain http."
	case u.Scheme != "https" && u.Scheme != "http":
		return "The address must start with https://."
	case u.RawQuery != "" || u.Fragment != "":
		return "Leave the query and fragment out of the address."
	}
	return ""
}

func registryWriteError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return invalid("ca_bundle", "There is no CA bundle with that id. Choose one from the list.")
	}
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "package_registries_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a registry with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a registry named %q.", name), Field: "name"}
	}
	return fmt.Errorf("packages: write registry: %w", err)
}

func registryOf(row store.PackageRegistry) Registry {
	out := Registry{ID: row.ID, Name: row.Name, Ecosystem: row.Ecosystem, URL: row.Url, Auth: row.AuthType,
		SecretName: row.AuthSecretName, CABundle: row.CaBundleName.String, Notes: row.Notes, TrustedHost: row.TrustedHost, Public: row.IsPublicUpstream,
		Enabled: row.Enabled, Version: int(row.Version), UpdatedAt: row.UpdatedAt.Time}
	if u, err := url.Parse(row.Url); err == nil {
		out.Host = strings.ToLower(u.Hostname())
	}
	return out
}

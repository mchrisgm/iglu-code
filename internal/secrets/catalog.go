// Package secrets is the secrets catalogue (spec §12.10): the store's
// secrets Iglu may hand to igloos, each under an environment variable. Iglu
// keeps the vault secret's name only; values are fetched at delivery and
// never stored.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Problem is a refusal the caller can show as it is.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "secrets: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

// Secret is one catalogue entry.
type Secret struct {
	ID, Name, Description, VaultName, EnvVar string
	// Owner is the user id of the person answerable for the secret, if any.
	Owner, OwnerName, Classification string
	Version                          int
	UpdatedAt                        time.Time
}

// Draft is an entry as someone wants it to be. An empty classification
// means confidential.
type Draft struct {
	Name, Description, VaultName, EnvVar, Owner, Classification string
}

// Classifications are the data sources' scale (§8.1).
var Classifications = []string{"public", "internal", "confidential", "restricted"}

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no secret with that id in the catalogue."}
	slug        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
	vaultName   = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	// reserved are variables a login shell, the loader, the proxy or the
	// package files already set: a secret under one would break the igloo.
	reserved = []string{"HOME", "PATH", "USER", "LOGNAME", "SHELL", "PWD", "OLDPWD", "TERM", "LANG", "TZ", "TMPDIR", "HOSTNAME",
		"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE", "REQUESTS_CA_BUNDLE", "PIP_CERT", "CURL_CA_BUNDLE",
		"NODE_EXTRA_CA_CERTS", "CARGO_HTTP_CAINFO", "NPM_CONFIG_GLOBALCONFIG", "EXTENSIONS_GALLERY",
		"GOPROXY", "GOSUMDB", "GONOSUMDB", "GOPRIVATE", "GONOPROXY", "GOFLAGS"}
	reservedPrefixes = []string{"LD_", "IGLU_", "BASH_", "XDG_"}
)

// Catalog reads and changes the secrets catalogue.
type Catalog struct{ db *store.DB }

// NewCatalog returns a Catalog on pool.
func NewCatalog(pool *pgxpool.Pool) *Catalog { return &Catalog{db: store.Route(pool)} }

// List returns every entry by name.
func (c *Catalog) List(ctx context.Context) ([]Secret, error) {
	rows, err := store.New(c.db).CatalogSecrets(ctx)
	if err != nil {
		return nil, fmt.Errorf("secrets: catalogue: %w", err)
	}
	out := make([]Secret, len(rows))
	for i, r := range rows {
		out[i] = Secret{ID: r.ID, Name: r.Name, Description: r.Description, VaultName: r.KeyvaultSecretName, EnvVar: r.EnvVarName,
			Owner: uuidText(r.OwnerUserID), OwnerName: r.OwnerName, Classification: r.Classification, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
	}
	return out, nil
}

// Get returns one entry.
func (c *Catalog) Get(ctx context.Context, id string) (Secret, error) {
	r, err := store.New(c.db).CatalogSecret(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Secret{}, errNotFound
	}
	if err != nil {
		return Secret{}, fmt.Errorf("secrets: catalogue entry: %w", err)
	}
	return Secret{ID: r.ID, Name: r.Name, Description: r.Description, VaultName: r.KeyvaultSecretName, EnvVar: r.EnvVarName,
		Owner: uuidText(r.OwnerUserID), OwnerName: r.OwnerName, Classification: r.Classification, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}, nil
}

// Create adds an entry under id.
func (c *Catalog) Create(ctx context.Context, id string, d Draft) (Secret, error) {
	if !slug.MatchString(id) {
		return Secret{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as market-data-key.")
	}
	p, err := check(d)
	if err != nil {
		return Secret{}, err
	}
	if _, err := store.New(c.db).InsertCatalogSecret(ctx, store.InsertCatalogSecretParams{ID: id, Name: p.Name, Description: p.Description,
		KeyvaultSecretName: p.KeyvaultSecretName, EnvVarName: p.EnvVarName, OwnerUserID: p.OwnerUserID, Classification: p.Classification}); err != nil {
		return Secret{}, writeError(err, id, p.Name, p.EnvVarName)
	}
	return c.Get(ctx, id)
}

// Change replaces an entry with d, at the version the caller read.
func (c *Catalog) Change(ctx context.Context, id string, version int, d Draft) (Secret, error) {
	if _, err := c.Get(ctx, id); err != nil {
		return Secret{}, err
	}
	p, err := check(d)
	if err != nil {
		return Secret{}, err
	}
	_, err = store.New(c.db).UpdateCatalogSecret(ctx, store.UpdateCatalogSecretParams{ID: id, Name: p.Name, Description: p.Description,
		KeyvaultSecretName: p.KeyvaultSecretName, EnvVarName: p.EnvVarName, OwnerUserID: p.OwnerUserID, Classification: p.Classification,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Secret{}, &Problem{Code: "conflict", Message: "Someone else changed this secret. Reload it and make your change again."}
	}
	if err != nil {
		return Secret{}, writeError(err, id, p.Name, p.EnvVarName)
	}
	return c.Get(ctx, id)
}

// Delete removes an entry. Policies name secrets by name or glob, so a name
// left in a policy simply matches nothing.
func (c *Catalog) Delete(ctx context.Context, id string) error {
	n, err := store.New(c.db).DeleteCatalogSecret(ctx, id)
	if err != nil {
		return fmt.Errorf("secrets: delete: %w", err)
	}
	if n == 0 {
		return errNotFound
	}
	return nil
}

// check trims d and checks every field, in the order a form shows them.
func check(d Draft) (store.InsertCatalogSecretParams, error) {
	p := store.InsertCatalogSecretParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description),
		KeyvaultSecretName: strings.TrimSpace(d.VaultName), EnvVarName: strings.TrimSpace(d.EnvVar), Classification: d.Classification}
	if p.Classification == "" {
		p.Classification = "confidential"
	}
	switch {
	case p.Name == "" || len(p.Name) > 100:
		return p, invalid("name", "Give the secret a name of up to 100 characters.")
	case len(p.Description) > 2000:
		return p, invalid("description", "Keep the description to 2,000 characters.")
	case !vaultName.MatchString(p.KeyvaultSecretName):
		return p, invalid("keyvault_secret_name", "A secret's name in the secrets store is 1 to 127 letters, digits and dashes.")
	case !agentapi.SecretName.MatchString(p.EnvVarName):
		return p, invalid("env_var", "The variable is 2 to 64 capital letters, digits and underscores, starting with a letter, such as MARKET_DATA_KEY.")
	case reservedName(p.EnvVarName):
		return p, invalid("env_var", fmt.Sprintf("%s is set by the igloo itself. Choose another name.", p.EnvVarName))
	case !slices.Contains(Classifications, p.Classification):
		return p, invalid("classification", "The classification is public, internal, confidential or restricted.")
	}
	if d.Owner != "" {
		if err := p.OwnerUserID.Scan(d.Owner); err != nil {
			return p, invalid("owner", "The owner is not a person in Iglu.")
		}
	}
	return p, nil
}

// reservedName reports whether name is a variable the igloo sets itself.
func reservedName(name string) bool {
	return slices.Contains(reserved, name) || slices.ContainsFunc(reservedPrefixes, func(pre string) bool { return strings.HasPrefix(name, pre) })
}

func writeError(err error, id, name, env string) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("secrets: write: %w", err)
	}
	switch {
	case pg.Code == "23503":
		return invalid("owner", "The owner is not a person in Iglu.")
	case pg.Code == "23505" && pg.ConstraintName == "secrets_catalog_pkey":
		return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a secret with the id %q.", id), Field: "id"}
	case pg.Code == "23505" && pg.ConstraintName == "secrets_catalog_env_var":
		return &Problem{Code: "env_var_taken", Message: fmt.Sprintf("Another secret is already delivered as %s.", env), Field: "env_var"}
	case pg.Code == "23505":
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a secret named %q.", name), Field: "name"}
	}
	return fmt.Errorf("secrets: write: %w", err)
}

func uuidText(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return u.String()
}

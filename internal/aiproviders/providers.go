// Package aiproviders is the AI provider catalogue (spec §12.11): the AI
// assistants an igloo may reach, the domains and editor extensions each
// needs, and whether it goes through the firm's AI gateway.
package aiproviders

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Provider is one catalogue entry.
type Provider struct {
	ID, Name, Description string
	// EgressDomains are hosts or wildcards, with an optional port (443
	// otherwise), that selecting the provider opens.
	EgressDomains []string
	// ExtensionIDs are editor extensions (publisher.name, lower case) that
	// selecting the provider adds to the extension allowlist.
	ExtensionIDs []string
	ViaGateway   bool
	DataTermsURL string
	Enabled      bool
	Version      int
	UpdatedAt    time.Time
}

// Draft is a provider as someone wants it to be.
type Draft struct {
	Name, Description           string
	EgressDomains, ExtensionIDs []string
	ViaGateway, Enabled         bool
	DataTermsURL                string
}

// Problem is a refusal the caller can act on.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "aiproviders: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no AI provider with that id."}
	slug        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
	// extensionID is an Open VSX or marketplace id, publisher.name.
	extensionID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}\.[a-z0-9][a-z0-9-]{0,62}$`)
)

// Providers reads and changes the catalogue.
type Providers struct{ pool *store.DB }

// New returns Providers on pool.
func New(pool *pgxpool.Pool) *Providers { return &Providers{pool: store.Route(pool)} }

// List returns every provider by name.
func (p *Providers) List(ctx context.Context) ([]Provider, error) {
	rows, err := store.New(p.pool).AIProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("aiproviders: list: %w", err)
	}
	out := make([]Provider, len(rows))
	for i, r := range rows {
		out[i] = Of(r)
	}
	return out, nil
}

// Get returns one provider.
func (p *Providers) Get(ctx context.Context, id string) (Provider, error) {
	row, err := store.New(p.pool).AIProvider(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, errNotFound
	}
	if err != nil {
		return Provider{}, fmt.Errorf("aiproviders: get: %w", err)
	}
	return Of(row), nil
}

// Create stores a new provider under id.
func (p *Providers) Create(ctx context.Context, id string, d Draft) (Provider, error) {
	if !slug.MatchString(id) {
		return Provider{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as firm-gateway.")
	}
	if id == "new" || id == "usage" { // the admin pages' own addresses
		return Provider{}, invalid("id", "The id "+id+" is taken by the admin pages. Choose another.")
	}
	params, err := check(d)
	if err != nil {
		return Provider{}, err
	}
	params.ID = id
	if _, err := store.New(p.pool).InsertAIProvider(ctx, params); err != nil {
		return Provider{}, writeError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// Change replaces a provider with d, at the version the caller read.
func (p *Providers) Change(ctx context.Context, id string, version int, d Draft) (Provider, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return Provider{}, err
	}
	params, err := check(d)
	if err != nil {
		return Provider{}, err
	}
	_, err = store.New(p.pool).UpdateAIProvider(ctx, store.UpdateAIProviderParams{ID: id, Name: params.Name, Description: params.Description,
		EgressDomains: params.EgressDomains, ExtensionIds: params.ExtensionIds, ViaGateway: params.ViaGateway,
		DataTermsUrl: params.DataTermsUrl, Enabled: params.Enabled, Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, &Problem{Code: "conflict", Message: "Someone else changed this provider. Reload it and make your change again."}
	}
	if err != nil {
		return Provider{}, writeError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// check trims and normalises d and refuses what igloos could not use.
func check(d Draft) (store.InsertAIProviderParams, error) {
	params := store.InsertAIProviderParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description),
		ViaGateway: d.ViaGateway, Enabled: d.Enabled, DataTermsUrl: strings.TrimSpace(d.DataTermsURL),
		EgressDomains: []string{}, ExtensionIds: []string{}}
	if params.Name == "" || len(params.Name) > 100 {
		return params, invalid("name", "Give the provider a name of up to 100 characters.")
	}
	if len(params.Description) > 500 {
		return params, invalid("description", "Keep the description to 500 characters.")
	}
	for _, e := range d.EgressDomains {
		e = strings.ToLower(strings.TrimSpace(e))
		if !validEntry(e) {
			return params, invalid("egress_domains", fmt.Sprintf("%q is not a domain, such as api.example.com or *.example.com, with an optional :port.", e))
		}
		params.EgressDomains = appendNew(params.EgressDomains, e)
	}
	if len(params.EgressDomains) == 0 {
		return params, invalid("egress_domains", "Name at least one domain the provider is reached at.")
	}
	for _, x := range d.ExtensionIDs {
		x = strings.ToLower(strings.TrimSpace(x))
		if !extensionID.MatchString(x) {
			return params, invalid("extension_ids", fmt.Sprintf("%q is not an extension id, such as github.copilot.", x))
		}
		params.ExtensionIds = appendNew(params.ExtensionIds, x)
	}
	if params.DataTermsUrl != "" {
		u, err := url.Parse(params.DataTermsUrl)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(params.DataTermsUrl) > 500 {
			return params, invalid("data_terms_url", "The data terms link must be an https address of up to 500 characters.")
		}
	}
	return params, nil
}

// validEntry accepts a domain or a wildcard, with an optional port, as
// egress sets do.
func validEntry(e string) bool {
	if host, port, ok := strings.Cut(e, ":"); ok {
		n, err := strconv.Atoi(port)
		return err == nil && n > 0 && n < 65536 && registry.ValidDomain(host)
	}
	return registry.ValidDomain(e)
}

func appendNew(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func writeError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "ai_providers_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already an AI provider with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already an AI provider named %q.", name), Field: "name"}
	}
	return fmt.Errorf("aiproviders: write: %w", err)
}

// Of is a stored provider row as a Provider.
func Of(r store.AiProvider) Provider {
	return Provider{ID: r.ID, Name: r.Name, Description: r.Description, EgressDomains: r.EgressDomains, ExtensionIDs: r.ExtensionIds,
		ViaGateway: r.ViaGateway, DataTermsURL: r.DataTermsUrl, Enabled: r.Enabled, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}

// Acknowledged are the providers a person has ticked the AI usage policy
// for (spec §12.11).
func (p *Providers) Acknowledged(ctx context.Context, user string) ([]string, error) {
	var id pgtype.UUID
	if err := id.Scan(user); err != nil {
		return nil, fmt.Errorf("aiproviders: user %q: %w", user, err)
	}
	ids, err := store.New(p.pool).AIPolicyAcks(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("aiproviders: acknowledgements: %w", err)
	}
	return ids, nil
}

// Acknowledge records that a person ticked text for a provider; it reports
// whether this was the first time.
func (p *Providers) Acknowledge(ctx context.Context, user, provider, text string) (bool, error) {
	var id pgtype.UUID
	if err := id.Scan(user); err != nil {
		return false, fmt.Errorf("aiproviders: user %q: %w", user, err)
	}
	first, err := store.New(p.pool).AcknowledgeAIPolicy(ctx, store.AcknowledgeAIPolicyParams{UserID: id, ProviderID: provider, Text: text})
	if err != nil {
		return false, fmt.Errorf("aiproviders: acknowledge: %w", err)
	}
	return first, nil
}

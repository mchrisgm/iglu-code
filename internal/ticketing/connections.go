// Package ticketing carries Iglu's requests and problem reports into the
// firm's ticketing tool, ServiceNow or Jira, and decisions back (spec §13.5).
package ticketing

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// The ticketing tools.
const (
	ServiceNow = "servicenow"
	JiraCloud  = "jira_cloud"
	JiraDC     = "jira_dc" // Jira Data Center
)

// The ways Iglu signs in to one.
const (
	OAuth = "oauth" // client credentials
	Basic = "basic" // an account with a password or an API token
	Token = "token" // a personal access token (Jira Data Center)
)

// signIns are the ways each tool takes, checked in its documentation (D-716).
var signIns = map[string][]string{ServiceNow: {OAuth, Basic}, JiraCloud: {OAuth, Basic}, JiraDC: {Token, Basic}}

// Connection is one ticketing tool that Iglu reaches.
type Connection struct {
	ID, Name, Provider string
	// BaseURL is where people open the tool.
	BaseURL string
	Auth    string
	// Username is the client id (OAuth) or the account (Basic).
	Username string
	// CloudID is Jira Cloud's id of the site, needed with OAuth.
	CloudID string
	// SecretRef and WebhookSecretRef are names in the secrets store.
	SecretRef, WebhookSecretRef string
	// WebhookIPs are the addresses webhooks may come from.
	WebhookIPs []netip.Prefix
	Enabled    bool
	Version    int
	UpdatedAt  time.Time
}

// ConnectionDraft is a connection as an admin wants it.
type ConnectionDraft struct {
	Name, BaseURL, Auth, Username, CloudID, SecretRef, WebhookSecretRef string
	WebhookIPs                                                          []string
	Enabled                                                             bool
}

// Problem is a refusal the caller can act on.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "ticketing: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNoConnection = &Problem{Code: "not_found", Message: "There is no ticketing connection with that id."}
	slug            = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
	vaultName       = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
	cloudID         = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
)

// reserved are ids that the addresses beside a connection's use.
var reserved = []string{"mappings", "retry-queue", "new"}

// Connections lists every connection by name.
func (s *Service) Connections(ctx context.Context) ([]Connection, error) {
	rows, err := store.New(s.pool).TicketIntegrations(ctx)
	if err != nil {
		return nil, fmt.Errorf("ticketing: connections: %w", err)
	}
	out := make([]Connection, len(rows))
	for i, r := range rows {
		out[i] = connectionOf(r)
	}
	return out, nil
}

// Connection returns one.
func (s *Service) Connection(ctx context.Context, id string) (Connection, error) {
	r, err := store.New(s.pool).TicketIntegration(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Connection{}, errNoConnection
	}
	if err != nil {
		return Connection{}, fmt.Errorf("ticketing: connection: %w", err)
	}
	return connectionOf(r), nil
}

// CreateConnection stores a connection to provider under id.
func (s *Service) CreateConnection(ctx context.Context, id, provider string, d ConnectionDraft) (Connection, error) {
	if !slug.MatchString(id) {
		return Connection{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as servicenow.")
	}
	if slices.Contains(reserved, id) {
		return Connection{}, invalid("id", "The id "+id+" is taken by the admin pages. Choose another.")
	}
	if signIns[provider] == nil {
		return Connection{}, invalid("provider", "Choose servicenow, jira_cloud or jira_dc.")
	}
	d, ips, err := checkConnection(provider, d)
	if err != nil {
		return Connection{}, err
	}
	if err := store.New(s.pool).InsertTicketIntegration(ctx, store.InsertTicketIntegrationParams{ID: id, Name: d.Name, Provider: provider, BaseUrl: d.BaseURL,
		Auth: d.Auth, Username: d.Username, CloudID: d.CloudID, SecretRef: d.SecretRef, WebhookSecretRef: d.WebhookSecretRef, WebhookIps: ips,
		Enabled: d.Enabled}); err != nil {
		return Connection{}, connectionError(err, id, d.Name)
	}
	return s.Connection(ctx, id)
}

// ChangeConnection replaces a connection with d, at the version the caller
// read. Its provider stays, because its tickets are of that provider.
func (s *Service) ChangeConnection(ctx context.Context, id string, version int, d ConnectionDraft) (Connection, error) {
	was, err := s.Connection(ctx, id)
	if err != nil {
		return Connection{}, err
	}
	d, ips, err := checkConnection(was.Provider, d)
	if err != nil {
		return Connection{}, err
	}
	n, err := store.New(s.pool).UpdateTicketIntegration(ctx, store.UpdateTicketIntegrationParams{ID: id, Name: d.Name, BaseUrl: d.BaseURL,
		Auth: d.Auth, Username: d.Username, CloudID: d.CloudID, SecretRef: d.SecretRef, WebhookSecretRef: d.WebhookSecretRef, WebhookIps: ips,
		Enabled: d.Enabled, Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if err != nil {
		return Connection{}, connectionError(err, id, d.Name)
	}
	if n == 0 {
		return Connection{}, &Problem{Code: "conflict", Message: "Someone else changed this connection. Reload it and make your change again."}
	}
	return s.Connection(ctx, id)
}

func checkConnection(provider string, d ConnectionDraft) (ConnectionDraft, []netip.Prefix, error) {
	d.Name, d.Username, d.CloudID = strings.TrimSpace(d.Name), strings.TrimSpace(d.Username), strings.ToLower(strings.TrimSpace(d.CloudID))
	d.SecretRef, d.WebhookSecretRef = strings.TrimSpace(d.SecretRef), strings.TrimSpace(d.WebhookSecretRef)
	d.BaseURL = strings.TrimRight(strings.TrimSpace(d.BaseURL), "/")
	if d.Name == "" || len(d.Name) > 100 {
		return d, nil, invalid("name", "Give the connection a name of up to 100 characters.")
	}
	u, err := url.Parse(d.BaseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(d.BaseURL) > 300 {
		return d, nil, invalid("base_url", "Give the address people open it at, such as https://firm.service-now.com, without a sign-in or a query.")
	}
	if !slices.Contains(signIns[provider], d.Auth) {
		return d, nil, invalid("auth", "This tool takes "+strings.Join(signIns[provider], " or ")+".")
	}
	if d.Auth == Token {
		d.Username = ""
	} else if d.Username == "" || len(d.Username) > 200 || d.Auth == Basic && strings.Contains(d.Username, ":") {
		return d, nil, invalid("username", "Give the client id, or the account that Iglu signs in with.")
	}
	if provider != JiraCloud || d.Auth != OAuth {
		d.CloudID = ""
	} else if !cloudID.MatchString(d.CloudID) {
		return d, nil, invalid("cloud_id", "Give the site's cloud id, which https://<your site>.atlassian.net/_edge/tenant_info shows.")
	}
	if !vaultName.MatchString(d.SecretRef) {
		return d, nil, invalid("secret_ref", "Name the secret in the secrets store: letters, digits and dashes.")
	}
	if d.WebhookSecretRef != "" && !vaultName.MatchString(d.WebhookSecretRef) {
		return d, nil, invalid("webhook_secret_ref", "Name the secret in the secrets store: letters, digits and dashes.")
	}
	ips := []netip.Prefix{}
	for _, raw := range d.WebhookIPs {
		raw = strings.TrimSpace(raw)
		p, err := netip.ParsePrefix(raw)
		if one, err1 := netip.ParseAddr(raw); err1 == nil && one.Zone() == "" {
			p, err = one.Prefix(one.BitLen())
		}
		if err != nil {
			return d, nil, invalid("webhook_ips", fmt.Sprintf("%q is not an address or a network, such as 203.0.113.0/24.", raw))
		}
		if p = p.Masked(); !slices.Contains(ips, p) {
			ips = append(ips, p)
		}
	}
	if len(ips) > 100 {
		return d, nil, invalid("webhook_ips", "List up to 100 addresses and networks.")
	}
	// ServiceNow signs nothing, so its shared secret alone would not do (spec §13.5).
	if provider == ServiceNow && d.WebhookSecretRef != "" && len(ips) == 0 {
		return d, nil, invalid("webhook_ips", "List the addresses ServiceNow's webhooks come from.")
	}
	return d, ips, nil
}

func connectionError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "ticket_integrations_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a ticketing connection with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a ticketing connection named %q.", name), Field: "name"}
	}
	return fmt.Errorf("ticketing: write a connection: %w", err)
}

func connectionOf(r store.TicketIntegration) Connection {
	return Connection{ID: r.ID, Name: r.Name, Provider: r.Provider, BaseURL: r.BaseUrl, Auth: r.Auth, Username: r.Username, CloudID: r.CloudID,
		SecretRef: r.SecretRef, WebhookSecretRef: r.WebhookSecretRef, WebhookIPs: r.WebhookIps, Enabled: r.Enabled, Version: int(r.Version),
		UpdatedAt: r.UpdatedAt.Time}
}

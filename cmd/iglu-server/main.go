// Command iglu-server is the Iglu control plane: the API, the UI, the
// workspace proxy and the background workers (spec §2).
package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/entra"
	"github.com/mchrisgm/iglu-code/internal/github"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/internalapi"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/metering"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/privacy"
	reports "github.com/mchrisgm/iglu-code/internal/problems"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/reminders"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/search"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/sshgate"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
	"github.com/mchrisgm/iglu-code/internal/webui"
	"github.com/mchrisgm/iglu-code/internal/workers"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// mainAddr is the main origin's listener (spec §2, "Listeners and ports").
const mainAddr = ":8787"

// settingsReload is how often the settings are read again, in case the notice
// of a change another server made was lost.
const settingsReload = 5 * time.Second

// sessionSweep is how often ended sessions are deleted from the database.
const sessionSweep = 15 * time.Minute

// tokenRefresh is how often each account's provider is asked whether it
// still vouches for the account (spec §4, "Offboarding and suspension").
const tokenRefresh = 15 * time.Minute

// baseOrigin checks that raw is a bare origin (scheme and host only) and
// returns it without a trailing slash. Plain HTTP is refused unless allowed.
func baseOrigin(raw string, allowHTTP bool) (string, error) {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http"):
		return "", errors.New("must be an address such as https://iglu.firm.example")
	case u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		return "", errors.New("must be only the scheme and host, with no path, query or sign-in details")
	case u.Scheme != "https" && !allowHTTP:
		return "", errors.New("must be https; for local development only, set IGLU_ALLOW_INSECURE_DEV=1")
	}
	return u.Scheme + "://" + u.Host, nil
}

// workspaceHost is a DNS name of lowercase labels, at least two of them.
var workspaceHost = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// workspaceConfig reads where workspaces live (spec §20, §31): their own
// domain, or path mode on the main origin for development and mock mode.
func workspaceConfig(cfg *config, getenv func(string) string) []string {
	cfg.workspace.BaseURL = cfg.baseURL
	domain := strings.ToLower(strings.TrimSuffix(getenv("IGLU_WORKSPACE_DOMAIN"), "."))
	paths := getenv("IGLU_ALLOW_PATH_WORKSPACES") == "1"
	switch {
	case domain != "" && (!workspaceHost.MatchString(domain) || len(domain) > 240):
		return []string{"IGLU_WORKSPACE_DOMAIN must be a DNS name such as ws.iglu.firm.example, with wildcard DNS and a wildcard TLS certificate for it"}
	case domain != "":
		cfg.workspace.Domain = domain
	case paths && !cfg.mock && !cfg.insecureDev:
		return []string{"IGLU_ALLOW_PATH_WORKSPACES puts workspaces on the main origin, so it works only with IGLU_MOCK=1 or IGLU_ALLOW_INSECURE_DEV=1; set IGLU_WORKSPACE_DOMAIN instead"}
	case paths:
		cfg.workspace.PathMode = true
	case !cfg.mock && !cfg.insecureDev && !cfg.home:
		return []string{"IGLU_WORKSPACE_DOMAIN is not set (the domain igloos' workspaces are served under, such as ws.iglu.firm.example)"}
	}
	return nil
}

// entraConfig assembles the Microsoft sign-in configuration and names what is
// still missing. Tenant and client ID are settings; the secret is bootstrap.
func entraConfig(tenant, client, secret, baseURL string) (entra.Config, []string) {
	var missing []string
	if tenant == "" {
		missing = append(missing, "the identity.entra_tenant_id setting")
	}
	if client == "" {
		missing = append(missing, "the identity.entra_client_id setting")
	}
	if secret == "" {
		missing = append(missing, "IGLU_ENTRA_CLIENT_SECRET in the environment")
	}
	return entra.Config{
		TenantID:     tenant,
		ClientID:     client,
		ClientSecret: secret,
		RedirectURL:  baseURL + "/auth/callback/microsoft",
	}, missing
}

// withoutMicrosoft reports that Microsoft sign-in is not set up. Azure DevOps
// and Entra tokens for data sources need it (extension spec §38).
func withoutMicrosoft(cfg config, decode func(key string, into any) error) (bool, error) {
	if cfg.home {
		return true, nil
	}
	if cfg.mock && cfg.demo != demoOIDC {
		return false, nil
	}
	if cfg.mock {
		var company identity.Provider
		err := decode("identity.company_provider", &company)
		if err == nil && company != identity.OIDC {
			err = errors.New("IGLU_DEMO=oidc has no Microsoft sign-in, so identity.company_provider must be oidc: on a new database, COMPANY_PROVIDER=oidc and LOGIN_PROVIDERS=oidc,github set that, as make demo-oidc does")
		}
		return true, err
	}
	var tenant, client string
	err := errors.Join(decode("identity.entra_tenant_id", &tenant), decode("identity.entra_client_id", &client))
	_, missing := entraConfig(tenant, client, cfg.entraClientSecret, cfg.baseURL)
	return len(missing) > 0, err
}

// githubConfig assembles the GitHub sign-in configuration and names what is
// still missing. Client ID and organisations are settings; the secret is
// bootstrap.
// shortcut: signs in at github.com only; add settings for the web and API
// addresses when a firm needs GitHub Enterprise Server.
func githubConfig(client, secret string, orgs []string, baseURL string) (github.Config, []string) {
	var missing []string
	if client == "" {
		missing = append(missing, "the identity.github_client_id setting")
	}
	if secret == "" {
		missing = append(missing, "IGLU_GITHUB_CLIENT_SECRET in the environment")
	}
	if len(orgs) == 0 {
		missing = append(missing, "the identity.github_orgs setting")
	}
	return github.Config{
		ClientID:     client,
		ClientSecret: secret,
		RedirectURL:  baseURL + "/auth/callback/github",
		Orgs:         orgs,
	}, missing
}

// config is the bootstrap configuration: the values Iglu needs before it can
// read its database (spec §5.7, "What stays outside the dashboard").
type config struct {
	databaseURL string
	// mock replaces every external system with a simulation (spec §30).
	mock bool
	// demo is IGLU_DEMO, mock mode only: "1" seeds the demo story, "fresh"
	// a half-done setup wizard (demoseed.go).
	demo string
	// home means that the first start set Iglu up for one person at home
	// (home spec §44).
	home bool
	// keys encrypts tokens and other secrets before they are stored (spec §3).
	keys *keyring.Keyring
	// baseURL is the main origin as browsers see it, with no trailing slash.
	// Sign-in providers redirect back to addresses under it.
	baseURL string
	// insecureDev allows a plain-HTTP baseURL outside mock mode (spec §31).
	insecureDev bool
	// entraClientSecret is the Microsoft app registration's secret (spec §5.7:
	// a master secret, so it stays in the environment).
	entraClientSecret string
	// entraPushClientSecret is the Azure DevOps push app's secret (D-169, 5c).
	entraPushClientSecret string
	// githubClientSecret is the GitHub App's client secret, kept in the
	// environment for the same reason.
	githubClientSecret string
	// oidcClientSecret is the secret of Iglu's application at the firm's own
	// OpenID Connect provider.
	oidcClientSecret string
	// githubAppKeyFile holds the GitHub App's private key, unless
	// source.github_app_key_ref names one in the secrets store.
	githubAppKeyFile string
	// pveTokenSecret is the Proxmox API token's secret (spec §12.1).
	pveTokenSecret string
	// pveCA is the certificate of Proxmox that the first start trusted, in PEM.
	pveCA string
	// dataAWS is Iglu's own AWS key for S3 sources' roles (spec §8.6).
	dataAWS datasources.AWSKeys
	// roleMap gives built-in roles to groups of Entra or the OpenID Connect
	// provider at the first start (spec §4.1, extension spec §35.5).
	roleMap []roles.RoleMapEntry
	// bootstrapAdmins is the emergency admin list: Microsoft sign-in names
	// and oidc:<sub> entries that hold the admin role whatever is stored
	// (spec §4, extension spec §35.5).
	bootstrapAdmins []string
	// auditFile, when set, receives a JSONL copy of the audit log for a
	// SIEM, renamed with its date each day (spec §21).
	auditFile string
	// workspace says where igloos' workspaces are served (spec §20).
	workspace workspace.Config
	// homePorts are the first and last port of the range that a home without a
	// workspace domain opens apps and sites on (extension spec §47).
	homePorts [2]int
	// auditArchive is the folder purged audit events are archived to
	// (spec §21); with none, nothing is purged.
	auditArchive string
	// alertWebhookSecret signs what the alert webhook gets (spec §17.4), and
	// country looks an address up in the GeoIP file (spec §17.1).
	alertWebhookSecret string
	country            func(netip.Addr) string
	// collabKey signs what the collaboration server knows people by (spec §12.19).
	collabKey string
	// metrics says who may read /metrics (spec §19.2).
	metrics api.MetricsAccess
	// hosts finds each Proxmox node's iglu-hostd (spec §8.5); nil when none
	// is configured.
	hosts hostapi.Hosts
	// hostFake is mock mode's in-memory helper, so its binds reach the
	// mock Proxmox configuration.
	hostFake *hostapi.Fake
	// shortNameAddr, when set, is the plain-HTTP listener that sends bare
	// site names to their full HTTPS names (spec §2, §24.4).
	shortNameAddr string
	// sshPort is the SSH gateway's (spec §26.3), 0 for none.
	sshPort int
	// vault is the secrets store (spec §12.10, §37): igloos' secrets, the
	// config-signing key and others Iglu reads by name. Nil without one.
	vault secrets.Vault
}

// hostdConfig reads where each node's iglu-hostd listens and the certificates
// Iglu calls it with (spec §8.5). Mock mode uses an in-memory helper.
func hostdConfig(cfg *config, getenv func(string) string) []string {
	if cfg.mock {
		cfg.hostFake = hostapi.NewFake()
		cfg.hosts = cfg.hostFake.Hosts()
		return nil
	}
	nodes, err := hostapi.ParseNodes(getenv("IGLU_HOSTD_NODES"))
	if err != nil {
		return []string{"IGLU_HOSTD_NODES: " + err.Error() + " (use node=management IP pairs such as pve1=10.0.10.11, separated by commas)"}
	}
	if len(nodes) == 0 {
		return nil
	}
	ca, cert, key := getenv("IGLU_HOSTD_CA"), getenv("IGLU_HOSTD_CERT"), getenv("IGLU_HOSTD_KEY")
	if ca == "" || cert == "" || key == "" {
		return []string{"IGLU_HOSTD_CA, IGLU_HOSTD_CERT and IGLU_HOSTD_KEY must name ca.crt, iglu.crt and iglu.key from scripts/install-hostd.sh when IGLU_HOSTD_NODES is set"}
	}
	pool, pair, err := hostapi.LoadTLS(ca, cert, key)
	if err != nil {
		return []string{"iglu-hostd certificates: " + err.Error()}
	}
	cfg.hosts = hostapi.Dial(nodes, pool, pair, metrics.Count(metrics.Hostd))
	return nil
}

// loadConfig reads the bootstrap configuration and returns every problem with
// it, so startup can refuse with the whole list at once (spec §3). A home needs
// neither HTTPS nor a domain (home spec §44).
func loadConfig(home bool, getenv func(string) string) (config, []string) {
	var problems []string
	cfg := config{home: home, databaseURL: getenv("IGLU_DATABASE_URL")}
	if cfg.databaseURL == "" {
		problems = append(problems, "IGLU_DATABASE_URL is not set (the Postgres connection URL)")
	}
	switch v := getenv("IGLU_MOCK"); v {
	case "", "0":
	case "1":
		cfg.mock = true
	default:
		problems = append(problems, fmt.Sprintf("IGLU_MOCK is %q: use 1 for mock mode, or leave it unset", v))
	}
	switch v := getenv("IGLU_DEMO"); {
	case v == "":
	case !slices.Contains([]string{"1", "fresh", demoOIDC, demoHome, demoFirstStart}, v):
		problems = append(problems, fmt.Sprintf("IGLU_DEMO is %q: use 1 for the demo data, fresh for a half-done setup, oidc for a firm without Microsoft, home for one person at home, first-start for the first start, or leave it unset", v))
	case !cfg.mock:
		problems = append(problems, "IGLU_DEMO seeds made-up data, so it works only with IGLU_MOCK=1")
	default:
		cfg.demo = v
	}
	cfg.insecureDev = getenv("IGLU_ALLOW_INSECURE_DEV") == "1"
	cfg.entraClientSecret = getenv("IGLU_ENTRA_CLIENT_SECRET")
	cfg.entraPushClientSecret = getenv("IGLU_ENTRA_PUSH_CLIENT_SECRET")
	cfg.githubClientSecret = getenv("IGLU_GITHUB_CLIENT_SECRET")
	cfg.oidcClientSecret = getenv("IGLU_OIDC_CLIENT_SECRET")
	if cfg.githubAppKeyFile = getenv("IGLU_GITHUB_APP_KEY_FILE"); cfg.githubAppKeyFile != "" {
		if err := checkAppKey(cfg.githubAppKeyFile); err != nil {
			problems = append(problems, err.Error())
		}
	}
	cfg.pveTokenSecret, cfg.pveCA = getenv("IGLU_PVE_TOKEN_SECRET"), getenv("IGLU_PVE_CA")
	// Iglu's own AWS key, which assumes S3 sources' roles (spec §8.6).
	cfg.dataAWS = datasources.AWSKeys{AccessKeyID: getenv("IGLU_DATA_AWS_ACCESS_KEY_ID"), SecretAccessKey: getenv("IGLU_DATA_AWS_SECRET_ACCESS_KEY")}
	switch raw := getenv("IGLU_BASE_URL"); {
	case raw != "":
		origin, err := baseOrigin(raw, cfg.mock || cfg.insecureDev || cfg.home)
		if err != nil {
			problems = append(problems, "IGLU_BASE_URL: "+err.Error())
		}
		cfg.baseURL = origin
	case cfg.mock:
		cfg.baseURL = "http://localhost" + mainAddr
	default:
		problems = append(problems, "IGLU_BASE_URL is not set (the address people open Iglu at, such as https://iglu.firm.example)")
	}
	problems = append(problems, workspaceConfig(&cfg, getenv)...)
	cfg.shortNameAddr = getenv("IGLU_SHORT_NAME_ADDR")
	var err error
	if cfg.sshPort, err = sshPort(getenv("SSH_GATEWAY_PORT")); err != nil {
		problems = append(problems, err.Error())
	}
	if cfg.home && cfg.workspace.Domain == "" && !cfg.workspace.PathMode {
		if cfg.homePorts, err = homePorts(getenv("IGLU_HOME_PORTS"), cfg.sshPort); err != nil {
			problems = append(problems, err.Error())
		}
	}
	switch spec := getenv("IGLU_ENC_KEYS"); {
	case spec != "":
		keys, err := keyring.Parse(spec)
		if err != nil {
			problems = append(problems, "IGLU_ENC_KEYS: "+err.Error())
		}
		cfg.keys = keys
	case cfg.mock:
		cfg.keys, _ = keyring.Parse(mockKeys())
	default:
		problems = append(problems, "IGLU_ENC_KEYS is not set (encryption keys for stored secrets; make one with: echo \"k1:$(openssl rand -base64 32)\")")
	}
	roleMap := getenv("ROLE_MAP")
	switch {
	case roleMap != "" || !cfg.mock || home:
	case cfg.demo == demoOIDC:
		roleMap = mock.OIDCRoleMap()
	default:
		roleMap = mock.RoleMap()
	}
	entries, err := roles.ParseRoleMap(roleMap)
	if err != nil {
		problems = append(problems, "ROLE_MAP: "+err.Error()+" (use role=group pairs such as admin=<object ID of an Entra group> or admin=oidc:<group>, separated by commas)")
	}
	cfg.roleMap = entries
	for _, upn := range strings.Split(getenv("IGLU_BOOTSTRAP_ADMIN_UPNS"), ",") {
		if upn = strings.TrimSpace(upn); upn != "" {
			cfg.bootstrapAdmins = append(cfg.bootstrapAdmins, upn)
		}
	}
	if path := getenv("AUDIT_LOG_FILE"); path != "" {
		if info, err := os.Stat(filepath.Dir(path)); !filepath.IsAbs(path) || err != nil || !info.IsDir() {
			problems = append(problems, "AUDIT_LOG_FILE must be an absolute path in a folder that exists, such as /var/log/iglu/audit.jsonl")
		} else if info, err := os.Stat(path); err == nil && info.IsDir() {
			problems = append(problems, "AUDIT_LOG_FILE names a folder; give the file inside it, such as "+filepath.Join(path, "audit.jsonl"))
		} else {
			cfg.auditFile = path
		}
	}
	if dir := getenv("AUDIT_ARCHIVE_DIR"); dir != "" {
		if info, err := os.Stat(dir); !filepath.IsAbs(dir) || err != nil || !info.IsDir() {
			problems = append(problems, "AUDIT_ARCHIVE_DIR must be the absolute path of a folder that exists, such as /var/lib/iglu/audit-archive")
		}
		cfg.auditArchive = dir
	}
	cfg.alertWebhookSecret = getenv("IGLU_ALERT_WEBHOOK_SECRET")
	if s := cfg.alertWebhookSecret; s != "" && len(s) < 32 {
		problems = append(problems, "IGLU_ALERT_WEBHOOK_SECRET must be at least 32 characters (make one with: openssl rand -hex 32)")
	}
	if cfg.collabKey = getenv("IGLU_COLLAB_KEY"); cfg.collabKey == "" && cfg.mock {
		cfg.collabKey = mockCollabKey
	}
	if s := cfg.collabKey; s != "" && len(s) < 32 {
		problems = append(problems, "IGLU_COLLAB_KEY must be at least 32 characters (make one with: openssl rand -hex 32)")
	}
	if path := getenv("GEOIP_DATABASE_FILE"); path != "" {
		country, err := alerts.Countries(path)
		if err != nil {
			problems = append(problems, "GEOIP_DATABASE_FILE must be a country database in .mmdb format that Iglu can read: "+err.Error())
		}
		cfg.country = country
	}
	vault, wrong := secrets.FromEnv(getenv)
	if cfg.vault = vault; cfg.mock {
		cfg.vault = mockVault
	}
	problems = append(problems, wrong...)
	problems = append(problems, hostdConfig(&cfg, getenv)...)
	cfg.metrics.Token = getenv("METRICS_TOKEN")
	if t := cfg.metrics.Token; t != "" && len(t) < 32 {
		problems = append(problems, "METRICS_TOKEN must be at least 32 characters (make one with: openssl rand -hex 32)")
	}
	for _, raw := range strings.Split(getenv("METRICS_ALLOW_CIDRS"), ",") {
		if raw = strings.TrimSpace(raw); raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			problems = append(problems, fmt.Sprintf("METRICS_ALLOW_CIDRS: %q is not an address range such as 10.0.5.0/24 (separate several with commas)", raw))
			continue
		}
		cfg.metrics.Allow = append(cfg.metrics.Allow, prefix.Masked())
	}
	if cfg.mock && cfg.metrics.Token == "" && cfg.metrics.Allow == nil {
		// So `make demo` shows /metrics on the machine it runs on.
		cfg.metrics.Allow = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	}
	return cfg, problems
}

// mockKeys are the encryption keys of mock mode. It holds no real secrets, so a
// fixed, published key keeps `make demo` free of setup. It must not change
// between runs: the database outlives the process, and audit data keys sealed
// in one run have to open in the next.
func mockKeys() string {
	raw := sha256.Sum256([]byte("iglu mock mode: not a secret"))
	return "mock:" + base64.StdEncoding.EncodeToString(raw[:])
}

// metricsState reads what the /metrics gauges show (spec §19.2).
func metricsState(pool *pgxpool.Pool, records *igloos.Service, pools *quotas.Service, room *capacity.Service, limits func() capacity.Limits, monitor *workers.Monitor, checks map[string]api.Check) func(context.Context) (metrics.State, error) {
	return func(ctx context.Context) (metrics.State, error) {
		var state metrics.State
		term, _ := monitor.Leader.Term()
		leads := term != nil
		if records != nil {
			var err error
			if state, err = records.Counts(ctx); err != nil {
				return state, err
			}
			if leads {
				state.OldestBackup = records.OldestBackup() // which only the leader measures
			}
		}
		state.Leads = leads
		if err := featureCounts(ctx, store.New(pool), &state); err != nil {
			return state, err
		}
		nodes, err := room.Nodes(ctx, time.Now())
		if err != nil {
			return state, err
		}
		state.Nodes = make(map[string]string, len(nodes))
		for _, n := range nodes {
			state.Nodes[n.Node] = n.State
		}
		state.Workers = map[string]time.Time{}
		for _, w := range monitor.List() {
			if w.Standby {
				continue // the leader's /metrics has it
			}
			state.Workers[w.Name] = w.OkAt
			if w.Listening && w.Connected { // it waits for something to happen, so it has no passes
				state.Workers[w.Name] = time.Now()
			}
		}
		state.Ready = map[string]bool{}
		for name, err := range api.RunChecks(ctx, checks) {
			state.Ready[name] = err == nil
		}
		if state.GroupQuotas, err = pools.GroupRatios(ctx); err != nil {
			return state, err
		}
		now, err := room.Now(ctx, limits())
		state.CapacityCommitted, state.HostUsage = now.Ratios()
		return state, err
	}
}

// featureCounts reads the gauges of change requests, drives, sites and tickets.
func featureCounts(ctx context.Context, q *store.Queries, state *metrics.State) error {
	changes, err := q.ChangeRequestCounts(ctx)
	if err != nil {
		return err
	}
	drives, err := q.DriveCounts(ctx)
	if err != nil {
		return err
	}
	sites, err := q.SiteCounts(ctx)
	if err != nil {
		return err
	}
	state.ChangeRequests, state.Drives = map[string]int{}, map[string]int{}
	for _, r := range changes {
		state.ChangeRequests[r.Status] = int(r.Requests)
	}
	for _, r := range drives {
		state.Drives[r.State] = int(r.Drives)
	}
	for _, r := range sites {
		state.Sites = append(state.Sites, metrics.SiteCount{Exposure: r.Exposure, State: r.State, Sites: int(r.Sites)})
	}
	tickets, err := q.TicketQueueLength(ctx)
	if err != nil {
		return err
	}
	state.Tickets = int(tickets)
	gpus, err := q.GPUUseByModel(ctx)
	if err != nil {
		return err
	}
	state.GPUs = map[string]float64{}
	for _, g := range gpus {
		state.GPUs[g.GpuModel] = g.Used
	}
	drill, err := q.LastDrill(ctx)
	if err == nil {
		state.Drill = new(drill.Result == "passed")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return nil
}

// statusPage reads what the status page shows (spec §19.6): the readiness
// checks, the workers, the compute nodes, external error rates and admins'
// overrides.
func statusPage(pve proxmox.API, health func() []workers.Worker, checks map[string]api.Check, store *status.Store, controls *ops.Service, baseURL string) *status.Page {
	src := status.Sources{
		Checks: func(ctx context.Context) map[string]error { return api.RunChecks(ctx, checks) },
		Workers: func() []status.Worker {
			now := time.Now()
			var out []status.Worker
			for _, w := range health() {
				out = append(out, status.Worker{Name: w.Name, State: w.State(now)})
			}
			return out
		},
		Overrides: store.Overrides,
		Incidents: store.Incidents,
		Days:      store.Days,
		External:  metrics.External,
		BaseURL:   baseURL,
		Freezes: func(ctx context.Context) ([]string, error) {
			all, err := controls.Freezes(ctx)
			var in []string
			for _, f := range all {
				// A freeze on named people is theirs alone, not the service's.
				if f.InForce(time.Now()) && f.Scope != ops.ScopeUsers {
					in = append(in, f.Message)
				}
			}
			return in, err
		},
	}
	if pve != nil {
		src.Nodes = func(ctx context.Context) ([]status.Node, error) {
			found, err := pve.Resources(ctx, "node")
			if err != nil {
				return nil, err
			}
			out := make([]status.Node, len(found))
			for i, n := range found {
				out[i] = status.Node{Name: n.Node, Online: n.Status == "online"}
			}
			return out, nil
		}
	}
	return status.New(src)
}

// egressDenied counts the requests this server's egress proxy refused.
func egressDenied() float64 { return metrics.Sum(metrics.EgressRequests, "decision", "deny") }

// browserSessions are the workspaces open through this server, by igloo id.
func browserSessions(open []workspace.OpenSession) map[string][]live.Session {
	by := map[string][]live.Session{}
	for _, o := range open {
		by[o.IglooID] = append(by[o.IglooID], live.Session{Kind: "browser", App: o.App, UserID: o.UserID, User: o.User, Since: o.Since})
	}
	return by
}

// liveSampler reads what the live operations console shows (spec §19.5):
// containers from Proxmox, igloos and sign-ins from the database, workers,
// open workspaces and egress denials from every server's memory.
func liveSampler(pool *pgxpool.Pool, pve proxmox.API, gpus func(context.Context) (map[string]agentapi.GPU, error), monitor *workers.Monitor, server *servers.Server, platform func(context.Context) (live.Platform, error), siteAddress func(context.Context, string) string, open func() map[string][]live.Session, relay *live.Relay) *live.Sampler {
	return live.NewSampler(live.Sources{
		Resources: pve.Resources,
		GPUs:      gpus,
		Platform:  platform,
		Workers: func() []live.Worker {
			now := time.Now()
			var out []live.Worker
			for _, w := range server.Workers(monitor.List()) {
				out = append(out, live.Worker{Name: w.Name, State: w.State(now)})
			}
			return out
		},
		EgressDenies: func() float64 {
			total := egressDenied()
			for _, o := range server.Others() {
				total += o.Denied
			}
			return total
		},
		SiteAddress: siteAddress,
		Sessions: func() map[string][]live.Session {
			by := open()
			for _, o := range server.Others() {
				for igloo, sessions := range o.Sessions {
					by[igloo] = append(by[igloo], sessions...)
				}
			}
			return by
		},
		Relay: relay,
	}.WithDatabase(store.New(pool)))
}

func main() {
	// The live console's Platform source reads the newest lines from here (spec §19.5).
	ring := platformlog.New(platformlog.Size)
	slog.SetDefault(api.NewLogger(io.MultiWriter(os.Stdout, ring)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, end := context.WithCancelCause(ctx)

	err := run(ctx, ring, func() { end(errStartAgain) })
	if errors.Is(context.Cause(ctx), errStartAgain) {
		err = startAgain()
	}
	if err != nil {
		slog.Error("server stopped", "event", "server.stopped", "error", err.Error())
		os.Exit(1)
	}
}

// errStartAgain ends a server whose configuration has changed.
var errStartAgain = errors.New("start again")

// startAgain replaces this process by a new one of the same program, so that
// nothing outside has to watch over a server that only read new settings.
func startAgain() error {
	slog.Info("Iglu starts again with its new configuration", "event", "server.start_again")
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(program, os.Args, os.Environ()) //nolint:gosec // G204: this same program
}

// The live console's Egress, Data and Edge sources each keep this many
// lines, written at most consoleLogRate a second (spec §19.5).
const (
	consoleLogLines = 10_000
	consoleLogRate  = 200
)

// run serves until ctx ends. A change that needs a new start calls again.
func run(ctx context.Context, ring *platformlog.Ring, again func()) error {
	// Spec §2 puts the main origin on the LAN, behind the firm's TLS reverse proxy.
	listen := func() (net.Listener, error) { return net.Listen("tcp", mainAddr) } //nolint:gosec // G102: see above
	getenv, atHome, err := configured(ctx, os.Getenv, listen)
	if err != nil || ctx.Err() != nil {
		return err
	}
	cfg, problems := loadConfig(atHome, getenv)
	if len(problems) > 0 {
		return fmt.Errorf("configuration problems: %s", strings.Join(problems, "; "))
	}

	if cfg.mock {
		slog.Warn("mock mode: every external system is simulated. Never run this with real users or data.", "event", "server.mock_mode")
	}
	if n := len(cfg.bootstrapAdmins); n > 0 {
		slog.Warn("IGLU_BOOTSTRAP_ADMIN_UPNS is set: the accounts on it are admins whatever roles are stored. It is for first setup and emergencies; remove it once roles are assigned in Iglu.", "event", "server.bootstrap_admins", "accounts", n)
	}
	if cfg.insecureDev {
		slog.Warn("IGLU_ALLOW_INSECURE_DEV is set: Iglu accepts a plain-HTTP address. Never run this with real users or data.", "event", "server.insecure_dev")
	}

	pool, err := store.Open(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		return err
	}
	if err := roles.Sync(ctx, pool); err != nil {
		return err
	}
	if err := groups.Sync(ctx, pool); err != nil {
		return err
	}
	if err := policies.Sync(ctx, pool); err != nil {
		return err
	}
	if differs, err := roles.ImportRoleMap(ctx, pool, cfg.roleMap); err != nil {
		return err
	} else if differs {
		slog.Warn("ROLE_MAP no longer matches the role assignments stored in Iglu. The stored ones count: ROLE_MAP is read only at the first start. Remove it from the environment, or change the assignments in Iglu.", "event", "roles.role_map_drift")
	}
	if cfg.mock && cfg.home {
		if err := seedMockBackups(ctx, pool); err != nil {
			return err
		}
	} else if cfg.mock {
		if cfg.demo != demoOIDC {
			// The demo's just-in-time role: Maya, on call, can activate security.
			if err := roles.GiveEligibleOnce(ctx, pool, "mock_on_call", "security", mock.OnCallGroup); err != nil {
				return err
			}
		}
		if err := seedMockOrganisation(ctx, pool, cfg.keys); err != nil {
			return err
		}
		// Browsers resolve every *.localhost name to this computer (RFC 6761).
		if err := store.New(pool).SeedSetting(ctx, store.SeedSettingParams{Key: "hosting.web_zone", ValueJson: []byte(`"apps.localhost"`)}); err != nil {
			return err
		}
	}
	config := settings.New(pool)
	room := capacity.New(pool) // the cluster's sampled capacity (spec §12.9)
	if problems := config.Seed(ctx, getenv); len(problems) > 0 {
		return fmt.Errorf("configuration problems: %s", strings.Join(problems, "; "))
	}
	if err := config.Load(ctx); err != nil {
		return err
	}
	if err := sameKind(cfg, config.Decode); err != nil {
		return err
	}
	// Every background worker beats here, for /readyz and System status (spec §19.1).
	monitor := workers.New()
	// Other Iglu servers may share the database: what must be done once waits
	// until this one leads (spec §15.3), which Run below decides.
	server := servers.New(pool, api.Version())
	monitor.Leader = server
	health := func() []workers.Worker { return server.Workers(monitor.List()) }
	// While others run, their consoles and this one's show everybody's lines
	// and what the leader samples of the cluster.
	many := func() bool { return len(server.Known()) > 1 }
	ctx, leaving := leave(ctx, func() bool { return !cfg.mock && many() }, leaveIn)
	relay := live.NewRelay(store.New(pool), func() bool { term, _ := server.Term(); return term != nil })
	go monitor.Every(ctx, "settings", settingsReload, nil, config.Load)
	platformLogs := platformlog.NewArchive(ring, pool)
	// The egress proxy's decisions, the data broker's answers and requests to
	// hosted sites, for the live console only (spec §19.5).
	egressLogs, dataLogs, edgeLogs := platformlog.New(consoleLogLines), platformlog.New(consoleLogLines), platformlog.New(consoleLogLines)
	rings := map[string]*platformlog.Ring{"platform": ring, "egress": egressLogs, "data": dataLogs, "edge": edgeLogs}
	for source, r := range rings {
		r.Share(pool, source, many)
	}
	dataEvents := datasources.NewEventLog(api.NewLogger(dataLogs), consoleLogRate)
	go monitor.Every(ctx, "platform-logs", 5*time.Second, nil, platformLogs.Flush)
	pve, err := connectProxmox(ctx, cfg.mock, cfg.pveTokenSecret, cfg.pveCA, config.Decode)
	if err != nil {
		return err
	}
	if fake, ok := pve.(*proxmox.Fake); ok && (cfg.demo == "1" || cfg.home) {
		fake.AddTemplate(demoPythonTemplate)
		fake.AddTemplate(demoBlockedTemplate)
		if err := restoreDemoContainers(ctx, pool, fake); err != nil {
			return err
		}
	}
	var iglooNet network.Config
	if pve != nil {
		if iglooNet, err = loadNetwork(config.Decode); err != nil {
			return err
		}
	}

	barrierSvc := barriers.New(pool, groups.New(pool))
	access := roles.New(pool, cfg.bootstrapAdmins...)
	access.RoleMap = cfg.roleMap
	access.AccountRule = func() (pattern string, err error) {
		return pattern, config.Decode("admins.admin_upn_pattern", &pattern)
	}
	access.MinAdmins = func() int {
		minimum := 2 // the built-in default, if the setting cannot be read
		if err := config.Decode("admins.min_admins", &minimum); err != nil {
			slog.Error("cannot read a setting; using the default", "event", "settings.read_failed", "key", "admins.min_admins", "error", err.Error())
			return 2
		}
		return minimum
	}
	memberships := groups.New(pool)
	memberships.KeepAdmins = access.KeepAdmins
	access.ActivationLimit = func() int {
		hours := 4 // the built-in default, if the setting cannot be read
		if err := config.Decode("admins.activation_max_hours", &hours); err != nil {
			slog.Error("cannot read a setting; using the default", "event", "settings.read_failed", "key", "admins.activation_max_hours", "error", err.Error())
			return 4
		}
		return hours
	}
	requests := accessrequests.New(pool)
	requests.MaxDays = func() int {
		days := 30 // the built-in default, if the setting cannot be read
		if err := config.Decode("access_requests.max_days", &days); err != nil {
			slog.Error("cannot read a setting; using the default", "event", "settings.read_failed", "key", "access_requests.max_days", "error", err.Error())
			return 30
		}
		return days
	}
	timeouts := func() (lifetime, idle time.Duration) { return sessionTimeouts(config) }
	if cfg.home {
		timeouts = deviceTimeouts
	}
	sessions := identity.New(pool, cfg.keys, timeouts)
	sessions.KeepAdmins = access.KeepAdmins
	// A session that holds a role is an admin session, with stricter limits.
	sessions.Limits = func(ctx context.Context, userID string, admin bool) (time.Duration, time.Duration, error) {
		lifetime, idle := timeouts()
		if cfg.home { // where every session is an admin's
			return lifetime, idle, nil
		}
		return access.SessionLimits(ctx, userID, admin, lifetime, idle, adminSessionLifetime(config))
	}
	go monitor.OnLeader(ctx, "limits", time.Minute, nil, server.ForgetLimits)
	cliTokens := clitoken.New(pool)
	go monitor.OnLeader(ctx, "sessions", sessionSweep, nil, func(ctx context.Context) error {
		_, err := sessions.Sweep(ctx)
		return errors.Join(err, cliTokens.Sweep(ctx))
	})
	// Entitlements are cached while this hears every change (spec §5.3, §26).
	ents := entitlements.NewService(pool, config)
	// The audit chain is checked every night, and copied to a file when asked (spec §21).
	auditLog := audit.New(pool, cfg.keys)
	notices := notify.New(pool)
	auditLog.Broken = alertBrokenChain(access, notices)
	// What the firm's identity provider pushes over SCIM (extension spec §36).
	firmDirectory := newDirectory(cfg, pool, config, auditLog, notices, access)
	sessions.SignedIn, sessions.Admit = firmDirectory.SignedIn, firmDirectory.Admit
	go monitor.OnLeader(ctx, "scim-directory", time.Minute, nil, firmDirectory.Tend)
	encryption, err := checkEncryption(ctx, cfg, getenv, pool, config.Decode, auditLog)
	if err != nil {
		return err
	}
	// People set up before their first sign-in claim their invitation in
	// the sign-in's own transaction; one who signed in before their start
	// date gets their groups and roles when it comes (spec §4.2).
	invites := pending.New(pool)
	invites.Settings, invites.RecordOf = config, firmDirectory.Claims
	sessions.Claim = invites.ClaimHook(auditLog)
	go monitor.OnLeader(ctx, "invitation-starts", time.Hour, nil, func(ctx context.Context) error {
		if _, err := invites.ApplyDue(ctx, auditLog); err != nil {
			return err
		}
		return invites.Expire(ctx, auditLog)
	})
	// Timed notices: roles and grants about to end, requests owners left (spec §22).
	go monitor.OnLeader(ctx, "reminders", 15*time.Minute, nil, reminders.New(pool, notices, access).Once)
	// Required training due again or overdue (spec §29.3).
	go monitor.OnLeader(ctx, "training-reminders", time.Hour, nil, (&learning.Reminders{Progress: learning.NewProgress(pool), Fields: ents,
		Groups: groups.New(pool), Notify: notices, Now: time.Now}).Once)
	go monitor.OnLeader(ctx, "audit-check", 10*time.Minute, nil, func(ctx context.Context) error { return auditLog.Daily(ctx) })
	staging, err := stagingDir(cfg.mock, config.Decode)
	if err != nil {
		return err
	}
	go monitor.Every(ctx, "shared-folders", time.Minute, nil, func(context.Context) error {
		var store string
		if err := config.Decode("runtimes.store_dir", &store); err != nil {
			return err
		}
		desktops, err := desktopDir(cfg.mock, config.Decode)
		if err != nil {
			return err
		}
		return server.CheckFolders(map[string]string{"download staging": staging, "runtimes": store, "desktops": desktops,
			"forensic bundles": forensicDir(cfg.mock, getenv), "audit archive": getenv("AUDIT_ARCHIVE_DIR")})
	})
	downloadRequests := downloads.New(pool, staging, func() time.Duration {
		hours := 72
		if err := config.Decode("downloads.request_ttl_hours", &hours); err != nil {
			slog.Error("cannot read a setting; using its default", "event", "settings.read_failed", "key", "downloads.request_ttl_hours", "error", err.Error())
		}
		return time.Duration(hours) * time.Hour
	})
	downloadRequests.ExportMax = func() int64 {
		gb := int64(10)
		if err := config.Decode("downloads.export_max_gb", &gb); err != nil {
			slog.Error("cannot read a setting; using its default", "event", "settings.read_failed", "key", "downloads.export_max_gb", "error", err.Error())
		}
		return gb << 30
	}
	downloadRequests.Policy, downloadRequests.Notify = downloads.PolicyFrom(ents.For), notices
	downloadRequests.Holders, downloadRequests.Audit = access.HoldersOver, auditLog
	downloadRequests.Across = func(ctx context.Context, requester, approver string) (bool, error) {
		return barredFor(ctx, barrierSvc, access, approver, requester) // the approver's own exemption counts
	}
	aiProviders := aiproviders.New(pool)
	privacySvc := privacy.New(pool, auditLog, config)
	privacySvc.Unstage = downloadRequests.Unstage
	privacySvc.AIHosts = aiProviders.Hosts
	meter := metering.New(pool, config)
	meter.AI = aiProviders.Named
	meter.Audit, meter.Notices = auditLog, notices
	meter.HardStop, meter.Finance = hardStop(ents), budgetManagers(access)
	// Budgets are brought up to date, and their warnings sent, every few minutes (spec §14.4).
	go monitor.OnLeader(ctx, "budgets", 5*time.Minute, nil, meter.WatchBudgets)
	privacySvc.Staging = downloadRequests.Dir
	privacySvc.AuditArchive = cfg.auditArchive
	go monitor.OnLeader(ctx, "privacy-purge", 10*time.Minute, nil, privacySvc.Nightly)
	go monitor.OnLeader(ctx, "privacy-exports", 5*time.Minute, nil, privacySvc.SweepExports)
	// Change approval (spec §13.1): four-eyes unless switched off, bootstrap
	// mode until two people can approve, and requests that expire unanswered.
	changeRequests := changes.New(pool)
	changeRequests.RequireFourEyes = func() bool {
		on := true // fail closed: unreadable means a second person is needed
		if err := config.Decode("admins.require_four_eyes", &on); err != nil {
			slog.Error("cannot read a setting; requiring approval", "event", "settings.read_failed", "key", "admins.require_four_eyes", "error", err.Error())
			return true
		}
		return on
	}
	// Running without a second approver is audited (spec §13.1).
	if !changeRequests.RequireFourEyes() {
		if err := auditLog.Write(ctx, audit.Event{Action: "change_approval.off", TargetType: "setting", TargetID: "admins.require_four_eyes", Outcome: audit.Success}); err != nil {
			slog.ErrorContext(ctx, "change approval being off was not audited", "event", "changes.audit_failed", "error", err.Error())
		}
	}
	changeRequests.ExpiryDays = func() int {
		days := 7
		if err := config.Decode("admins.change_request_expiry_days", &days); err != nil {
			slog.Error("cannot read a setting; using the default", "event", "settings.read_failed", "key", "admins.change_request_expiry_days", "error", err.Error())
			return 7
		}
		return days
	}
	changeRequests.Approvers = func(ctx context.Context) (int, error) {
		holders, err := access.Holders(ctx, "changes.approve")
		return len(holders), err
	}
	// The impact analysis tries each change and compares (spec §13.1). Roles
	// are counted as in a Microsoft session, the only kind in which they count.
	changeRequests.Sources = changes.Sources{Entitlements: ents.For, Group: ents.ForGroup,
		Permissions: func(ctx context.Context, user string) ([]string, error) {
			held, err := access.Effective(ctx, user, true)
			return held.Names(), err
		}}
	sweeper := changes.Sweeper{Changes: changeRequests, Notify: notices, Holders: func(ctx context.Context, p string) ([]string, error) {
		return access.Holders(ctx, roles.Permission(p))
	}}
	go monitor.OnLeader(ctx, "change-requests", 15*time.Minute, nil, sweeper.Once)
	// Access reviews (spec §13.3): campaigns start, remind and close on time.
	reviews := accessreviews.New(pool)
	reviews.Audit = auditLog
	reviews.Unassign, reviews.KeepAdmins = access.Unassign, access.KeepAdmins
	reviews.RemoveNow = func(context.Context) bool {
		on := false // unreadable: removals wait for the close, as by default
		if err := config.Decode("admins.review_remove_immediately", &on); err != nil {
			slog.Error("cannot read a setting; removals wait for the close", "event", "settings.read_failed", "key", "admins.review_remove_immediately", "error", err.Error())
		}
		return on
	}
	var iglooRecords *igloos.Service
	editors := &mockEditors{rooms: mockRooms{key: cfg.collabKey}} // mock mode only
	var dataBroker *datasources.Broker                            // the igloos' data broker, once they are set up
	openData := func() map[string]map[string]int { return nil }
	var liveConsole *live.Sampler
	// workspaces is made further down; the console asks it and sites for
	// addresses and sessions only once the HTTP server, started after, serves it.
	var sites *hosting.Service
	var workspaces *workspace.Service
	dataCatalog, dataAccess := datasources.NewCatalog(pool, dataNetworks(config)), datasources.NewAccess(pool)
	if cfg.mock {
		gateway, err := newMockGateway(ctx)
		if err != nil {
			return fmt.Errorf("the mock gateway: %w", err)
		}
		dataCatalog.Gateway = gateway.use
	}
	tutorialProgress := learning.NewProgress(pool)
	noMicrosoft, err := withoutMicrosoft(cfg, config.Decode)
	if err != nil {
		return err
	}
	dataCheck := &datasources.Checker{Catalog: dataCatalog, Access: dataAccess, Fields: ents, Decode: config.Decode, Passed: tutorialProgress.PassedNow(ents), NoMicrosoft: noMicrosoft}
	sites = newSites(pool, cfg.keys, config, ents, auditLog, notices, dataCheck)
	sites.Budgeted, sites.Budget = meter.Budgeted, meter.Stop
	var homeSvc *home.Service // nil at a company
	var connections *api.Connections
	var portListeners []net.Listener // for apps and sites at home, without a domain
	if cfg.homePorts[1] != 0 {
		ports, err := homeports.New(pool, cfg.baseURL)
		if err != nil {
			return err
		}
		portListeners = ports.Listen(ctx, cfg.homePorts[0], cfg.homePorts[1])
		cfg.workspace.Ports, sites.Ports = ports, ports
	}
	if cfg.home {
		homeSvc = home.New(pool, cfg.keys)
		if cfg.mock {
			homeSvc.Getenv = home.With(os.Getenv, map[string]string{"IGLU_ENC_KEYS": mockKeys()})
		}
		if err := homeSvc.LoadHTTPS(ctx); err != nil {
			return err
		}
		if cfg.workspace.Ports != nil {
			cfg.workspace.Ports.OnlyHTTPS = func() bool { return homeSvc.HTTPS().Only() }
		}
		// Every port answers HTTPS too, once the owner made a certificate.
		for i := range portListeners {
			portListeners[i] = homeSvc.Listener(portListeners[i])
		}
		sites.Budgeted = func(context.Context, pgtype.UUID) (bool, error) { return true, nil } // the owner's own power bill
		go monitor.OnLeader(ctx, "home-policy", 15*time.Second, nil, homePolicy(homeSvc, auditLog))
	}
	sites.Everywhere = siteRequests(edgeLogs, many)
	sites.DLP, sites.Ask, downloadRequests.Publish = downloadRequests.Scanner, downloadRequests.Submit, sites.PublishApproved
	// One instance: credentials kept for a session live in its memory, for the broker.
	dataCreds := datasources.NewCredentials(pool, cfg.keys)
	var jobsSvc *jobs.Service // nil without a cluster
	commands := commandaudit.New(pool, auditLog, func() (rules []string, err error) {
		err = config.Decode("audit.command_redaction", &rules)
		return rules, err
	})
	// startIgloos starts the igloo workers once the service is complete
	// (its repository source is made below, with sign-in).
	startIgloos := func() {}
	vault := cfg.vault
	// ServiceNow and Jira (spec §13.5).
	var ticketTools http.RoundTripper
	var mockTickets *ticketing.Fake
	if cfg.mock {
		mockTickets = ticketing.NewFake(mockVault["ticketing-secret"])
		ticketTools = mockTickets
	}
	tickets := ticketing.New(pool, cfg.baseURL, ticketTools)
	if cfg.mock {
		tickets.MockPage = cfg.baseURL + "/mock/tickets"
		mockTickets.Open(ticketing.ServiceNow, "sc_req_item", "RITM0010042", "New starter: Sam Silva, Analysts")
	}
	tickets.Secrets = keptSecrets(vault)
	tickets.Audit = auditLog
	notices.InTicket = tickets.Decides
	shares := newSharing(ctx, pool, config, ents, barrierSvc, access, auditLog, notices, monitor)
	guests := newCollab(ctx, cfg, pool, config, ents, shares, barrierSvc, access, tickets, auditLog, monitor)
	controls := ops.New(pool)
	controls.ServerID = server.ID
	controls.Audit, controls.Notices, controls.Settings = auditLog, notices, config
	if pve != nil {
		var vmids string
		if err := config.Decode("cluster.pve_vmid_range", &vmids); err != nil {
			return err
		}
		first, last, _ := proxmox.ParseVMIDRange(vmids) // checked by connectProxmox
		iglooRecords = igloos.New(pool, pve, auditLog, cfg.keys, first, last)
		iglooRecords.Settings = config
		iglooRecords.Groups, iglooRecords.Barriers = memberships, barrierSvc
		if cfg.mock { // the made-up agents know no other
			iglooRecords.TemplateKey = func() string { return mockEnrolKey }
		}
		iglooRecords.Encrypted = encryption.Nodes
		iglooRecords.Frozen, iglooRecords.Budget, iglooRecords.KeptAwake = controls.Frozen, meter.Stop, sites.KeptAwake
		privacySvc.DeleteIgloo = func(ctx context.Context, id string, by audit.Event) error {
			_, err := iglooRecords.Delete(ctx, id, by)
			return err
		}
		controls.Halt, controls.Tagged = iglooRecords.Halt, func(ctx context.Context, tag string) ([]int32, error) { return proxmox.Tagged(ctx, pve, tag) }
		iglooRecords.Updates = updates(cfg.mock, server)
		iglooRecords.BaseURL = cfg.baseURL
		liveConsole = liveSampler(pool, pve, iglooRecords.GPUUse, monitor, server, livePlatform(room, config, controls), func(ctx context.Context, name string) string { return sites.Address(ctx, name) }, func() map[string][]live.Session { return browserSessions(workspaces.OpenSessions()) }, relay)
		iglooRecords.Internal, iglooRecords.Servers = iglooNet.Internal, iglooNet.Servers
		iglooRecords.Entitlements = ents
		iglooRecords.Secrets = &secrets.Delivery{Catalog: secrets.NewCatalog(pool), Vault: vault}
		iglooRecords.Personal = secrets.NewPersonal(pool, cfg.keys)
		sts := dataCatalog.Prober(nil) // STS is asked at the source's endpoint
		sts.Timeout = 15 * time.Second
		iglooRecords.Data = &datasources.Broker{Checker: dataCheck, Credentials: dataCreds, Vault: vault,
			Roles: datasources.STS{Client: sts.HTTPClient(datasources.Target{})}, AWS: cfg.dataAWS, Log: dataEvents}
		if cfg.mock {
			iglooRecords.Data.Roles = mockRoles{}
			iglooRecords.Data.AWS = mockAWS
		}
		dataBroker = iglooRecords.Data
		if cfg.hosts != nil {
			iglooRecords.Drives = &datasources.Drives{Hosts: cfg.hosts, Broker: dataBroker}
			if fake, ok := pve.(*proxmox.Fake); ok && cfg.hostFake != nil {
				cfg.hostFake.Versions = map[string]string{proxmox.FakeNode: mockOldRelease, "pve-mock-2": mockOldRelease}
				cfg.hostFake.OnBind = mockBinds(fake)
				cfg.hostFake.OnDocker = func(d hostapi.Docker) error { return fake.SetDocker(d.VMID, d.On) }
				cfg.hostFake.OnAdopt = func(node string, a hostapi.Adopt) error { return fake.Adopt(a.VMID, node) }
				cfg.hostFake.Snapshots = mockSavePoints(fake)
				cfg.hostFake.Scan = mockTemplateScan
				mockGPUs(cfg.hostFake, fake)
				if err := iglooRecords.TendGPUs(ctx); err != nil { // so that the demo's igloos need not wait for the first look
					return err
				}
			}
		}
		var pvePool, storage string
		if err := errors.Join(config.Decode("cluster.pve_pool", &pvePool), config.Decode("cluster.pve_storage", &storage)); err != nil {
			return err
		}
		if cfg.mock {
			if err := registerMockTemplate(ctx, pool); err != nil {
				return err
			}
			if err := seedMockRuntimes(ctx, pool); err != nil {
				return err
			}
		}
		// Igloos enrol and fetch credentials on the internal listener (spec §12.3).
		if len(iglooNet.Servers) > 0 && !cfg.mock {
			if err := ownAddress(iglooNet.Servers); err != nil {
				return err
			}
		}
		internal, err := listenInternal(ctx, pool, cfg.keys, cfg.mock, iglooNet.Internal)
		if err != nil {
			return err
		}
		internalSrv, internalHandler := internalapi.New(iglooRecords)
		runtimeStore := runtimes.New(pool)
		internalSrv.Artifact = func(ctx context.Context, sha256 string) (string, error) {
			var dir string
			if err := config.Decode("runtimes.store_dir", &dir); err != nil {
				return "", err
			}
			return runtimeStore.Artifact(ctx, dir, sha256)
		}
		internalSrv.Release = releaseProgram(iglooRecords.Updates)
		jobsSvc = newJobs(pool, config, iglooRecords, ents, auditLog, notices)
		internalSrv.Job = jobReport(iglooRecords, jobsSvc)
		commands.Igloos = iglooRecords
		internalSrv.Commands = commands.Take
		go func() {
			if err := serve(ctx, internal, internalHandler); err != nil {
				slog.Error("the internal listener stopped", "event", "server.internal_listener_stopped", "error", err.Error())
			}
		}()
		// The egress proxy decides what igloos reach outside Iglu (spec §7.5).
		egressLn, err := listenEgress(cfg.mock, iglooNet.Internal)
		if err != nil {
			return err
		}
		usage, connections := &egress.Usage{}, &egress.Connections{}
		logDecision := egress.DecisionLog(api.NewLogger(egressLogs), consoleLogRate)
		proxy := &egress.Proxy{Igloo: egress.Lookup(store.New(pool), config, ents, dataCheck.Proxied, noMicrosoft), Denied: egress.AuditDenied(auditLog), Usage: usage,
			Decided: func(ig egress.Igloo, host string, port int, reason string) {
				logDecision(ig, host, port, reason)
				connections.Decided(ig, host, port, reason)
				if slug := ig.Rules.Source(host, port); slug != "" {
					dataEvents.Proxied(ig.ID, ig.Owner, slug, host, port, reason)
				}
			},
			Limits: egressLimits(config), Never: neverProxied(iglooNet)}
		if cfg.demo == "1" {
			demoUpstream(ctx, proxy)
			go runDemoTraffic(ctx, pool, proxy)
		}
		openData = proxy.OpenData
		dataActivity := datasources.NewActivity(pool, dataCheck)
		dataActivity.Log = dataEvents
		writeUsage := egress.WriteUsage(store.New(pool))
		flushUsage := usage.Flush(func(ctx context.Context, rows []egress.UsageRow) error {
			if err := writeUsage(ctx, rows); err != nil {
				return err
			}
			return dataActivity.FromProxy(ctx, rows) // what went to proxied data sources (§8.7)
		})
		go monitor.Every(ctx, "egress-connections", time.Minute, nil, connections.Write(store.New(pool)))
		go func() {
			monitor.Every(ctx, "egress-usage", time.Minute, nil, flushUsage)
			// shortcut: the last minute's counts on the way out, best effort: nothing waits for it, so the pool may close first and lose them.
			last, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := flushUsage(last); err != nil {
				slog.Error("egress: the last usage flush failed", "event", "egress.usage_flush_failed", "error", err.Error())
			}
		}()
		// Open connections end within half a minute once they are no longer allowed.
		go monitor.Every(ctx, "egress-recheck", 30*time.Second, nil, proxy.Recheck)
		monitor.Register("egress")
		go func() {
			monitor.Up("egress", true)
			err := serve(ctx, egressLn, proxy)
			monitor.Up("egress", false)
			if err != nil {
				slog.Error("the egress proxy stopped", "event", "egress.proxy_stopped", "error", err.Error())
			}
		}()
		provisioner := igloos.NewProvisioner(iglooRecords, iglooNet, pvePool, storage)
		iglooRecords.Enrolled = provisioner.Wake
		iglooRecords.Queued = provisioner.Wake
		// Running igloos follow their settings and their owners' entitlements
		// (spec §12.5): every minute, and at once when entitlements or catalogues change.
		iglooRecords.Admins = func(ctx context.Context) ([]string, error) { return access.Holders(ctx, "roles.manage") }
		reconciler := igloos.NewReconciler(iglooRecords, iglooNet, ents, notices)
		reconciler.Data = &datasources.Delivery{Checker: dataCheck, Allowed: dataNetworks(config)}
		if cfg.mock {
			reconciler.Data.Resolve = mockResolve
		}
		reconciler.Hosts = cfg.hosts
		reconciler.Learning = tutorialProgress
		reconciler.Activity = dataActivity
		reconciler.Inside = guests.Inside
		if cfg.hosts != nil {
			reconciler.Flush = func(ctx context.Context, node string, f hostapi.Flows) error {
				h, err := cfg.hosts.For(node)
				if err != nil {
					return err
				}
				return h.FlushFlows(ctx, f)
			}
		}
		if cfg.mock {
			editors.jobs = mockJobs(ctx, pool, internalSrv.Job)
			editors.typed = commands.Take
			iglooRecords.Dial = editors.dial
		} else {
			iglooRecords.Exposed = igloos.Exposed
		}
		iglooRecords.Notices = notices
		provisioner.Beat = func(err error) { monitor.Beat("provisioner", err) }
		// Named now, so /readyz says they have not started while recovery runs.
		monitor.Register("provisioner")
		monitor.Register("reconciler")
		startIgloos = func() {
			if cfg.mock {
				go runMockAgents(ctx, pool, iglooRecords)
			}
			// The queue starts once recovery has run, so recovery never judges
			// an igloo this instance is building.
			go func() {
				recoverIgloos(ctx, iglooRecords)
				// An emergency stop whose server is gone carries on here (spec §15.1).
				go controls.Watch(ctx)
				// Jobs run whether or not anyone is signed in (spec §23.3).
				runJobs(ctx, jobsSvc, monitor)
				// Requests waiting for capacity get in as it frees (spec §5.8, §12.9).
				go monitor.OnLeader(ctx, "admission", 15*time.Second, nil, iglooRecords.AdmitWaiting)
				// Draining nodes move their igloos off one at a time (spec §15.3).
				go monitor.OnLeader(ctx, "drain", 15*time.Second, nil, iglooRecords.DrainNodes)
				// Failed nodes an admin confirmed off have their igloos recovered (spec §15.3).
				go monitor.OnLeader(ctx, "recover", 15*time.Second, nil, iglooRecords.RecoverNodes)
				// Igloos become Proxmox HA resources while ha.auto_recover is on (spec §15.3).
				go monitor.OnLeader(ctx, "ha", 30*time.Second, nil, iglooRecords.SyncHA)
				// The cluster's size and what igloos take of it, every minute (spec §12.9).
				sampled := storage
				if cfg.mock && sampled == "" {
					sampled = proxmox.FakeStorage // mock mode sets no storage; the fake's disks live here
				}
				go monitor.OnLeader(ctx, "capacity-samples", time.Minute, nil, func(ctx context.Context) error {
					return room.Sample(ctx, pve.Resources, sampled, time.Now())
				})
				// What each igloo has and uses, once a minute (spec §14.1). It looks
				// twice as often, so a late tick skips no minute.
				meter.Guests, meter.GPUs = pve.Resources, iglooRecords.GPUUse
				go monitor.OnLeader(ctx, "metering", 30*time.Second, nil, meter.Pass)
				// The cluster's backup jobs follow who may have backups (spec §15.3).
				backups := 10 * time.Minute
				if cfg.mock {
					backups = 15 * time.Second // the fake cluster backs a new igloo up at once
				}
				go monitor.OnLeader(ctx, "backup-jobs", backups, nil, func(ctx context.Context) error {
					return errors.Join(iglooRecords.SyncBackupJobs(ctx), iglooRecords.MeasureBackups(ctx))
				})
				// Igloos and nodes get the agent and iglu-hostd that came with this
				// Iglu, in stages (spec §15.4).
				go monitor.OnLeader(ctx, "updates", igloos.UpdatesEvery, nil, iglooRecords.TendUpdates)
				// Backups picked at random are restored apart from everything else,
				// to see that they work (spec §15.3).
				go monitor.OnLeader(ctx, "restore-drills", igloos.DrillEvery, iglooRecords.DrillWoken(), provisioner.TendDrills)
				// Graphics cards are found on their nodes, split as chosen, and
				// shared ones shared fairly (spec §12.17).
				go monitor.OnLeader(ctx, "gpus", igloos.GPUsEvery, iglooRecords.GPUsWoken(), iglooRecords.TendGPUs)
				// Igloos that people save as team templates are copied, cleaned and
				// scanned (spec §12.16).
				go monitor.OnLeader(ctx, "team-templates", igloos.PublishEvery, iglooRecords.PublishWoken(), provisioner.TendPublishes)
				// People's extensions and dotfiles go into their new igloos, and
				// their editor settings come out of running ones (spec §26.1, §26.2).
				go monitor.OnLeader(ctx, "personal-settings", 15*time.Second, nil, iglooRecords.TendPersonal(make(chan struct{}, 8)))
				// Igloos run the setup steps of the repository they were made from
				// (spec §11.1); what the steps printed is kept for 30 days.
				go monitor.OnLeader(ctx, "igloo-setup", igloos.SetupEvery, iglooRecords.SetupWoken(), iglooRecords.TendSetup)
				go monitor.OnLeader(ctx, "setup-output", time.Hour, nil, iglooRecords.ForgetSetupOutput)
				// Igloos of closed pull requests are stopped and later deleted
				// (spec §11.2); webhooks make it sooner.
				go monitor.OnLeader(ctx, "pr-igloos", igloos.PRsEvery, nil, iglooRecords.TendPRs)
				// Igloos saved for long move to the archive storage, and leave it
				// again after their retention (spec §12.8).
				go monitor.OnLeader(ctx, "archive", igloos.ArchiveEvery, nil, iglooRecords.TendArchive)
				// Save points count against disk quotas (spec §5.8).
				go monitor.OnLeader(ctx, "save-points", 15*time.Minute, nil, reconciler.MeasureSavePoints)
				provisioner.Run(ctx)
				monitor.OnLeader(ctx, "reconciler", time.Minute, reconciler.Woken(), reconciler.Pass)
			}()
		}
	}
	ents.Listening = func(up bool) { monitor.Up("entitlements", up) }
	monitor.Register("entitlements")
	if cfg.auditArchive == "" {
		slog.Warn("AUDIT_ARCHIVE_DIR is not set, so old audit events are kept forever", "event", "audit.archive_unset")
	}
	if cfg.auditFile != "" {
		sink := audit.NewSink(auditLog, cfg.auditFile)
		go func() {
			defer func() { _ = sink.Close() }()
			monitor.Every(ctx, "audit-file", 5*time.Second, nil, func(ctx context.Context) error {
				_, err := sink.Flush(ctx)
				return err
			})
		}()
	}

	// Mock mode signs in its own cast; otherwise each provider is on once
	// its configuration is complete.
	providers := map[identity.Provider]identity.Authenticator{}
	allowedProviders := func() []identity.Provider {
		var allowed []identity.Provider
		var company identity.Provider
		if err := errors.Join(config.Decode("identity.login_providers", &allowed), config.Decode("identity.company_provider", &company)); err != nil {
			// Fail closed: with a setting unreadable, nobody new signs in.
			slog.Error("cannot read the sign-in providers", "event", "settings.read_failed", "error", err.Error())
			return nil
		}
		if !slices.Contains(allowed, company) { // COMPANY_PROVIDER alone at the first start
			allowed = append(allowed, company)
		}
		return allowed
	}
	// The client IDs this server signs people in with; OpenID Connect's can
	// change while it runs.
	var microsoftClient, githubClient string
	sessions.ClientID = func(p identity.Provider) string {
		switch p {
		case identity.Microsoft:
			return microsoftClient
		case identity.GitHub:
			return githubClient
		default:
			return oidcSettings(config).ClientID
		}
	}
	var entraReady, oidcReady api.Check // set when Microsoft sign-in is on, or OpenID Connect has its secret
	var microsoftDirectory *entra.Provider
	// Where people's repositories are listed from (spec §10).
	repoSources := map[string]source.Provider{}
	made := &source.MockMade{}
	var mockPulls *source.MockPulls
	// The Azure DevOps push app (D-169, 5c); nil when it is off.
	var pushApp interface {
		api.PushApp
		identity.PushApp
	}
	var ownGitHub personalGitHub // set at home, where nobody signs in with GitHub
	switch {
	case cfg.home && cfg.mock:
		mockPulls = &source.MockPulls{}
		ownGitHub = mock.GitHubToken{}
		repoSources[source.GitHub] = source.MockProvider{Name: source.GitHub, Prefix: mock.AccessPrefix, Made: made, Pulls: mockPulls, Owner: mock.HomeLogin}
	case cfg.home:
		ownGitHub = github.NewToken("")
		repoSources[source.GitHub] = source.NewGitHub(source.GitHubConfig{Personal: true})
	case cfg.mock:
		mockPulls = &source.MockPulls{}
		if !noMicrosoft {
			pushApp = mock.PushApp{}
			providers[identity.Microsoft] = mock.IdP(identity.Microsoft)
			repoSources[source.AzureDevOps] = source.MockProvider{Name: source.AzureDevOps, Prefix: mock.AccessPrefix, Made: made, Pulls: mockPulls}
		}
		providers[identity.GitHub] = mock.IdP(identity.GitHub)
		providers[identity.OIDC] = mock.OIDC{Issuer: func() string { return oidcSettings(config).Issuer }}
		repoSources[source.GitHub] = source.MockProvider{Name: source.GitHub, Prefix: mock.AccessPrefix, Made: made, Pulls: mockPulls}
	default:
		var tenant, pushClient string
		var githubOrgs, adoOrgs []string
		if err := errors.Join(
			config.Decode("source.ado_orgs", &adoOrgs),
			config.Decode("identity.entra_tenant_id", &tenant), config.Decode("identity.entra_client_id", &microsoftClient),
			config.Decode("identity.entra_push_client_id", &pushClient),
			config.Decode("identity.github_client_id", &githubClient), config.Decode("identity.github_orgs", &githubOrgs),
		); err != nil {
			return err
		}
		switch entraCfg, missing := entraConfig(tenant, microsoftClient, cfg.entraClientSecret, cfg.baseURL); len(missing) {
		case 0:
			entraCfg.AzureDevOps = len(adoOrgs) > 0
			microsoft := entra.New(entraCfg)
			providers[identity.Microsoft] = microsoft
			microsoftDirectory = microsoft
			entraReady = cached(5*time.Minute, microsoft.Ready)
			if entraCfg.AzureDevOps {
				repoSources[source.AzureDevOps] = source.NewAzureDevOps(source.AzureDevOpsConfig{Orgs: adoOrgs})
			}
			slog.Info("Microsoft sign-in is on", "event", "auth.microsoft_config", "tenant", tenant, "redirect_uri", entraCfg.RedirectURL, "azure_devops_orgs", strings.Join(adoOrgs, ", "))
			switch {
			case pushClient == "":
				slog.Info("Azure DevOps push is off: identity.entra_push_client_id is not set", "event", "auth.ado_push_config")
			case cfg.entraPushClientSecret == "" || !entraCfg.AzureDevOps:
				slog.Warn("Azure DevOps push is off: it needs IGLU_ENTRA_PUSH_CLIENT_SECRET and source.ado_orgs", "event", "auth.ado_push_config")
			default:
				pushApp = entra.NewPushApp(entra.Config{
					TenantID: tenant, ClientID: pushClient, ClientSecret: cfg.entraPushClientSecret,
					RedirectURL: cfg.baseURL + "/auth/ado-push/callback",
				})
				slog.Info("Azure DevOps push is on", "event", "auth.ado_push_config", "redirect_uri", cfg.baseURL+"/auth/ado-push/callback")
			}
		case 3:
			slog.Info("Microsoft sign-in is off: it is not configured", "event", "auth.microsoft_config")
		default:
			slog.Warn("Microsoft sign-in is off: its configuration is incomplete", "event", "auth.microsoft_config", "missing", strings.Join(missing, ", "))
		}
		switch githubCfg, missing := githubConfig(githubClient, cfg.githubClientSecret, githubOrgs, cfg.baseURL); len(missing) {
		case 0:
			providers[identity.GitHub] = github.New(githubCfg)
			repoSources[source.GitHub] = source.NewGitHub(source.GitHubConfig{Orgs: githubOrgs})
			slog.Info("GitHub sign-in is on", "event", "auth.github_config", "orgs", strings.Join(githubOrgs, ", "), "redirect_uri", githubCfg.RedirectURL)
		case 3:
			slog.Info("GitHub sign-in is off: it is not configured", "event", "auth.github_config")
		default:
			slog.Warn("GitHub sign-in is off: its configuration is incomplete", "event", "auth.github_config", "missing", strings.Join(missing, ", "))
		}
		// Its settings are read at each use, so an admin sets it up and tests
		// it without a restart (extension spec §34.5).
		firm := openid.New(func() openid.Settings { return oidcSettings(config) }, cfg.oidcClientSecret, cfg.baseURL+"/auth/callback/oidc")
		providers[identity.OIDC] = firm
		if cfg.oidcClientSecret != "" {
			keys := cached(5*time.Minute, firm.Ready)
			oidcReady = func(ctx context.Context) error {
				if !slices.Contains(allowedProviders(), identity.OIDC) {
					return nil // nobody signs in with it yet
				}
				return keys(ctx)
			}
		}
	}

	// Every provider that signs people in also checks on them afterwards.
	refreshers := map[identity.Provider]identity.Refresher{}
	for name, provider := range providers {
		if r, ok := provider.(identity.Refresher); ok {
			refreshers[name] = r
		}
	}
	if ownGitHub != nil {
		refreshers[identity.GitHub] = ownGitHub
		connections = &api.Connections{Managed: os.Getenv("IGLU_PVE_TOKEN_SECRET") != "", Look: lookAtProxmox, SaveProxmox: homeProxmox(pool, homeSvc, cfg.mock, config.Decode), Restart: again, GitHub: ownGitHub.Profile}
		if cfg.mock {
			connections.Look = mockLook
		}
	}
	if iglooRecords != nil && iglooRecords.Data != nil {
		iglooRecords.Data.Tokens = entraTokens{sessions, refreshers}
	}
	// Invitations not found in the directory yet are looked up again daily
	// (spec §4.2).
	directory := inviteDirectory(cfg.mock, microsoftDirectory, entraTokens{sessions, refreshers}, config, firmDirectory)
	// Started once privacySvc.DeleteIgloo is set, which it reads.
	go monitor.OnLeader(ctx, "privacy-erasures", 5*time.Minute, nil, privacySvc.FinishErasures)
	go monitor.OnLeader(ctx, "invitation-lookups", time.Hour, nil, func(ctx context.Context) error {
		_, err := invites.RetryLookups(ctx, directory, auditLog)
		return err
	})
	refreshCtx, stopRefresh := context.WithCancel(ctx)
	refreshed := make(chan struct{})
	go func() {
		defer close(refreshed)
		// Due accounts are checked every minute, so each is asked about
		// once an interval and the work is spread out.
		monitor.Every(refreshCtx, "token-refresh", time.Minute, nil, func(ctx context.Context) error {
			got, err := sessions.RefreshDue(ctx, refreshers, tokenRefresh)
			if got != (identity.RefreshResult{}) {
				slog.InfoContext(ctx, "token refresh", "event", "identity.refresh_pass", "checked", got.Checked, "revoked", got.Revoked,
					"suspended", got.Suspended, "failed", got.Failed, "skipped", got.Skipped)
			}
			return err
		})
	}()
	// However the server stops, an account being checked is finished first,
	// or the new token its provider just issued would be lost.
	defer func() {
		stopRefresh()
		<-refreshed
	}()

	repos := source.New(repoSources, repoTokens(sessions, refreshers), ents)
	if pushApp != nil {
		repos.PushTokens = func(ctx context.Context, userID, _ string) (string, error) {
			token, err := sessions.PushToken(ctx, pushApp, userID)
			if errors.Is(err, identity.ErrNoToken) {
				return "", fmt.Errorf("%w: %w", source.ErrSignIn, err)
			}
			return token, err
		}
	}
	if pushApp != nil {
		repos.ManageTokens = func(ctx context.Context, userID, _ string) (string, error) {
			token, err := sessions.ManageToken(ctx, pushApp, userID)
			if errors.Is(err, identity.ErrNoToken) {
				return "", fmt.Errorf("%w: %w", source.ErrSignIn, err)
			}
			return token, err
		}
	}
	// Uploaded starters, sealed with the platform keyring (spec §10.1).
	starterArchives := projects.NewArchives(pool, cfg.keys)
	repoTemplates := projects.NewTemplates(pool)
	repoTemplates.Archives = starterArchives
	go monitor.OnLeader(ctx, "starter-archives", time.Hour, nil, func(ctx context.Context) error {
		gone, err := starterArchives.Purge(ctx)
		if err != nil {
			return err
		}
		for _, ref := range gone {
			if err := auditLog.Write(ctx, audit.Event{Action: "repo_template.archive_purge", Outcome: audit.Success, Details: map[string]any{"ref": ref}}); err != nil {
				return err
			}
		}
		return nil
	})
	if iglooRecords != nil {
		iglooRecords.Repos = repos
		starters := projects.New(pool)
		starters.Archives = starterArchives
		iglooRecords.Starters = starters
	}
	startIgloos()
	branchGuard := &projects.BranchGuard{Projects: projects.New(pool), Protections: projects.NewProtections(pool), Audit: auditLog,
		Providers: branchProtectors(config, vault, cfg.githubAppKeyFile)}
	if cfg.mock {
		branchGuard.Providers = mockProtectors(config)
	}
	go monitor.OnLeader(ctx, "branch-protection", 15*time.Second, nil, branchGuard.Tick)

	ln, err := listen()
	if err != nil {
		return err
	}
	if homeSvc != nil {
		ln = homeSvc.Listener(ln)
	}
	slog.Info("listening", "event", "server.listening", "addr", ln.Addr().String())
	checks := map[string]api.Check{
		"database":   func(ctx context.Context) error { return store.Primary(ctx, pool) },
		"migrations": func(ctx context.Context) error { return store.CheckMigrations(ctx, pool) },
	}
	if pve != nil {
		checks["proxmox"] = proxmoxReady(pve)
	}
	if entraReady != nil {
		checks["entra"] = entraReady
	}
	if oidcReady != nil {
		checks["oidc"] = oidcReady
	}
	checks["workers"] = monitor.Check
	workspaces = workspace.New(pool, sessions, cfg.workspace)
	workspaces.ClientIP = api.ClientIP
	workspaces.Record = func(ctx context.Context, e audit.Event) error { return auditLog.Write(ctx, e) }
	go monitor.Every(ctx, "workspace-sessions", time.Minute, nil, workspaces.EndSessions)
	workspaces.CheckFile = downloadRequests.CheckDirect
	letGuestsIn(workspaces, guests, shares)
	if iglooRecords != nil {
		workspaces.Person, workspaces.Linked = iglooRecords.Person, iglooRecords.Linked
	}
	workspaces.Hosting = func(ctx context.Context, userID string) bool {
		held, err := ents.For(ctx, userID)
		if err != nil {
			slog.ErrorContext(ctx, "entitlements unknown; port preview refused", "event", "entitlements.unknown", "error", err.Error())
			return false
		}
		return string(held["hosting.enabled"].Value) == "true"
	}
	sites.Barred = func(ctx context.Context, owner, viewer string, ids ...string) (bool, error) {
		on := make([]barriers.Resource, len(ids))
		for i, id := range ids {
			on[i] = barriers.Resource{Kind: barriers.Site, ID: id}
		}
		return barredFor(ctx, barrierSvc, access, viewer, owner, on...)
	}
	sites.Blocked = siteBlocked(pool, barrierSvc, auditLog)
	// A review takes a firm-wide site back to private; reviews start once
	// sites are there to narrow.
	reviews.NarrowSite = func(ctx context.Context, actor, id, reason string) error {
		return sites.Narrow(ctx, audit.Actor{UserID: actor}, id, "private", nil, reason)
	}
	if iglooRecords != nil {
		reviews.DeleteTemplate = func(ctx context.Context, actor, id string) error {
			return iglooRecords.DeleteTeamTemplate(ctx, id, "", igloos.TemplateManager{Person: actor, All: true}, audit.Event{Actor: audit.Actor{UserID: actor}})
		}
	}
	go monitor.OnLeader(ctx, "access-reviews", 15*time.Minute, nil, accessreviews.Sweeper{Reviews: reviews, Notify: notices, Holders: func(ctx context.Context, p string) ([]string, error) {
		return access.Holders(ctx, roles.Permission(p))
	}}.Once)
	siteEdge := newEdge(ctx, cfg, sites, sessions, iglooRecords, monitor, edgeLogs)
	tunnels := newTunnels(ctx, pool, siteEdge, iglooRecords, auditLog, monitor)
	desktops, err := newDesktops(ctx, cfg, pool, config.Decode, iglooRecords, tunnels, workspaces, sessions, downloadRequests, auditLog, monitor)
	if err != nil {
		return err
	}
	// What changes in the database, through any server, is acted on at once
	// (spec §15.3): signing out or losing access closes what a person has open.
	var changed, checked workers.Bell
	ents.Changed = onChange(monitor, relay, sites, &changed)
	go ents.Run(ctx)
	go onSettled(ctx, &changed, workspaces.Recheck, checked.Ring, func() {
		if tunnels != nil {
			tunnels.Recheck()
		}
		monitor.Wake("tunnels")
		monitor.Wake("egress-recheck")
	})
	shareConsole(ctx, monitor, liveConsole, slices.Collect(maps.Values(rings)))
	catalogue := runtimes.New(pool)
	catalogue.Scanner = scanRuntime
	if cfg.mock {
		workspaces.Upstream = func(ig store.Igloo, v workspace.Visitor) http.Handler { return editors.page(ig, v) }
		if err := errors.Join(mockRuntimeImports(ctx, config, catalogue), seedMockEncryption(ctx, encryption, config.Decode)); err != nil {
			return err
		}
	}
	go monitor.OnLeader(ctx, "storage-check", 10*time.Minute, nil, encryption.Watch)
	go monitor.OnLeader(ctx, "download-sweep", 5*time.Minute, nil, downloadRequests.Sweep)
	exporter := &configio.Exporter{Keys: signingKeys(pool, cfg.keys, config, vault), Settings: config, Policies: policies.New(pool),
		Versions: changeRequests, Groups: memberships, Roles: access, Pool: pool, Now: time.Now,
		EgressSets: egress.NewSets(pool), Registries: packages.NewRegistries(pool), Profiles: packages.NewProfiles(pool),
		CABundles: packages.NewCABundles(pool), Secrets: secrets.NewCatalog(pool), DataSources: dataCatalog, Reviews: reviews, Audit: auditLog, Archives: projects.NewArchives(pool, cfg.keys), Entitlements: ents, Pending: invites}
	// The demo story (spec §30) needs the services above.
	switch {
	case cfg.demo == "fresh":
		if err := seedDemoFresh(ctx, pool); err != nil {
			return err
		}
	case cfg.demo == demoOIDC:
		if err := seedDemoOIDC(ctx, pool, cmp.Or(oidcSettings(config).Issuer, mock.MockIssuer)); err != nil {
			return err
		}
	case cfg.demo == demoHome && iglooRecords != nil:
		if err := errors.Join(room.Sample(ctx, pve.Resources, proxmox.FakeStorage, time.Now()), seedDemoHome(ctx, pool, homeSvc, iglooRecords)); err != nil {
			return err
		}
	case cfg.demo == "1" && iglooRecords != nil:
		// Sampled now, or the demo's igloos queue until the first sample.
		if err := room.Sample(ctx, pve.Resources, proxmox.FakeStorage, time.Now()); err != nil {
			return err
		}
		finish, err := seedDemo(ctx, demo{pool: pool, igloos: iglooRecords, sites: sites, access: access, jobs: jobsSvc})
		if err != nil {
			return err
		}
		if finish != nil {
			go func() {
				if err := finish(ctx); err != nil && ctx.Err() == nil {
					slog.Error("the demo story was not finished", "event", "mock.demo_failed", "error", err.Error())
				}
			}()
		}
		if err := writeDemoBundle(ctx, exporter, "deploy/demo"); err != nil {
			slog.Warn("the demo configuration bundle was not written", "event", "mock.demo_bundle_failed", "error", err.Error())
		}
	}
	// The nightly configuration backup (spec §13.4), when a folder is set.
	go monitor.OnLeader(ctx, "config-backup", 15*time.Minute, nil, func(ctx context.Context) error {
		var dir string
		keep := 90
		if err := config.Decode("configio.backup_path", &dir); err != nil {
			return err
		}
		if err := config.Decode("configio.backup_retention_days", &keep); err != nil {
			return err
		}
		// A clean-up that fails must not cost the night's backup.
		if err := exporter.DropStaleImports(ctx); err != nil {
			slog.ErrorContext(ctx, "old import dry runs not dropped", "event", "config.import_cleanup_failed", "error", err.Error())
		}
		path, err := exporter.BackUpDaily(ctx, dir, keep)
		if path != "" {
			slog.Info("configuration backed up", "event", "config.backup", "path", path)
		}
		return err
	})
	if homeSvc != nil {
		go monitor.OnLeader(ctx, "home-backup", 15*time.Minute, nil, homeBackup(homeSvc, auditLog, notices))
	}
	// Configuration as code (spec §13.4), when a repository is set.
	var gitHost configio.GitHost
	if cfg.mock {
		var err error
		if gitHost, err = mockConfigRepo(ctx, config); err != nil {
			return err
		}
	} else {
		gitHost = configio.NewGit(&http.Client{})
	}
	configGit := &configio.GitSync{Exporter: exporter, Host: gitHost, Repo: configRepo(config, vault)}
	go monitor.OnLeader(ctx, "config-git", 30*time.Second, nil, configGit.Tick)
	statusStore := status.NewStore(pool)
	statusNow := statusPage(pve, health, checks, statusStore, controls, cfg.baseURL)
	// Each minute counts towards the page's 90 days of history (spec §19.6).
	go monitor.OnLeader(ctx, "status-history", 10*time.Second, nil, statusStore.EachMinute(time.Now, statusNow.Current))
	// The static copy outlives an outage of Iglu (spec §19.6).
	go monitor.OnLeader(ctx, "status-export", time.Minute, nil, func(ctx context.Context) error {
		var dir string
		if err := config.Decode("status.static_export_path", &dir); err != nil || dir == "" {
			return err
		}
		// Without the database the page has no posts or history, and iglu-admin
		// posts into the copy itself: the last good copy stays.
		if err := pool.Ping(ctx); err != nil {
			return err
		}
		st, err := statusNow.Current(ctx)
		if err != nil {
			return err
		}
		return status.Export(dir, st, cfg.baseURL)
	})
	// Pooled quotas are sampled for the group page's history and the anomaly rule about them (spec §5.8).
	pools := quotas.New(pool)
	go monitor.OnLeader(ctx, "quota-samples", 5*time.Minute, nil, func(ctx context.Context) error {
		return pools.Sample(ctx, time.Now())
	})
	// The anomaly rules run every minute; what they do can take longer (spec §17.3).
	alertSvc := newAlerts(cfg, pool, config, auditLog, notices, access, barrierSvc, pools, controls, iglooRecords)
	go monitor.OnLeader(ctx, "anomaly-rules", time.Minute, nil, alertSvc.Pass)
	go monitor.OnLeader(ctx, "anomaly-actions", 15*time.Second, nil, alertSvc.Act)
	go monitor.OnLeader(ctx, "alert-webhook", 15*time.Second, nil, alertSvc.Send)
	sshAddress, sshStopped, err := startSSHGateway(ctx, cfg, pool, tunnels, iglooRecords, auditLog, monitor)
	if err != nil {
		return err
	}
	finder := search.New(pool)
	finder.Home = cfg.home
	app := api.New(api.Config{
		Status:      statusNow,
		StatusStore: statusStore,
		Ops:         controls,
		Checks:      checks,
		Leaving:     leaving,
		Workers:     monitor,
		Servers:     server,
		ServerCount: func() int {
			if cfg.demo == "1" {
				return 1 // the demo's second server answers nobody
			}
			return len(server.Known())
		},
		Metrics:        metrics.New(metricsState(pool, iglooRecords, pools, room, func() capacity.Limits { return capacity.LimitsFrom(config) }, monitor, checks)).Handler(),
		MetricsAccess:  cfg.metrics,
		TrustedProxies: func() []netip.Prefix { return trustedProxies(config) },
		UI:             webui.Files(),
		Identity:       sessions,
		Home:           homeSvc,
		Connections:    connections,
		CLITokens:      cliTokens,
		Keys:           cfg.keys,
		SSHKeys:        sshgate.NewKeys(pool),
		SSHGateway:     sshAddress,
		Tunnels:        tunnels,
		Desktops:       desktops,
		BaseURL:        cfg.baseURL,
		Roles:          access,
		Settings:       config,
		Environment:    api.Environment(getenv),
		Groups:         memberships,
		Quotas:         pools,
		Capacity:       room,
		Policies:       policies.New(pool),
		EgressSets:     egress.NewSets(pool), NamingRules: naming.NewRules(pool), RepoLocations: projects.NewLocations(pool), BranchProtections: branchGuard.Protections, BranchGuard: branchGuard, RepoTemplates: repoTemplates, Projects: projects.New(pool),
		Barriers:   barrierSvc,
		Registries: packages.NewRegistries(pool),
		Unreachable: func(ctx context.Context, host string) string {
			// The demo and its browser tests use Iglu itself as a registry.
			if a, err := netip.ParseAddr(host); cfg.mock && (host == "localhost" || err == nil && a.IsLoopback()) {
				return ""
			}
			networks, err := egress.Networks(config, "network.internal_service_cidrs")
			if err != nil {
				return ""
			}
			return egress.Unreachable(ctx, nil, host, networks, neverProxied(iglooNet))
		},
		DataSources:     dataCatalog,
		DataAccess:      dataAccess,
		DataCredentials: dataCreds,
		DataBroker:      dataBroker,
		CABundles:       packages.NewCABundles(pool),
		SecretsCatalog:  secrets.NewCatalog(pool),
		PersonalSecrets: secrets.NewPersonal(pool, cfg.keys),
		Profiles:        packages.NewProfiles(pool),
		CodeQuality:     codequality.NewProfiles(pool),
		DLPPatterns:     downloads.NewPatterns(pool),
		Downloads:       downloadRequests,
		AIProviders:     aiProviders,
		Tickets:         tickets,
		Problems:        reports.New(pool, api.Version()),
		Learning:        tutorialProgress,
		Search:          finder,
		Pending:         invites,
		Privacy:         privacySvc,
		Directory:       directory,
		SCIM:            firmDirectory,
		Runtimes:        catalogue,
		Overrides:       overrides.New(pool),
		Changes:         changeRequests,
		AccessRequests:  requests,
		AccessReviews:   reviews,
		ForensicDir:     forensicDir(cfg.mock, getenv),
		Encryption:      encryption,
		Export:          exporter,
		ConfigGit:       configGit,
		Audit:           auditLog,
		Igloos:          iglooRecords,
		Source:          repos,
		PushApp:         pushApp,
		WebhookSecret:   webhookSecrets(config, vault),
		MockPulls:       mockPulls,
		MockTickets:     mockTickets,
		Notify:          notices,
		PlatformLogs:    platformLogs,
		EgressLogs:      egressLogs,
		DataLogs:        dataLogs,
		EdgeLogs:        edgeLogs,
		OpenData:        func(igloo string) map[string]int { return server.OpenData(openData(), igloo) },
		Entitlements:    ents,
		StepUpWindow:    func() time.Duration { return durationSetting(config, "identity.step_up_window", 10*time.Minute) },
		Providers:       providers, AllowedProviders: allowedProviders,
		Workspace:     workspaces,
		Hosting:       sites,
		Sharing:       shares,
		Collab:        guests,
		Jobs:          jobsSvc,
		Commands:      commands,
		Metering:      meter,
		Alerts:        alertSvc,
		Live:          liveConsole,
		AccessChanged: checked.Heard,
		Done:          ctx.Done(),
		Mock:          cfg.mock,
		InsecureDev:   cfg.insecureDev,
		NoMicrosoft:   noMicrosoft,
	})
	workspaces.Supports = app.SupportsWorkspace
	// Who directory sync put on both sides of a barrier, and what one cuts off
	// that was shared before (spec §5.9).
	go monitor.OnLeader(ctx, "barrier-report", 15*time.Minute, nil, app.ReportBarriers)
	tickets.Decide, tickets.Solved = app.DecideByTicket, app.ProblemSolved
	go monitor.OnLeader(ctx, "ticketing", ticketing.PassEvery, nil, tickets.Pass)
	server.Report = func() servers.Report {
		return servers.Report{Workers: monitor.List(), Sessions: browserSessions(workspaces.OpenSessions()), OpenData: openData(), Denied: egressDenied()}
	}
	defer runServer(ctx, server)()
	if cfg.demo == "1" {
		// A second server, so the demo shows two: it only says that it runs.
		second := servers.New(pool, api.Version())
		second.Host, second.Follower = server.Host+"-2", true
		defer runServer(ctx, second)()
	}
	// Workspace hosts never reach the API's routes, only the edge of its
	// middleware: request ID, access log, recovery, rate limit (spec §20).
	edge := api.Edge(workspaces, workspaceRatePerMinute, func() []netip.Prefix { return trustedProxies(config) })
	// Sites come in on the same listener and go by Host header (spec §24.1).
	sitesEdge := api.Edge(siteEdge, siteRatePerMinute, func() []netip.Prefix { return trustedProxies(config) })
	if cfg.shortNameAddr != "" {
		go func() {
			if err := listenShortNames(ctx, cfg.shortNameAddr, siteEdge); err != nil {
				slog.Error("the short-name listener stopped", "event", "hosting.short_names_failed", "error", err.Error())
			}
		}()
	}
	for _, own := range portListeners {
		go func() {
			if err := serve(ctx, own, cfg.workspace.Ports.Handler(edge, sitesEdge)); err != nil {
				slog.ErrorContext(ctx, "a port for igloos stopped", "event", "home.port_stopped", "addr", own.Addr().String(), "error", err.Error())
			}
		}()
	}
	err = serve(ctx, ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, _, _, ok := workspaces.Route(r); ok {
			edge.ServeHTTP(w, r)
			return
		}
		if siteEdge.Owns(r) {
			sitesEdge.ServeHTTP(w, r)
			return
		}
		app.ServeHTTP(w, r)
	}))
	if ctx.Err() != nil {
		sshStopped()
	}
	return err
}

// leaveIn is how long a server still serves once it was asked to stop: a load
// balancer that looks every 5 seconds has refused it three times by then
// (docs/admin/high-availability.md).
const leaveIn = 20 * time.Second

// leave returns a context that ends when asked does, or, while other servers
// can take over, d later (spec §15.4 "the load balancer drains it"). leaving
// says that it is about to.
func leave(asked context.Context, others func() bool, d time.Duration) (ctx context.Context, leaving func() bool) {
	ctx, end := context.WithCancel(context.WithoutCancel(asked))
	context.AfterFunc(asked, func() {
		defer end()
		if others() {
			slog.Info("this server stops once the load balancer has seen it leave", "event", "server.leaving", "seconds", d.Seconds())
			time.Sleep(d)
		}
	})
	return ctx, func() bool { return asked.Err() != nil }
}

// runServer joins the Iglu servers that share the database. The function it
// returns leaves them: another takes over the lead at once.
func runServer(ctx context.Context, server *servers.Server) (leave func()) {
	ctx, stop := context.WithCancel(ctx)
	left := make(chan struct{})
	go func() {
		defer close(left)
		server.Run(ctx)
	}()
	return func() {
		stop()
		<-left
	}
}

// workspaceRatePerMinute caps requests per address to workspace hosts. Opening
// code-server loads a few hundred files, so it is well above the API's limit.
const workspaceRatePerMinute = 3000

// repoTokens acts as a person at a source provider with the account they
// signed in with there: GitHub for GitHub; Azure DevOps joins with its own
// provider (STATUS row 15b).
func repoTokens(sessions *identity.Service, refreshers map[identity.Provider]identity.Refresher) source.Tokens {
	accounts := map[string]identity.Provider{source.GitHub: identity.GitHub, source.AzureDevOps: identity.Microsoft}
	return func(ctx context.Context, userID, provider string) (string, error) {
		token, err := sessions.AccessToken(ctx, refreshers, userID, accounts[provider])
		if errors.Is(err, identity.ErrNoToken) || errors.Is(err, identity.ErrRevoked) {
			return "", fmt.Errorf("%w: %w", source.ErrSignIn, err)
		}
		return token, err
	}
}

// barredFor says whether an information barrier stands between actor and
// other (spec §5.9). Holders of barriers.exempt are never stopped.
func barredFor(ctx context.Context, b *barriers.Service, access *roles.Service, actor, other string, on ...barriers.Resource) (bool, error) {
	held, err := access.Effective(ctx, actor, true)
	if err != nil || slices.Contains(held.Names(), "barriers.exempt") {
		return false, err
	}
	stop, err := b.Check(ctx, actor, other, on...)
	return stop != nil, err
}

// siteBlocked records an attempt a barrier stopped at a hosted site or a
// share, as the API records its own: an event, which an anomaly rule counts,
// and an audit record (spec §5.9, §17). A failure is logged: the attempt is
// refused either way.
func siteBlocked(pool *pgxpool.Pool, b *barriers.Service, log *audit.Log) func(ctx context.Context, actor, other, purpose string) {
	return func(ctx context.Context, actor, other, purpose string) {
		ctx = context.WithoutCancel(ctx) // a dropped connection must not lose the record
		err := func() error {
			stop, err := b.Check(ctx, actor, other)
			if err != nil || stop == nil {
				return err
			}
			if err := b.Stopped(ctx, stop, actor, other, purpose); err != nil {
				return err
			}
			var id pgtype.UUID
			if err := id.Scan(actor); err != nil {
				return err
			}
			named, err := store.New(pool).UserNames(ctx, []pgtype.UUID{id})
			if err != nil || len(named) == 0 {
				return err
			}
			return log.Write(ctx, audit.Event{Actor: audit.Actor{UserID: actor, Display: named[0].Name}, Action: "barrier.blocked",
				TargetType: "barrier", TargetID: stop.BarrierID, Outcome: audit.Denied,
				Details: map[string]any{"mode": stop.Mode, "other": other, "purpose": purpose}})
		}()
		if err != nil {
			slog.ErrorContext(ctx, "a stopped barrier attempt was not recorded", "event", "barrier.record_failed", "error", err.Error())
		}
	}
}

// alertBrokenChain tells everyone who reads the audit log or handles alerts
// that the nightly check found the chain broken (spec §21, §22).
func alertBrokenChain(access *roles.Service, notices *notify.Service) func(context.Context, int64) {
	return func(ctx context.Context, at int64) {
		var to []string
		for _, p := range []roles.Permission{"audit.read", "alerts.read"} {
			got, err := access.Holders(ctx, p)
			if err != nil {
				slog.Error("cannot list who to alert", "event", "notify.recipients_failed", "permission", string(p), "error", err.Error())
			}
			to = append(to, got...)
		}
		slices.Sort(to)
		_, err := notices.Send(ctx, slices.Compact(to), notify.Notice{
			Kind:  notify.AuditChainBroken,
			Title: "The audit chain is broken",
			Body:  fmt.Sprintf("The nightly check found event #%d changed or missing. Events from there on may have been altered.", at),
			Link:  "/admin/audit",
		})
		if err != nil {
			slog.Error("audit chain alert not sent", "event", "notify.audit_alert_failed", "error", err.Error())
		}
	}
}

// oidcSettings reads the OpenID Connect settings. Unreadable ones count as
// not set, so nobody signs in with half of them.
func oidcSettings(config *settings.Service) openid.Settings {
	now, err := openid.Read(config.Decode)
	if err != nil {
		slog.Error("cannot read the OpenID Connect settings", "event", "settings.read_failed", "error", err.Error())
	}
	return now
}

// sessionTimeouts reads the session lifetime and idle timeout. If a setting
// cannot be read its built-in default applies, which is the strict side: an
// unreadable value must never make sessions last longer.
func sessionTimeouts(config *settings.Service) (lifetime, idle time.Duration) {
	return durationSetting(config, "identity.session_lifetime", 8*time.Hour), durationSetting(config, "identity.session_idle_timeout", 30*time.Minute)
}

// durationSetting reads a duration setting, or fallback (its built-in
// default) if it cannot be read.
func durationSetting(config *settings.Service, key string, fallback time.Duration) time.Duration {
	var text string
	err := config.Decode(key, &text)
	if err == nil {
		var d time.Duration
		if d, err = time.ParseDuration(text); err == nil {
			return d
		}
	}
	slog.Error("cannot read a setting; using the default", "event", "settings.read_failed", "key", key, "error", err.Error())
	return fallback
}

// adminSessionLifetime reads admins.admin_session_hours. If it cannot be
// read, its built-in default applies.
func adminSessionLifetime(config *settings.Service) time.Duration {
	hours := 4
	if err := config.Decode("admins.admin_session_hours", &hours); err != nil {
		slog.Error("cannot read a session setting; using the default", "event", "settings.read_failed", "key", "admins.admin_session_hours", "error", err.Error())
		return 4 * time.Hour
	}
	return time.Duration(hours) * time.Hour
}

// trustedProxies reads system.trusted_proxy_cidrs. If it cannot be read, no
// proxy is trusted: Iglu then uses the peer address, which cannot be forged.
func trustedProxies(config *settings.Service) []netip.Prefix {
	var cidrs []netip.Prefix
	if err := config.Decode("system.trusted_proxy_cidrs", &cidrs); err != nil {
		slog.Error("cannot read the trusted proxies; trusting none", "event", "settings.read_failed", "error", err.Error())
		return nil
	}
	return cidrs
}

// serve runs an HTTP server on ln until ctx is cancelled, then
// shuts it down gracefully. It returns nil on a clean shutdown.
func serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Longer than reverse proxies keep an unused connection, so that they
		// never send a request on one Iglu is just closing.
		IdleTimeout: 3 * time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// signingKeys signs configuration bundles with the secrets store's key that
// `configio.signing_key_ref` names, or a key Iglu keeps itself.
func signingKeys(pool *pgxpool.Pool, ring *keyring.Keyring, config *settings.Service, vault secrets.Vault) *configio.Keys {
	keys := configio.NewKeys(pool, ring)
	keys.Vault = vault
	keys.Ref = func() string {
		var ref string
		if err := config.Decode("configio.signing_key_ref", &ref); err != nil {
			slog.Error("cannot read a setting", "event", "settings.read_failed", "key", "configio.signing_key_ref", "error", err.Error())
		}
		return ref
	}
	return keys
}

// dataNetworks reads data.allowed_cidrs as it is now (spec §8.1). The
// settings check refuses a value that is not a CIDR, so none is skipped in
// practice; an unreadable setting allows no address.
func dataNetworks(config *settings.Service) func() []netip.Prefix {
	return func() []netip.Prefix {
		var raw []string
		if err := config.Decode("data.allowed_cidrs", &raw); err != nil {
			return nil
		}
		out := make([]netip.Prefix, 0, len(raw))
		for _, r := range raw {
			if p, err := netip.ParsePrefix(r); err == nil {
				out = append(out, p.Masked())
			}
		}
		return out
	}
}

// neverProxied are the addresses the egress proxy refuses whatever any list
// says: the igloo subnet and this host's own.
func neverProxied(n network.Config) []netip.Prefix {
	var out []netip.Prefix
	one := func(a netip.Addr) {
		if a = a.Unmap(); a.IsValid() {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	if n.Subnet.IsValid() {
		out = append(out, n.Subnet)
	}
	one(n.Internal)
	for _, a := range n.Servers {
		one(a)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		slog.Error("egress: this host's addresses cannot be listed", "event", "egress.own_addresses_failed", "error", err.Error())
	}
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(ip.IP); ok {
				one(own)
			}
		}
	}
	return out
}

// egressLimits reads each igloo's egress caps as they are now (spec §7.5).
func egressLimits(config *settings.Service) func() (int, float64) {
	return func() (int, float64) {
		conns, mbps := 200, 50 // the registry's defaults, kept if a read fails
		if err := errors.Join(config.Decode("network.egress_max_connections_per_igloo", &conns),
			config.Decode("network.egress_mbps_per_igloo", &mbps)); err != nil {
			slog.Error("cannot read the egress caps; using the defaults", "event", "settings.read_failed", "error", err.Error())
		}
		return conns, float64(mbps) * 1e6 / 8
	}
}

// forensicDir is where forensic bundles go (spec §15.2): IGLU_FORENSIC_EXPORT_PATH,
// or in mock mode a folder in the temporary directory, so make demo can export.
func forensicDir(mock bool, getenv func(string) string) string {
	if dir := getenv("IGLU_FORENSIC_EXPORT_PATH"); dir != "" || !mock {
		return dir
	}
	return filepath.Join(os.TempDir(), "iglu-forensics")
}

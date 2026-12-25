// Package api is Iglu's HTTP API: the routes generated from api/openapi.yaml,
// their handlers, and the shared error shape (spec §3, §28).
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/desktop"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/forensics"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/metering"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/privacy"
	"github.com/mchrisgm/iglu-code/internal/problems"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/scim"
	"github.com/mchrisgm/iglu-code/internal/search"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/sharing"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/sshgate"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workers"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

//go:generate go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config oapi-codegen.yaml ../../api/openapi.yaml

// checkTimeout bounds one readiness check, so a hung dependency cannot hang
// /readyz.
const checkTimeout = 5 * time.Second

// Check reports whether one dependency is working. It must honour ctx.
type Check func(ctx context.Context) error

// Config is what the API server needs from the rest of Iglu.
type Config struct {
	// Status works out the status page, and StatusStore keeps admins'
	// overrides of it (spec §19.6).
	Status      *status.Page
	StatusStore *status.Store
	// Ops holds freezes, the emergency stop and quarantine (spec §15).
	Ops *ops.Service
	// Checks are the readiness checks by name, as shown by /readyz (spec §19.1).
	Checks map[string]Check
	// Leaving is true while this server only finishes what it began, so that a
	// load balancer sends people to another (spec §15.4). Nil never is.
	Leaving func() bool
	// Workers holds the background workers' heartbeats, for System status.
	Workers *workers.Monitor
	// Servers are the Iglu servers that share the database, this one among
	// them (spec §15.3); nil is this one alone.
	Servers *servers.Server
	// ServerCount is how many of them the load balancer spreads requests
	// over, which share the global limit per address; nil is one.
	ServerCount func() int
	// Metrics serves the Prometheus metrics to callers MetricsAccess admits
	// (spec §19.2). Nil serves none.
	Metrics       http.Handler
	MetricsAccess MetricsAccess
	// TrustedProxies returns the current system.trusted_proxy_cidrs setting.
	// It is called on every request; nil means no proxy is trusted.
	TrustedProxies func() []netip.Prefix
	// UI is the built web app (index.html and its assets). Nil serves the API
	// alone.
	UI fs.FS
	// Identity signs people in and checks sessions. Nil means nobody can sign
	// in and every request is anonymous.
	Identity *identity.Service
	// Home is the installation of one person at home (home spec §44). Nil means
	// that this Iglu is a company's.
	Home *home.Service
	// Connections changes what that home is connected to.
	Connections *Connections
	// FirstStart sets Iglu up from the browser. A server that has one serves
	// nothing else.
	FirstStart *Wizard
	// CLITokens signs the iglu command in (spec §24.7). Nil refuses it.
	CLITokens *clitoken.Service
	// Keys seals what the server hands to an AI assistant to hand back: the
	// token of an action's preview (spec §26.4).
	Keys *keyring.Keyring
	// SSHKeys keeps people's SSH keys (spec §26.3). Nil leaves them out.
	SSHKeys *sshgate.Keys
	// SSHGateway is where those keys work, nil while the gateway does not run.
	SSHGateway *sshgate.Address
	// Tunnels are the iglu command's connections into igloos (spec §24.7).
	// Nil refuses them.
	Tunnels *tunnel.Service
	// Desktops opens Windows igloos' desktops in the browser (spec §12.18). Nil
	// answers 503.
	Desktops *desktop.Service
	// BaseURL is the main origin as browsers see it, for the address the
	// iglu command shows.
	BaseURL string
	// Roles answers what a session may do (spec §4.1). Nil means nobody
	// holds any permission.
	Roles *roles.Service
	// Settings reads and writes the global setting values (spec §5.7).
	Settings *settings.Service
	// Groups reads and changes Iglu's own groups (spec §5.1).
	Groups *groups.Service
	// Quotas keeps pooled team quotas (spec §5.8).
	Quotas *quotas.Service
	// Capacity reads the cluster's sampled capacity (spec §12.9).
	Capacity *capacity.Service
	// Policies reads and changes policies and what groups carry them (spec §5.1).
	Policies *policies.Service
	// EgressSets reads and changes the egress set catalogue (spec §7.6).
	EgressSets *egress.Sets
	// NamingRules reads and changes the naming rule catalogue (spec §10.1).
	NamingRules *naming.Rules
	// RepoLocations and RepoTemplates are where new repositories are made
	// and what they start from (spec §10.1).
	RepoLocations *projects.Locations
	// BranchProtections are what new repositories' default branches ask
	// for, and BranchGuard puts them there (spec §10.1).
	BranchProtections *projects.Protections
	BranchGuard       *projects.BranchGuard
	RepoTemplates     *projects.Templates
	// Projects keeps projects (spec §10.1).
	Projects *projects.Service
	// Barriers keeps information barriers (spec §5.9).
	Barriers *barriers.Service
	// Registries reads and changes the package registry catalogue (§9.1).
	Registries *packages.Registries
	// Unreachable says why igloos cannot reach a registry's host although
	// this server can, or nothing (egress.Unreachable). Nil skips the check.
	Unreachable func(ctx context.Context, host string) string
	// DataSources is the data source catalogue (spec §8.1).
	DataSources *datasources.Catalog
	// DataAccess keeps data requests and grants (spec §8.3, §8.4).
	DataAccess *datasources.Access
	// DataCredentials keeps people's own data source credentials (spec §8.2).
	DataCredentials *datasources.Credentials
	// DataBroker reads service accounts for Test connection's sign-in.
	DataBroker *datasources.Broker
	// Pending keeps people set up before their first sign-in (§4.2).
	Pending *pending.Service
	// Privacy exports and erases a person's data (spec §21.1).
	Privacy *privacy.Service
	// SCIM takes the directory the identity provider pushes (extension spec
	// §36), under scim.Prefix; nil serves none.
	SCIM *scim.Service
	// Directory looks invited emails up in the firm's directory; nil when
	// there is none to ask.
	Directory pending.Directory
	// CABundles reads and changes the CA bundle catalogue (§9.1).
	CABundles *packages.CABundles
	// SecretsCatalog reads and changes the secrets catalogue (§12.10).
	SecretsCatalog *secrets.Catalog
	// PersonalSecrets keeps people's own secrets (§12.10).
	PersonalSecrets *secrets.Personal
	// Profiles reads and changes registry profiles (§9.2).
	Profiles *packages.Profiles
	// Runtimes reads and changes the runtime catalogue (§12.22).
	Runtimes *runtimes.Service
	// CodeQuality reads and changes code-quality profiles (§12.21).
	CodeQuality *codequality.Profiles
	// DLPPatterns reads and changes the DLP pattern library (§16.1).
	DLPPatterns *downloads.Patterns
	// Downloads runs download requests (§16.2).
	Downloads *downloads.Service
	// Tickets carries requests into ServiceNow and Jira (§13.5).
	Tickets *ticketing.Service
	// Problems keeps what people report with Report a problem (§13.5).
	Problems *problems.Service
	// AIProviders reads and changes the AI provider catalogue (§12.11).
	AIProviders *aiproviders.Providers
	// Learning keeps tutorial progress (spec §29.3).
	Learning *learning.Progress
	// Search is the global search index (spec §29.2).
	Search *search.Service
	// Overrides reads and changes user overrides (spec §5.1).
	Overrides *overrides.Service
	// Changes keeps change requests (spec §13.1). Nil means governed
	// operations apply at once and leave no request, as before P1.
	Changes *changes.Service
	// AccessRequests keeps access requests and temporary grants (spec §5.5).
	AccessRequests *accessrequests.Service
	// AccessReviews runs access reviews (spec §13.3).
	AccessReviews *accessreviews.Service
	// Export makes configuration bundles (spec §13.4).
	Export *configio.Exporter
	// ConfigGit keeps the configuration repository (spec §13.4).
	ConfigGit *configio.GitSync
	// ForensicDir is IGLU_FORENSIC_EXPORT_PATH, where forensic bundles are
	// written (spec §15.2); empty refuses them.
	ForensicDir string
	// Encryption knows whether what Iglu keeps is encrypted at rest (spec §18).
	Encryption *atrest.Service
	// Entitlements works out what a person may do (spec §5.3).
	Entitlements *entitlements.Service
	// Audit records what people and Iglu do (spec §21). Nil records nothing.
	Audit *audit.Log
	// Notify keeps in-app notifications (spec §22).
	Notify *notify.Service
	// PlatformLogs is Iglu's own recent log lines for the live console
	// (spec §19.5). Nil leaves the Platform source empty.
	PlatformLogs *platformlog.Archive
	// EgressLogs is the egress proxy's recent decisions, sampled (spec §19.5).
	EgressLogs *platformlog.Ring
	// DataLogs are the data broker's answers and connections to data sources,
	// EdgeLogs the requests to hosted sites (spec §19.5).
	DataLogs, EdgeLogs *platformlog.Ring
	// OpenData counts an igloo's open connections to its proxied data sources,
	// by slug; nil when no igloo runs here (spec §19.5).
	OpenData func(igloo string) map[string]int
	// Igloos keeps igloo records in step with Proxmox (spec §12). Nil while
	// Proxmox is not connected.
	Igloos *igloos.Service
	// Source lists the repositories people may clone (spec §10).
	Source *source.Service
	// WebhookSecret is what a provider's webhooks prove they come from it with
	// (spec §11.2): "" when none is set. Nil turns webhooks off.
	WebhookSecret func(ctx context.Context, provider string) (string, error)
	// MockPulls changes the simulated providers' pull requests (spec §30);
	// nil outside mock mode.
	MockPulls *source.MockPulls
	// MockTickets is the simulated ServiceNow and Jira (spec §30); nil outside
	// mock mode.
	MockTickets *ticketing.Fake
	// PushApp is the Azure DevOps push app (D-169, 5c); nil when it is not
	// configured.
	PushApp PushApp
	// Environment says which bootstrap values the server was started with
	// (see Environment). Their values never reach this package.
	Environment map[string]bool
	// AccessChanged gives a channel that closes when somebody may have lost
	// access, so open live consoles are checked at once; nil leaves it to
	// their check every minute.
	AccessChanged func() <-chan struct{}
	// StepUpWindow returns the identity.step_up_window setting: how long
	// after a sign-in an admin may still change things (spec §4). Nil means
	// 10 minutes.
	StepUpWindow func() time.Duration
	// Providers are the configured sign-in providers (spec §4).
	Providers map[identity.Provider]identity.Authenticator
	// AllowedProviders returns the providers the identity.login_providers
	// setting allows right now. Nil allows every configured provider.
	AllowedProviders func() []identity.Provider
	// Workspace opens igloos' workspaces (spec §20). Nil means none can be
	// opened.
	Workspace *workspace.Service
	// Sharing keeps read-only shares and support access (spec §12.14, §20).
	// Nil shares nothing.
	Sharing *sharing.Service
	// Collab lets others into a running igloo (spec §12.19). Nil lets nobody.
	Collab *collab.Service
	// Hosting keeps hosted sites (spec §24). Nil hosts nothing.
	Hosting *hosting.Service
	// Jobs runs commands and notebooks in igloos (spec §23); nil has none.
	Jobs *jobs.Service
	// Commands reads the commands typed in igloos' terminals (spec §12.13).
	Commands *commandaudit.Service
	// Metering adds up what igloos used and what it cost.
	Metering *metering.Service
	// Alerts keeps the anomaly rules and what they raise (spec §17).
	Alerts *alerts.Service
	// Live samples what the live operations console shows (spec §19.5). Nil
	// while Proxmox is not connected.
	Live *live.Sampler
	// Done closes when the server stops, ending open live consoles.
	Done <-chan struct{}
	// Mock is true when every external system is simulated (spec §30).
	Mock bool
	// InsecureDev is true with IGLU_ALLOW_INSECURE_DEV=1; every page says so (spec §31).
	InsecureDev bool
	// NoMicrosoft is true when Microsoft sign-in is not set up, which Azure
	// DevOps and Entra tokens for data sources need (extension spec §38).
	NoMicrosoft bool
}

// Server serves every route in api/openapi.yaml.
type Server struct {
	checks         map[string]Check
	leaving        func() bool
	workers        *workers.Monitor
	servers        *servers.Server
	metrics        http.Handler
	status         *status.Page
	statusStore    *status.Store
	ops            *ops.Service
	metricsAccess  MetricsAccess
	trustedProxies func() []netip.Prefix
	limiter        *rateLimiter
	ui             fs.FS
	identity       *identity.Service
	cliTokens      *clitoken.Service
	home           *home.Service
	connections    *Connections
	firstStart     *Wizard
	restoring      sync.Mutex // one backup at a time (home spec §49.4)
	keys           *keyring.Keyring
	sshKeys        *sshgate.Keys
	sshGateway     *sshgate.Address
	tunnels        *tunnel.Service
	desktops       *desktop.Service
	baseURL        string
	stepUpWindow   func() time.Duration
	roles          *roles.Service
	settings       *settings.Service
	environment    map[string]bool
	groups         *groups.Service
	quotas         *quotas.Service
	capacity       *capacity.Service
	policies       *policies.Service
	egressSets     *egress.Sets
	namingRules    *naming.Rules
	repoLocations  *projects.Locations
	protections    *projects.Protections
	branchGuard    *projects.BranchGuard
	repoTemplates  *projects.Templates
	projects       *projects.Service
	barriers       *barriers.Service
	registries     *packages.Registries
	unreachable    func(ctx context.Context, host string) string
	dataSources    *datasources.Catalog
	dataAccess     *datasources.Access
	dataCheck      *datasources.Checker
	dataCreds      *datasources.Credentials
	dataBroker     *datasources.Broker
	pending        *pending.Service
	privacy        *privacy.Service
	directory      pending.Directory
	scim           *scim.Service
	scimLimiter    *rateLimiter
	caBundles      *packages.CABundles
	secretsCatalog *secrets.Catalog
	personal       *secrets.Personal
	profiles       *packages.Profiles
	codeQuality    *codequality.Profiles
	dlpPatterns    *downloads.Patterns
	downloads      *downloads.Service
	aiProviders    *aiproviders.Providers
	tickets        *ticketing.Service
	problems       *problems.Service
	learning       *learning.Progress
	search         *search.Service
	runtimes       *runtimes.Service
	overrides      *overrides.Service
	changes        *changes.Service
	accessRequests *accessrequests.Service
	reviews        *accessreviews.Service
	export         *configio.Exporter
	configGit      *configio.GitSync
	forensics      *forensics.Exporter
	encryption     *atrest.Service
	entitlements   *entitlements.Service
	audit          *audit.Log
	notify         *notify.Service
	platformLogs   *platformlog.Archive
	egressLogs     *platformlog.Ring
	dataLogs       *platformlog.Ring
	edgeLogs       *platformlog.Ring
	openData       func(igloo string) map[string]int
	igloos         *igloos.Service
	source         *source.Service
	pushApp        PushApp
	workspace      *workspace.Service
	hosting        *hosting.Service
	sharing        *sharing.Service
	collab         *collab.Service
	jobs           *jobs.Service
	commands       *commandaudit.Service
	metering       *metering.Service
	alerts         *alerts.Service
	live           *live.Sampler
	liveOpened     openedConsoles
	liveSeats      live.Seats // operations consoles
	ownSeats       live.Seats // owners watching their own igloos
	liveDone       <-chan struct{}
	liveEvery      time.Duration // zero is live.DeltaEvery; tests shorten it
	liveRecheck    time.Duration // zero is a minute; tests shorten it
	accessChanged  func() <-chan struct{}
	providers      map[identity.Provider]identity.Authenticator
	allowed        func() []identity.Provider
	mock           bool
	insecureDev    bool
	noMicrosoft    bool
	// webZoneProbe tests the web zone's DNS and TLS (setup wizard); nil is the real lookup.
	webZoneProbe func(ctx context.Context, zone string) (ok bool, message string)
	// webhookSecret and mockPulls are Config's; lookups holds a place for each
	// webhook being looked into.
	webhookSecret func(ctx context.Context, provider string) (string, error)
	mockPulls     *source.MockPulls
	mockTickets   *ticketing.Fake
	lookups       chan struct{}
	mux           *http.ServeMux
	handler       http.Handler // mux behind the standard middleware
	routes        []string     // registered "METHOD /path" patterns, for the route check
}

// New builds the API server.
func New(cfg Config) *Server {
	if cfg.Export != nil && cfg.Export.Version == "" {
		cfg.Export.Version = Version() // the manifest names the Iglu that wrote it
	}
	if cfg.StepUpWindow == nil {
		cfg.StepUpWindow = func() time.Duration { return 10 * time.Minute }
	}
	s := &Server{
		checks:         cfg.Checks,
		leaving:        cfg.Leaving,
		workers:        cfg.Workers,
		servers:        cfg.Servers,
		trustedProxies: cfg.TrustedProxies,
		limiter:        newRateLimiter(globalRatePerMinute),
		ui:             cfg.UI,
		metrics:        cfg.Metrics,
		status:         cfg.Status,
		statusStore:    cfg.StatusStore,
		ops:            cfg.Ops,
		metricsAccess:  cfg.MetricsAccess,
		identity:       cfg.Identity,
		cliTokens:      cfg.CLITokens,
		home:           cfg.Home,
		connections:    cfg.Connections,
		firstStart:     cfg.FirstStart,
		keys:           cfg.Keys,
		sshKeys:        cfg.SSHKeys,
		sshGateway:     cfg.SSHGateway,
		tunnels:        cfg.Tunnels,
		desktops:       cfg.Desktops,
		baseURL:        cfg.BaseURL,
		roles:          cfg.Roles,
		settings:       cfg.Settings,
		groups:         cfg.Groups,
		quotas:         cfg.Quotas,
		capacity:       cfg.Capacity,
		policies:       cfg.Policies,
		egressSets:     cfg.EgressSets,
		namingRules:    cfg.NamingRules,
		repoLocations:  cfg.RepoLocations,
		protections:    cfg.BranchProtections,
		branchGuard:    cfg.BranchGuard,
		repoTemplates:  cfg.RepoTemplates,
		projects:       cfg.Projects,
		barriers:       cfg.Barriers,
		registries:     cfg.Registries,
		unreachable:    cfg.Unreachable,
		dataSources:    cfg.DataSources,
		dataAccess:     cfg.DataAccess,
		dataCreds:      cfg.DataCredentials,
		dataBroker:     cfg.DataBroker,
		pending:        cfg.Pending,
		privacy:        cfg.Privacy,
		directory:      cfg.Directory,
		scim:           cfg.SCIM,
		scimLimiter:    newRateLimiter(scim.PerMinute),
		caBundles:      cfg.CABundles,
		secretsCatalog: cfg.SecretsCatalog,
		personal:       cfg.PersonalSecrets,
		profiles:       cfg.Profiles,
		codeQuality:    cfg.CodeQuality,
		dlpPatterns:    cfg.DLPPatterns,
		downloads:      cfg.Downloads,
		aiProviders:    cfg.AIProviders,
		tickets:        cfg.Tickets,
		problems:       cfg.Problems,
		learning:       cfg.Learning,
		search:         cfg.Search,
		runtimes:       cfg.Runtimes,
		overrides:      cfg.Overrides,
		changes:        cfg.Changes,
		accessRequests: cfg.AccessRequests,
		reviews:        cfg.AccessReviews,
		export:         cfg.Export,
		configGit:      cfg.ConfigGit,
		encryption:     cfg.Encryption,
		entitlements:   cfg.Entitlements,
		audit:          cfg.Audit,
		notify:         cfg.Notify,
		platformLogs:   cfg.PlatformLogs,
		egressLogs:     cfg.EgressLogs,
		dataLogs:       cfg.DataLogs,
		openData:       cfg.OpenData,
		edgeLogs:       cfg.EdgeLogs,
		igloos:         cfg.Igloos,
		source:         cfg.Source,
		pushApp:        cfg.PushApp,
		workspace:      cfg.Workspace,
		hosting:        cfg.Hosting,
		sharing:        cfg.Sharing,
		collab:         cfg.Collab,
		jobs:           cfg.Jobs,
		commands:       cfg.Commands,
		metering:       cfg.Metering,
		alerts:         cfg.Alerts,
		live:           cfg.Live,
		liveSeats:      live.Seats{Open: metrics.LiveConsoles},
		ownSeats:       live.Seats{Total: live.MaxOwnTotal},
		liveDone:       cfg.Done,
		accessChanged:  cfg.AccessChanged,
		environment:    cfg.Environment,
		stepUpWindow:   cfg.StepUpWindow,
		providers:      cfg.Providers,
		allowed:        cfg.AllowedProviders,
		mock:           cfg.Mock,
		insecureDev:    cfg.InsecureDev,
		noMicrosoft:    cfg.NoMicrosoft,
		webhookSecret:  cfg.WebhookSecret,
		mockPulls:      cfg.MockPulls,
		mockTickets:    cfg.MockTickets,
		lookups:        make(chan struct{}, 4),
		mux:            http.NewServeMux(),
	}
	s.limiter.servers, s.scimLimiter.servers = cfg.ServerCount, cfg.ServerCount
	strict := NewStrictHandlerWithOptions(s, []StrictMiddlewareFunc{s.guard}, StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			WriteError(w, http.StatusBadRequest, "bad_request", "The request could not be read.", nil)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.ErrorContext(r.Context(), "handler failed", "event", "http.handler_failed", "path", r.URL.Path, "error", err.Error())
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		},
	})
	HandlerWithOptions(strict, StdHTTPServerOptions{
		BaseRouter: recorder{s},
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, _ error) {
			WriteError(w, http.StatusBadRequest, "bad_request", "A request parameter is not valid.", nil)
		},
	})
	s.mux.HandleFunc("/", s.fallback)
	if s.scim != nil {
		s.mux.Handle(scim.Prefix+"/", s.scim)
	}
	s.mux.Handle(mcpPath, s.mcpServer())
	if cfg.Igloos != nil && cfg.Export != nil {
		s.forensics = &forensics.Exporter{Pool: cfg.Export.Pool, Audit: cfg.Audit, Keys: cfg.Export.Keys, Igloos: cfg.Igloos, Dir: cfg.ForensicDir, Version: Version(), Now: time.Now}
	}
	s.handler = s.chain(s.mux)
	if s.firstStart != nil {
		s.handler = s.chain(s.firstStartOnly(s.mux))
	}
	if s.dataAccess != nil {
		s.dataCheck = &datasources.Checker{Catalog: s.dataSources, Access: s.dataAccess, Fields: s.entitlements, Decode: s.settings.Decode, NoMicrosoft: cfg.NoMicrosoft}
		if s.learning != nil {
			s.dataCheck.Passed = s.learning.PassedNow(s.entitlements)
		}
	}
	return s
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// recorder registers generated routes on the server's mux and remembers them.
type recorder struct{ s *Server }

func (rec recorder) HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request)) {
	rec.s.routes = append(rec.s.routes, pattern)
	rec.s.mux.HandleFunc(pattern, handler)
}

func (rec recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) { rec.s.ServeHTTP(w, r) }

// fallback answers every request that matches no route, in the error shape.
// The catch-all pattern hides ServeMux's own 405, so it is worked out here.
func (s *Server) fallback(w http.ResponseWriter, r *http.Request) {
	var allowed []string
	for _, route := range s.routes {
		method, _, _ := strings.Cut(route, " ")
		probe := r.Clone(r.Context())
		probe.Method = method
		if _, pattern := s.mux.Handler(probe); pattern == route {
			allowed = append(allowed, method)
		}
	}
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "This address does not accept that method.", nil)
		return
	}
	if s.serveUI(w, r) {
		return
	}
	WriteError(w, http.StatusNotFound, "not_found", "There is nothing at this address.", nil)
}

// WriteError writes an API error in the one shape every error uses:
// {"error": code, "message": message, "details": details} (spec §3). The
// message is shown to people; never put secrets or internal detail in it.
func WriteError(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	body := Error{Error: code, Message: message}
	if details != nil {
		body.Details = &details
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // the client has gone; nothing to do
}

// GetHealthz implements liveness: the process is up (spec §19.1).
func (s *Server) GetHealthz(context.Context, GetHealthzRequestObject) (GetHealthzResponseObject, error) {
	return GetHealthz200JSONResponse{Status: HealthStatusOk}, nil
}

// GetReadyz runs every readiness check and names the failing ones with a 503
// (spec §19.1). Causes go to the log, never to this unauthenticated response.
func (s *Server) GetReadyz(ctx context.Context, request GetReadyzRequestObject) (GetReadyzResponseObject, error) {
	if s.leaving != nil && s.leaving() {
		return GetReadyz503JSONResponse{Status: ReadinessStatusFailing, Checks: map[string]ReadinessChecks{"leaving": ReadinessChecksFailing}}, nil
	}
	result := Readiness{Status: ReadinessStatusOk, Checks: make(map[string]ReadinessChecks, len(s.checks))}
	run := s.checks
	if request.Params.Check != nil {
		check, known := s.checks[*request.Params.Check]
		if !known {
			return GetReadyz503JSONResponse{Status: ReadinessStatusFailing, Checks: map[string]ReadinessChecks{"unknown": ReadinessChecksFailing}}, nil
		}
		run = map[string]Check{*request.Params.Check: check}
	}
	checks := RunChecks(ctx, run)
	if err, checked := checks["database"]; checked {
		role := ReadinessDatabaseRole(databaseRole(err))
		result.DatabaseRole = &role
	}
	for name, err := range checks {
		if err != nil {
			slog.WarnContext(ctx, "readiness check failing", "event", "health.check_failing", "check", name, "error", err.Error())
			result.Checks[name] = ReadinessChecksFailing
			result.Status = ReadinessStatusFailing
			continue
		}
		result.Checks[name] = ReadinessChecksOk
	}
	if result.Status == ReadinessStatusFailing {
		return GetReadyz503JSONResponse(result), nil
	}
	return GetReadyz200JSONResponse(result), nil
}

// databaseRole is what the database is to this server, from what its check
// found (spec §15.3): primary, replica, or unreachable.
func databaseRole(check error) string {
	switch {
	case check == nil:
		return "primary"
	case errors.Is(check, store.ErrReplica):
		return "replica"
	}
	return "unreachable"
}

func (s *Server) runChecks(ctx context.Context) map[string]error { return RunChecks(ctx, s.checks) }

// RunChecks runs every readiness check together, so the answer takes one
// timeout at worst, not one per failing dependency. /metrics shows the same
// outcomes (spec §19.4 alerts on them).
func RunChecks(ctx context.Context, checks map[string]Check) map[string]error {
	type outcome struct {
		name string
		err  error
	}
	outcomes := make(chan outcome, len(checks))
	for name, check := range checks {
		go func() { outcomes <- outcome{name, runCheck(ctx, check)} }()
	}
	out := make(map[string]error, len(checks))
	for range checks {
		o := <-outcomes
		out[o.name] = o.err
	}
	return out
}

// runCheck runs one check with a timeout and turns a panic into a failure, so
// one broken check cannot take /readyz down. The check outlives the request
// that asked for it: its answer is kept for others.
func runCheck(ctx context.Context, check Check) (err error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkTimeout)
	defer cancel()
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("check panicked: %v", p)
		}
	}()
	return check(ctx)
}

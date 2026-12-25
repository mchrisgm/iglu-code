package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/entra"
	"github.com/mchrisgm/iglu-code/internal/github"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	mockpkg "github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/webui"
)

// configured returns where this server reads its configuration: the
// environment, and behind it what the first start saved. On a database that
// nobody has used, and without a configuration, it serves the first start until
// somebody finishes it (home spec §45).
func configured(ctx context.Context, getenv func(string) string, listen func() (net.Listener, error)) (env func(string) string, atHome bool, err error) {
	url := getenv("IGLU_DATABASE_URL")
	if url == "" {
		return getenv, false, nil // loadConfig says what is missing
	}
	mock, demo := getenv("IGLU_MOCK") == "1", getenv("IGLU_DEMO")
	if mock && demo != "" {
		if err := demoDatabase(ctx, url); err != nil {
			return nil, false, err
		}
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		return nil, false, err
	}
	defer pool.Close()
	if getenv("IGLU_BASE_URL") != "" {
		// Without an installation the environment configures this Iglu. Nothing is
		// migrated then until its configuration is read: with a mistake in it, the
		// version before this one still runs.
		_, err := store.New(pool).Installation(ctx)
		if pg, ok := errors.AsType[*pgconn.PgError](err); errors.Is(err, pgx.ErrNoRows) || ok && pg.Code == "42P01" { // no such table
			return getenv, false, nil
		}
	}
	if err := store.Prepare(ctx, pool); err != nil {
		return nil, false, err
	}
	used, err := home.New(pool, nil).InUse(ctx)
	if err != nil {
		return nil, false, err
	}
	// Mock mode needs no configuration, so only its own demos begin like this.
	first := !used && getenv("IGLU_BASE_URL") == "" && (!mock || demo == demoHome || demo == demoFirstStart)
	if !first {
		if _, err := store.New(pool).Installation(ctx); errors.Is(err, pgx.ErrNoRows) {
			return getenv, false, nil // the environment configures this Iglu
		}
	}

	spec := mockKeys()
	if !mock {
		if spec, err = home.Keys(getenv, first); err != nil {
			return nil, false, err
		}
	}
	keys, err := keyring.Parse(spec)
	if err != nil {
		return nil, false, fmt.Errorf("the encryption keys: %w", err)
	}
	if first {
		f := &firstStart{pool: pool, keys: keys, keysSet: mock || getenv("IGLU_ENC_KEYS") != "", getenv: home.With(getenv, map[string]string{"IGLU_ENC_KEYS": spec}),
			mock: mock, look: lookAtProxmox, github: github.NewToken("")}
		if mock {
			f.look, f.github = mockLook, mockpkg.GitHubToken{}
		}
		if err := f.run(ctx, demo == demoHome, listen); err != nil || ctx.Err() != nil {
			return nil, false, err
		}
		if !mock { // a backup has brought its own
			if spec, err = home.Keys(getenv, false); err != nil {
				return nil, false, err
			}
			if keys, err = keyring.Parse(spec); err != nil {
				return nil, false, fmt.Errorf("the encryption keys: %w", err)
			}
		}
	}
	found, err := home.New(pool, keys).Installation(ctx)
	if err != nil {
		return nil, false, err
	}
	if found == nil {
		return nil, false, errors.New("the first start ended without an installation")
	}
	found.Values["IGLU_ENC_KEYS"] = spec
	return home.With(getenv, found.Values), found.Home, nil
}

// firstStart sets an unused Iglu up.
type firstStart struct {
	pool *pgxpool.Pool
	keys *keyring.Keyring
	// keysSet means that they cannot be replaced: the environment holds them.
	keysSet bool
	getenv  func(string) string
	mock    bool
	look    func(ctx context.Context, server home.Server, trusted string) (proxmox.Found, error)
	github  personalGitHub
}

// installationPoll is how soon the server goes on once Iglu is set up. It asks
// the database, because another server may have been the one.
const installationPoll = 500 * time.Millisecond

// run serves the first start until there is an installation. The demo of a home
// answers for itself.
func (f *firstStart) run(ctx context.Context, demo bool, listen func() (net.Listener, error)) error {
	// The owner's roles, and the group and the policy for everyone.
	if err := errors.Join(roles.Sync(ctx, f.pool), groups.Sync(ctx, f.pool), policies.Sync(ctx, f.pool)); err != nil {
		return err
	}
	log := audit.New(f.pool, f.keys)
	if demo {
		return log.InTx(ctx, func(ctx context.Context) error { return f.finish(ctx, demoAnswers, "") })
	}
	app := api.New(api.Config{
		FirstStart: &api.Wizard{Code: f.getenv("IGLU_SETUP_CODE"), Look: f.look, Finish: f.finish, Restore: f.restore, Proxmox: home.Server{Address: f.getenv("PVE_URL"),
			TokenID: f.getenv("PVE_TOKEN_ID"), Secret: f.getenv("IGLU_PVE_TOKEN_SECRET"), Storage: f.getenv("PVE_STORAGE"), CA: f.getenv("IGLU_PVE_CA")}},
		Identity: identity.New(f.pool, f.keys, deviceTimeouts), Audit: log, Export: &configio.Exporter{Pool: f.pool}, UI: webui.Files(), Mock: f.mock,
		Checks: map[string]api.Check{"set_up": func(context.Context) error { return api.ErrNotSetUp }},
	})
	ln, err := listen()
	if err != nil {
		return err
	}
	slog.Info("Iglu is not set up yet. Open it in a browser on your network.", "event", "server.first_start", "addr", ln.Addr().String(), "code_needed", f.getenv("IGLU_SETUP_CODE") != "")
	ctx, done := context.WithCancel(ctx)
	defer done()
	go func() {
		defer done()
		for ctx.Err() == nil {
			_, err := store.New(f.pool).Installation(ctx)
			if err == nil {
				return
			}
			if !errors.Is(err, pgx.ErrNoRows) && ctx.Err() == nil {
				slog.ErrorContext(ctx, "the first start cannot read the database", "event", "server.first_start_failed", "error", err.Error())
			}
			select {
			case <-ctx.Done():
			case <-time.After(installationPoll):
			}
		}
	}()
	return serve(ctx, ln, app)
}

// deviceTimeouts end a session at home once it was not used for long.
func deviceTimeouts() (lifetime, idle time.Duration) {
	return 10 * 365 * 24 * time.Hour, api.DeviceIdle
}

// finish tries the answers as the configuration that they will be, with the
// code that starts the server, and saves them in the transaction of ctx.
func (f *firstStart) finish(ctx context.Context, a home.Answers, trusted string) error {
	if err := a.Check(); err != nil {
		return err
	}
	if !a.Home {
		if _, err := baseOrigin(a.Address, f.mock); err != nil {
			return &home.WrongError{Page: "address", Message: "Enter an address with https and nothing after the name, such as https://iglu.firm.example."}
		}
		if !workspaceHost.MatchString(a.Company.WorkspaceDomain) {
			return &home.WrongError{Page: "address", Message: "Enter a domain for the workspaces, such as ws.iglu.firm.example."}
		}
	}
	if a.Proxmox != nil {
		connected, err := connect(ctx, f.look, *a.Proxmox, trusted)
		if err != nil {
			return err
		}
		a.Proxmox = &connected
	}
	if a.Home && a.GitHubToken != "" {
		account, err := f.github.Profile(ctx, a.GitHubToken)
		if err != nil {
			_, message := api.GitHubProblem(err)
			return &home.WrongError{Page: "github", Message: message}
		}
		a.GitHub = &account
	}
	env := home.With(f.getenv, a.Values())
	cfg, problems := loadConfig(a.Home, env)
	if len(problems) > 0 {
		return wrongAnswer(problems[0])
	}
	config := settings.New(f.pool)
	if problems := config.Seed(ctx, env); len(problems) > 0 {
		return wrongAnswer(problems[0])
	}
	if err := config.Load(ctx); err != nil {
		return err
	}
	if err := sameKind(cfg, config.Decode); err != nil {
		// Only the environment stands before the answers.
		return wrongAnswer("COMPANY_PROVIDER is set to a sign-in that does not go with your choice: remove it and start Iglu again")
	}
	if pve, err := connectProxmox(ctx, cfg.mock, cfg.pveTokenSecret, cfg.pveCA, config.Decode); err != nil {
		return &home.WrongError{Page: "server", Message: "Iglu cannot use this Proxmox server: " + err.Error() + "."}
	} else if pve != nil && !cfg.mock {
		if err := iglooNetwork(config.Decode); err != nil {
			return err
		}
	}
	if !a.Home && !cfg.mock {
		if err := signInWorks(ctx, a.Company, cfg, config); err != nil {
			return err
		}
	}
	_, err := home.New(f.pool, f.keys).SetUp(ctx, a)
	return err
}

// asks are the pages of the first start that ask for a value, by how the
// variable begins.
var asks = []struct{ variable, page string }{{"IGLU_ENTRA", "signin"}, {"IGLU_OIDC", "signin"}, {"ENTRA_", "signin"}, {"OIDC_", "signin"}, {"ROLE_MAP", "signin"}, {"PVE_", "server"}}

// wrongAnswer turns a problem with the configuration into one with an answer.
func wrongAnswer(problem string) error {
	for _, ask := range asks {
		if strings.HasPrefix(problem, ask.variable) {
			return &home.WrongError{Page: ask.page, Message: "One of these values cannot be used. " + problem + "."}
		}
	}
	return &home.WrongError{Page: "ready", Message: "The configuration of this server has a mistake. " + problem + "."}
}

// connect looks at the Proxmox server that somebody chose, and returns it with
// the certificate to trust from now on.
func connect(ctx context.Context, look func(context.Context, home.Server, string) (proxmox.Found, error), server home.Server, trusted string) (home.Server, error) {
	found, err := look(ctx, server, trusted)
	if err != nil {
		_, message := api.ProxmoxProblem(err)
		return server, &home.WrongError{Page: "server", Message: message}
	}
	i := slices.IndexFunc(found.Storages, func(s proxmox.Storage) bool { return s.Name == server.Storage })
	if i < 0 || !found.Storages[i].Fits {
		return server, &home.WrongError{Page: "server", Message: "Choose a storage that can hold save points, such as ZFS, LVM-thin or Ceph."}
	}
	server.CA = found.CA
	return server, nil
}

func lookAtProxmox(ctx context.Context, server home.Server, trusted string) (proxmox.Found, error) {
	return proxmox.Look(ctx, proxmox.Config{URL: server.Address, TokenID: server.TokenID, Secret: server.Secret, VerifyTLS: true, CA: server.CA}, trusted)
}

// iglooNetwork checks that this computer is on the network that igloos need:
// Iglu does not start with Proxmox and without it.
func iglooNetwork(read func(key string, into any) error) error {
	network, err := loadNetwork(read)
	if err != nil {
		return &home.WrongError{Page: "server", Message: "The network for igloos is not set up right. " + err.Error() + "."}
	}
	ln, err := net.Listen("tcp", netip.AddrPortFrom(network.Internal, internalPort).String())
	if errors.Is(err, syscall.EADDRINUSE) {
		return nil // by this server itself, which is connected to a Proxmox already
	}
	if err != nil {
		slog.Error("the igloo network is missing", "event", "server.no_igloo_network", "error", err.Error())
		return &home.WrongError{Page: "server", Message: fmt.Sprintf("Igloos need a network of their own, and this computer is not on it: it has no address %s. The installer of Iglu makes that network. Skip Proxmox for now, and connect it in the settings later.", network.Internal)}
	}
	return ln.Close()
}

// signInWorks asks the company's sign-in provider for its keys, so that the
// first admin is not locked out by a typing mistake.
func signInWorks(ctx context.Context, c home.Company, cfg config, set *settings.Service) error {
	if c.Provider == identity.Microsoft {
		microsoft, _ := entraConfig(c.Tenant, c.ClientID, c.ClientSecret, cfg.baseURL)
		if err := entra.New(microsoft).Ready(ctx); err != nil {
			slog.Error("Microsoft sign-in does not answer", "event", "auth.microsoft_config", "error", err.Error())
			return &home.WrongError{Page: "signin", Message: "Microsoft does not know this tenant, or Iglu cannot reach Microsoft. Check the tenant ID."}
		}
		return nil
	}
	firm := openid.New(func() openid.Settings { return oidcSettings(set) }, c.ClientSecret, cfg.baseURL+"/auth/callback/oidc")
	if err := firm.Ready(ctx); err != nil {
		message := "Iglu cannot use this sign-in provider. Check its address."
		if p, ok := errors.AsType[*openid.Problem](err); ok {
			message = p.Message
		}
		return &home.WrongError{Page: "signin", Message: message}
	}
	return nil
}

// demoAnswers set up the home of make demo-home.
var demoAnswers = home.Answers{Home: true, Address: "http://localhost" + mainAddr, TimeZone: "Europe/London", Name: "Robin", Passcode: "246810", GitHubToken: "github_pat_demo"} //nolint:gosec // G101: made up

// mockFingerprint is that of the mock Proxmox's certificate, which has to be
// trusted like a real one.
const mockFingerprint = "4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D:4B:1D:F0:0D"

// mockLook is a Proxmox server that takes every token but the secret "wrong".
func mockLook(_ context.Context, server home.Server, trusted string) (proxmox.Found, error) {
	if trusted != mockFingerprint {
		return proxmox.Found{}, &proxmox.UntrustedError{Fingerprint: mockFingerprint, Names: []string{"pve", "pve.lan"}, Issuer: "Proxmox Virtual Environment", Expires: time.Now().AddDate(2, 0, 0)}
	}
	if server.Secret == "wrong" {
		return proxmox.Found{}, &proxmox.Error{Kind: proxmox.Denied, Op: "GET /version"}
	}
	return proxmox.Found{Version: "9.3.1", Nodes: []string{proxmox.FakeNode}, Storages: []proxmox.Storage{
		{Name: proxmox.FakeStorage, Kind: "zfspool", Fits: true, Free: 780 << 30, Size: 960 << 30}, {Name: "local", Kind: "dir", Free: 40 << 30, Size: 94 << 30}}}, nil
}

// Command iglu-server is the Iglu control plane: the API, the UI, the
// workspace proxy and the background workers (spec §2).
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/webui"
)

// mainAddr is the main origin's listener (spec §2, "Listeners and ports").
const mainAddr = ":8787"

// settingsReload is how soon a setting changed through another server instance
// takes effect here.
const settingsReload = 5 * time.Second

// sessionSweep is how often ended sessions are deleted from the database.
const sessionSweep = 15 * time.Minute

// config is the bootstrap configuration: the values Iglu needs before it can
// read its database (spec §5.7, "What stays outside the dashboard").
type config struct {
	databaseURL string
	// mock replaces every external system with a simulation (spec §30).
	mock bool
	// keys encrypts tokens and other secrets before they are stored (spec §3).
	keys *keyring.Keyring
}

// loadConfig reads the bootstrap configuration and returns every problem with
// it, so startup can refuse with the whole list at once (spec §3).
func loadConfig(getenv func(string) string) (config, []string) {
	var problems []string
	cfg := config{databaseURL: getenv("IGLU_DATABASE_URL")}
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
	switch spec := getenv("IGLU_ENC_KEYS"); {
	case spec != "":
		keys, err := keyring.Parse(spec)
		if err != nil {
			problems = append(problems, "IGLU_ENC_KEYS: "+err.Error())
		}
		cfg.keys = keys
	case cfg.mock:
		// Mock mode holds no real secrets, so a key that dies with the
		// process keeps `make demo` free of setup.
		raw := make([]byte, 32)
		_, _ = rand.Read(raw) // never fails (crypto/rand)
		cfg.keys, _ = keyring.Parse("mock:" + base64.StdEncoding.EncodeToString(raw))
	default:
		problems = append(problems, "IGLU_ENC_KEYS is not set (encryption keys for stored secrets; make one with: echo \"k1:$(openssl rand -base64 32)\")")
	}
	return cfg, problems
}

func main() {
	slog.SetDefault(slog.New(api.NewLogHandler(slog.NewJSONHandler(os.Stdout, nil))))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil {
		slog.Error("server stopped", "error", err.Error())
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, problems := loadConfig(os.Getenv)
	if len(problems) > 0 {
		return fmt.Errorf("configuration problems: %s", strings.Join(problems, "; "))
	}

	if cfg.mock {
		slog.Warn("mock mode: every external system is simulated. Never run this with real users or data.")
	}

	pool, err := store.Open(ctx, cfg.databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		return err
	}
	config := settings.New(pool)
	if problems := config.Seed(ctx, os.Getenv); len(problems) > 0 {
		return fmt.Errorf("configuration problems: %s", strings.Join(problems, "; "))
	}
	if err := config.Load(ctx); err != nil {
		return err
	}
	go config.Run(ctx, settingsReload)

	sessions := identity.New(pool, func() (time.Duration, time.Duration) { return sessionTimeouts(config) })
	go sessions.Run(ctx, sessionSweep)

	// The real providers arrive with their own slices; until then only mock
	// mode can sign anyone in.
	providers := map[identity.Provider]identity.Authenticator{}
	if cfg.mock {
		providers[identity.Microsoft] = mock.IdP(identity.Microsoft)
		providers[identity.GitHub] = mock.IdP(identity.GitHub)
	}

	// Spec §2 puts the main origin on the LAN, behind the firm's TLS reverse proxy.
	ln, err := net.Listen("tcp", mainAddr) //nolint:gosec // G102: see above
	if err != nil {
		return err
	}
	slog.Info("listening", "addr", ln.Addr().String())
	return serve(ctx, ln, api.New(api.Config{
		Checks: map[string]api.Check{
			"database":   pool.Ping,
			"migrations": func(ctx context.Context) error { return store.CheckMigrations(ctx, pool) },
		},
		TrustedProxies: func() []netip.Prefix { return trustedProxies(config) },
		UI:             webui.Files(),
		Identity:       sessions,
		Providers:      providers,
		AllowedProviders: func() []identity.Provider {
			var allowed []identity.Provider
			if err := config.Decode("identity.login_providers", &allowed); err != nil {
				// Fail closed: with the setting unreadable, nobody new signs in.
				slog.Error("cannot read identity.login_providers", "error", err.Error())
			}
			return allowed
		},
		Mock: cfg.mock,
	}))
}

// sessionTimeouts reads the session lifetime and idle timeout. If a setting
// cannot be read its built-in default applies, which is the strict side: an
// unreadable value must never make sessions last longer.
func sessionTimeouts(config *settings.Service) (lifetime, idle time.Duration) {
	read := func(key string, fallback time.Duration) time.Duration {
		var text string
		if err := config.Decode(key, &text); err != nil {
			slog.Error("cannot read a session setting; using the default", "key", key, "error", err.Error())
			return fallback
		}
		d, err := time.ParseDuration(text)
		if err != nil {
			slog.Error("cannot read a session setting; using the default", "key", key, "error", err.Error())
			return fallback
		}
		return d
	}
	return read("identity.session_lifetime", 8*time.Hour), read("identity.session_idle_timeout", 30*time.Minute)
}

// trustedProxies reads system.trusted_proxy_cidrs. If it cannot be read, no
// proxy is trusted: Iglu then uses the peer address, which cannot be forged.
func trustedProxies(config *settings.Service) []netip.Prefix {
	var cidrs []netip.Prefix
	if err := config.Decode("system.trusted_proxy_cidrs", &cidrs); err != nil {
		slog.Error("cannot read the trusted proxies; trusting none", "error", err.Error())
		return nil
	}
	return cidrs
}

// serve runs the main-origin HTTP server on ln until ctx is cancelled, then
// shuts it down gracefully. It returns nil on a clean shutdown.
func serve(ctx context.Context, ln net.Listener, handler http.Handler) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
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

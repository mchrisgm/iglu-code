package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestAHomeNeedsNoDomainAndNoHTTPS(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": "postgres://iglu@db/iglu", "IGLU_ENC_KEYS": testKeys, "IGLU_BASE_URL": "http://192.168.1.20:8787", "IGLU_PVE_CA": "pem"}
	read := func(k string) string { return env[k] }
	if cfg, problems := loadConfig(true, read); len(problems) != 0 || !cfg.home || cfg.baseURL != env["IGLU_BASE_URL"] || cfg.pveCA != "pem" || cfg.homePorts != [2]int{8800, 8899} {
		t.Errorf("a home: %+v, problems %q", cfg, problems)
	}
	for ports, want := range map[string][2]int{"9000-9049": {9000, 9049}, "9000-9000": {9000, 9000}, "8700-8799": {}, "2222-2300": {}, "9049-9000": {}, "0-100": {}, "9000": {}, "1-65535": {}, "9000-99999": {}} {
		env["IGLU_HOME_PORTS"] = ports
		cfg, problems := loadConfig(true, read)
		if refused := len(problems) == 1 && strings.Contains(problems[0], "IGLU_HOME_PORTS"); cfg.homePorts != want || refused != (want == [2]int{}) {
			t.Errorf("IGLU_HOME_PORTS=%s: %v, problems %q", ports, cfg.homePorts, problems)
		}
	}
	env["IGLU_HOME_PORTS"], env["IGLU_WORKSPACE_DOMAIN"] = "", "ws.home.example"
	if cfg, problems := loadConfig(true, read); len(problems) != 0 || cfg.homePorts != [2]int{} || cfg.workspace.Domain != "ws.home.example" {
		t.Errorf("a home with a domain: %v, problems %q", cfg.homePorts, problems)
	}
	delete(env, "IGLU_WORKSPACE_DOMAIN")
	_, problems := loadConfig(false, read)
	if all := strings.Join(problems, "\n"); len(problems) != 2 || !strings.Contains(all, "IGLU_BASE_URL") || !strings.Contains(all, "IGLU_WORKSPACE_DOMAIN") {
		t.Errorf("a company: %q", problems)
	}
	// Path workspaces share the main origin, so a home does not get them either.
	env["IGLU_ALLOW_PATH_WORKSPACES"] = "1"
	if _, problems := loadConfig(true, read); len(problems) != 1 || !strings.Contains(problems[0], "IGLU_ALLOW_PATH_WORKSPACES") {
		t.Errorf("path workspaces at home: %q", problems)
	}
}

func TestTheHomeDemos(t *testing.T) {
	for _, demo := range []string{"home", "first-start"} {
		env := map[string]string{"IGLU_DATABASE_URL": "postgres://x", "IGLU_MOCK": "1", "IGLU_DEMO": demo}
		if cfg, problems := loadConfig(demo == "home", func(k string) string { return env[k] }); len(problems) != 0 || cfg.demo != demo || demo == "home" && len(cfg.roleMap) != 0 {
			t.Errorf("IGLU_DEMO=%s: demo %q, role map %v, problems %q", demo, cfg.demo, cfg.roleMap, problems)
		}
	}
}

// browser is one on the home network, with the cookies that it was given.
func browser(t *testing.T, base string) func(method, path, body string) (int, string) {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	return func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", base)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(raw)
	}
}

type started struct {
	getenv func(string) string
	home   bool
	err    error
}

// begin runs configured, and returns the address of its first start and what
// it returns in the end.
func begin(t *testing.T, env map[string]string) (address string, end <-chan started) {
	t.Helper()
	listening, done := make(chan string, 1), make(chan started, 1)
	go func() {
		var out started
		out.getenv, out.home, out.err = configured(t.Context(), func(k string) string { return env[k] }, func() (net.Listener, error) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err == nil {
				listening <- "http://" + ln.Addr().String()
			}
			return ln, err
		})
		done <- out
	}()
	select {
	case address = <-listening:
	case out := <-done:
		done <- out
	case <-time.After(30 * time.Second):
		t.Fatal("the first start does not answer")
	}
	return address, done
}

func waitFor(t *testing.T, end <-chan started) started {
	t.Helper()
	select {
	case out := <-end:
		return out
	case <-time.After(20 * time.Second):
		t.Fatal("the server does not go on")
		return started{}
	}
}

func TestAnUnusedDatabaseIsSetUpFromTheBrowserOnce(t *testing.T) {
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	address, end := begin(t, env)
	ask := browser(t, address)
	if status, body := ask("GET", "/api/first-start", ""); status != 200 || !strings.Contains(body, `"code_needed":false`) {
		t.Fatalf("the first start = %d %s", status, body)
	}
	if status, _ := ask("GET", "/api/me", ""); status != 503 {
		t.Errorf("/api/me before = %d", status)
	}
	if status, body := ask("POST", "/api/first-start/finish", `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"111111"}`); status != 400 || !strings.Contains(body, `"page":"you"`) {
		t.Errorf("a simple passcode = %d %s", status, body)
	}
	if status, body := ask("POST", "/api/first-start/finish", `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"246810","features_off":["docker"]}`); status != 200 || !strings.Contains(body, address) {
		t.Fatalf("finish = %d %s", status, body)
	}
	got := waitFor(t, end)
	if got.err != nil || !got.home || got.getenv("IGLU_BASE_URL") != address || got.getenv("IGLU_ENC_KEYS") == "" {
		t.Fatalf("after the first start: home %v, address %q, %v", got.home, got.getenv("IGLU_BASE_URL"), got.err)
	}
	cfg, problems := loadConfig(got.home, got.getenv)
	if len(problems) != 0 {
		t.Fatalf("the server cannot start: %q", problems)
	}

	// The next start goes straight on, and an address in the environment wins.
	env["IGLU_BASE_URL"] = "http://192.168.1.20:8787"
	address, end = begin(t, env)
	if again := waitFor(t, end); address != "" || again.err != nil || !again.home || again.getenv("IGLU_BASE_URL") != env["IGLU_BASE_URL"] || again.getenv("IGLU_ENC_KEYS") != got.getenv("IGLU_ENC_KEYS") {
		t.Errorf("the next start: first start at %q, home %v, %v", address, again.home, again.err)
	}
	pool, err := store.Open(ctx, cfg.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	var provider string
	var fourEyes bool
	var admins int
	if err := errors.Join(config.Decode("identity.company_provider", &provider), config.Decode("admins.require_four_eyes", &fourEyes), config.Decode("admins.min_admins", &admins)); err != nil ||
		provider != "home" || fourEyes || admins != 1 {
		t.Errorf("provider %q, four eyes %v, %d admins, %v", provider, fourEyes, admins, err)
	}

	// Without its keys the database is of no use, and new ones would hide that.
	delete(env, "IGLU_BASE_URL")
	env["IGLU_DATA_DIR"] = t.TempDir()
	if _, end = begin(t, env); !strings.Contains(fmt.Sprint(waitFor(t, end).err), "enc-keys") {
		t.Error("the server starts without its keys")
	}
}

func TestAConfiguredServerNeverServesTheFirstStart(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir(), "IGLU_BASE_URL": "https://iglu.firm.example"}
	address, end := begin(t, env)
	if got := waitFor(t, end); address != "" || got.err != nil || got.home || got.getenv("IGLU_ENC_KEYS") != "" {
		t.Errorf("first start at %q, home %v, %v", address, got.home, got.err)
	}
	// Nor does one whose address was forgotten once people have used it.
	pool, err := store.Open(t.Context(), env["IGLU_DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Its configuration is not read yet, and one with a mistake must not have
	// moved the database to this version.
	if err := store.CheckMigrations(t.Context(), pool); err == nil {
		t.Error("the database is migrated before the configuration is read")
	}
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO users (display_name) VALUES ('Maya')"); err != nil {
		t.Fatal(err)
	}
	delete(env, "IGLU_BASE_URL")
	address, end = begin(t, env)
	if got := waitFor(t, end); address != "" || got.err != nil || got.home {
		t.Errorf("a used database: first start at %q, home %v, %v", address, got.home, got.err)
	}
}

func TestTheHomeDemoSetsItselfUp(t *testing.T) {
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_DEMO": "home"}
	address, end := begin(t, env)
	if got := waitFor(t, end); address != "" || got.err != nil || !got.home || got.getenv("IGLU_BASE_URL") != "http://localhost:8787" {
		t.Errorf("first start at %q, home %v, %v", address, got.home, got.err)
	}
}

// What the server could not start with is refused on its page, and nothing of
// it is kept.
func TestAnswersAreTriedBeforeTheyAreSaved(t *testing.T) {
	ctx := t.Context()
	url := storetest.NewDatabase(t)
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(roles.Sync(ctx, pool), groups.Sync(ctx, pool), policies.Sync(ctx, pool)); err != nil {
		t.Fatal(err)
	}
	keys, _ := keyring.Parse(testKeys)
	issuer := httptest.NewServer(http.NotFoundHandler())
	defer issuer.Close()
	found := proxmox.Found{Version: "9.3.1", Storages: []proxmox.Storage{{Name: "tank", Fits: true}, {Name: "local"}}}
	f := &firstStart{pool: pool, keys: keys, github: mock.GitHubToken{}, getenv: func(k string) string {
		return map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": testKeys}[k]
	},
		look: func(_ context.Context, _ home.Server, trusted string) (proxmox.Found, error) {
			if trusted != "AA" {
				return proxmox.Found{}, &proxmox.UntrustedError{Fingerprint: "AA"}
			}
			return found, nil
		}}
	atHome := home.Answers{Home: true, Address: "http://127.0.0.1:8787", TimeZone: "UTC", Name: "Robin", Passcode: "246810"}
	with := func(p home.Server) home.Answers { a := atHome; a.Proxmox = &p; return a }
	withToken := atHome
	withToken.GitHubToken = "wrong"
	pve := home.Server{Address: "https://127.0.0.1:1", TokenID: "iglu@pve!iglu", Secret: "s", Storage: "tank"} //nolint:gosec // G101: made up
	local := pve
	local.Storage = "local"
	firm := home.Answers{Address: "https://iglu.firm.example", TimeZone: "UTC", Company: home.Company{WorkspaceDomain: "ws.iglu.firm.example",
		Provider: identity.OIDC, ProviderName: "Firm ID", Issuer: issuer.URL, ClientID: "iglu", ClientSecret: "x", Admin: "iglu-admins"}}
	plain, nameless, noTenant := firm, firm, firm
	plain.Address, nameless.Company.WorkspaceDomain = "http://iglu.firm.example", "ws"
	noTenant.Company.Provider, noTenant.Company.Tenant = identity.Microsoft, "not a tenant"

	for name, c := range map[string]struct {
		answers       home.Answers
		trusted, page string
		says          string
	}{
		"a certificate nobody trusted":   {with(pve), "", "server", "trust it"},
		"a storage without save points":  {with(local), "AA", "server", "save points"},
		"no network for igloos":          {with(pve), "AA", "server", "network"},
		"a token that GitHub refuses":    {withToken, "", "github", "GitHub"},
		"a company without HTTPS":        {plain, "", "address", "https"},
		"a workspace domain of one word": {nameless, "", "address", "ws.iglu.firm.example"},
		"a provider that does not work":  {firm, "", "signin", ""},
		"a tenant that cannot be":        {noTenant, "", "signin", "tenant"},
	} {
		err := audit.New(pool, keys).InTx(ctx, func(ctx context.Context) error { return f.finish(ctx, c.answers, c.trusted) })
		var wrong *home.WrongError
		if !errors.As(err, &wrong) || wrong.Page != c.page || !strings.Contains(wrong.Message, c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
	var kept int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM installation) + (SELECT count(*) FROM settings) + (SELECT count(*) FROM users)").Scan(&kept); err != nil || kept != 0 {
		t.Errorf("%d rows were kept, %v", kept, err)
	}
}

// A sign-in provider left in the environment stands before the answers. The
// server would never start with it, and the first start runs only once.
func TestAnAnswerThatTheEnvironmentContradictsIsRefused(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, _ := keyring.Parse(testKeys)
	f := &firstStart{pool: pool, keys: keys, getenv: func(k string) string {
		return map[string]string{"IGLU_DATABASE_URL": "postgres://unused", "IGLU_ENC_KEYS": testKeys, "COMPANY_PROVIDER": "microsoft"}[k]
	}}
	err = audit.New(pool, keys).InTx(ctx, func(ctx context.Context) error {
		return f.finish(ctx, home.Answers{Home: true, Address: "http://127.0.0.1:8787", TimeZone: "UTC", Name: "Robin", Passcode: "246810"}, "")
	})
	var wrong *home.WrongError
	if !errors.As(err, &wrong) || wrong.Page != "ready" || !strings.Contains(wrong.Message, "COMPANY_PROVIDER") {
		t.Errorf("a home with a company's provider in the environment: %v", err)
	}
	if _, err := store.New(pool).Installation(ctx); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("an installation was kept: %v", err)
	}
}

func TestAHomeAndACompanyDoNotMix(t *testing.T) {
	for _, c := range []struct {
		home     bool
		provider string
		starts   bool
	}{{true, "home", true}, {false, "microsoft", true}, {false, "oidc", true}, {false, "home", false}, {true, "microsoft", false}} {
		err := sameKind(config{home: c.home}, func(_ string, into any) error { *into.(*identity.Provider) = identity.Provider(c.provider); return nil })
		if (err == nil) != c.starts {
			t.Errorf("home %v with the provider %s: %v", c.home, c.provider, err)
		}
	}
}

// A new entry in a catalogue may be used at once, and the audit log says that
// the policy changed.
func TestTheHomePolicyFollowsTheCatalogues(t *testing.T) {
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_DEMO": "home"}
	_, end := begin(t, env)
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	pool, err := store.Open(ctx, env["IGLU_DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := registerMockTemplate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, _ := keyring.Parse(mockKeys())
	pass := homePolicy(home.New(pool, keys), audit.New(pool, keys))
	for range 2 {
		if err := pass(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var changes int
	var allowed bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit_events WHERE action = 'home.policy'), fields->'igloos.allowed_templates' @> '["base"]' FROM policies WHERE name = 'Home'`).Scan(&changes, &allowed); err != nil || changes != 1 || !allowed {
		t.Errorf("%d changes, the template allowed: %v, %v", changes, allowed, err)
	}
}

// The installer for a server at home makes the template while its owner answers
// the assistant, and may have to start again before that (home spec §56).
func TestATemplateMayBeThereBeforeTheFirstStart(t *testing.T) {
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_DATA_DIR": t.TempDir()}
	pool, err := store.Open(ctx, env["IGLU_DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	spec, err := home.Keys(func(k string) string { return env[k] }, true)
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := keyring.Parse(spec)
	if _, err := pki.Load(ctx, pool, keys); err != nil {
		t.Fatal(err)
	}
	if err := registerMockTemplate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	address, end := begin(t, env)
	if address == "" {
		t.Fatalf("a template is no use of the database: %v", waitFor(t, end).err)
	}
	if status, body := browser(t, address)("POST", "/api/first-start/finish", `{"home":true,"time_zone":"Europe/London","name":"Robin","passcode":"246810"}`); status != 200 {
		t.Fatalf("finish = %d %s", status, body)
	}
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	var allowed bool
	if err := pool.QueryRow(ctx, `SELECT fields->'igloos.allowed_templates' @> '["base"]' FROM policies WHERE name = 'Home'`).Scan(&allowed); err != nil || !allowed {
		t.Errorf("the template is allowed: %v, %v", allowed, err)
	}
}

// The owner hears of a daily backup that fails, once.
func TestAFailingBackupIsTold(t *testing.T) {
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_DEMO": "home", "IGLU_ENC_KEYS": mockKeys()}
	_, end := begin(t, env)
	if got := waitFor(t, end); got.err != nil {
		t.Fatal(got.err)
	}
	pool := opened(t, env["IGLU_DATABASE_URL"])
	keys, _ := keyring.Parse(mockKeys())
	svc := home.New(pool, keys)
	svc.Getenv = from(env)
	if err := svc.SetBackupPassphrase(ctx, passphrase); err != nil {
		t.Fatal(err)
	}
	pass := homeBackup(svc, audit.New(pool, keys), notify.New(pool))
	folder := filepath.Join(t.TempDir(), "backups")
	if err := os.WriteFile(folder, nil, 0o600); err != nil { // no folder at all
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE installation SET backup_folder = $1", folder); err != nil {
		t.Fatal(err)
	}
	if first, second := pass(ctx), pass(ctx); first == nil || second == nil {
		t.Errorf("a folder that is a file: %v, %v", first, second)
	}
	if err := errors.Join(os.Remove(folder), os.Mkdir(folder, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := pass(ctx); err != nil {
		t.Error(err)
	}
	var told, made int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM notifications WHERE kind = 'home.backup_failed'), (SELECT count(*) FROM audit_events WHERE action = 'home.backup' AND details_json->>'to' = $1)`, folder).Scan(&told, &made); err != nil || told != 1 || made != 1 {
		t.Errorf("%d notices and %d backups, %v; want one of each", told, made, err)
	}
}

func TestAnotherProxmoxServerIsUsedFromTheNextStart(t *testing.T) {
	ctx := t.Context()
	env := map[string]string{"IGLU_DATABASE_URL": storetest.NewEmptyDatabase(t), "IGLU_MOCK": "1", "IGLU_DEMO": "home"}
	_, end := begin(t, env)
	if got := waitFor(t, end); got.err != nil || got.getenv("IGLU_PVE_TOKEN_SECRET") != "" {
		t.Fatal(got.err)
	}
	pool, err := store.Open(ctx, env["IGLU_DATABASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, _ := keyring.Parse(mockKeys())
	inUse := settings.New(pool)
	if err := inUse.Load(ctx); err != nil {
		t.Fatal(err)
	}
	save := homeProxmox(pool, home.New(pool, keys), true, inUse.Decode)
	server := home.Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "s3cret", Storage: "local"} //nolint:gosec // G101: made up
	if err := save(ctx, server, mockFingerprint); err == nil {
		t.Error("a storage without save points is saved")
	}
	server.Storage = proxmox.FakeStorage
	if err := audit.New(pool, keys).InTx(ctx, func(ctx context.Context) error { return save(ctx, server, mockFingerprint) }); err != nil {
		t.Fatal(err)
	}
	address := func(from *settings.Service) (out string) {
		t.Helper()
		if err := from.Decode("cluster.pve_url", &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := address(inUse); got != "" {
		t.Errorf("the running server is on %s already", got)
	}
	_, end = begin(t, env)
	next := settings.New(pool)
	if err := next.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if got := waitFor(t, end); got.err != nil || got.getenv("IGLU_PVE_TOKEN_SECRET") != "s3cret" || address(next) != server.Address {
		t.Errorf("the next start: %v, %s", got.err, address(next))
	}
}

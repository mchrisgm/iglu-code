package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/atrest"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/metrics/metricstest"
	"github.com/mchrisgm/iglu-code/internal/scim"
	"github.com/mchrisgm/iglu-code/internal/search"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/openid"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/privacy"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/sshgate"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

const origin = "https://iglu.firm.example"

// authServer is a mock-mode server on an empty database.
func authServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	sessions := identity.New(pool, keys, func() (time.Duration, time.Duration) { return 8 * time.Hour, 30 * time.Minute })
	// The mock cast holds its roles through Entra groups, as `make demo` does.
	roleMap, err := roles.ParseRoleMap(mock.RoleMap())
	if err == nil {
		err = roles.Sync(ctx, pool)
	}
	if err == nil {
		err = groups.Sync(ctx, pool)
	}
	if err == nil {
		err = policies.Sync(ctx, pool)
	}
	if err == nil {
		_, err = roles.ImportRoleMap(ctx, pool, roleMap)
	}
	if err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	invites := pending.New(pool)
	invites.Settings = config
	log := audit.New(pool, keys)
	exports := privacy.New(pool, log, settings.New(pool))
	exports.Staging = t.TempDir()
	sessions.Claim = invites.ClaimHook(log)
	access, memberships := roles.New(pool), groups.New(pool)
	memberships.KeepAdmins, sessions.KeepAdmins = access.KeepAdmins, access.KeepAdmins
	watch := alerts.New(pool, config)
	watch.Audit, watch.Notices, watch.Holders = log, notify.New(pool), access.HoldersOver
	watch.Compliance = func(ctx context.Context, person string) ([]string, error) {
		return access.HoldersAbout(ctx, "barriers.manage", person, "")
	}
	watch.Handlers = func(ctx context.Context, person, group string) ([]string, error) {
		return access.HoldersAbout(ctx, "alerts.manage", person, group)
	}
	issuer := func() string {
		now, _ := openid.Read(config.Decode)
		return now.Issuer
	}
	directory := scim.New(pool, log, config)
	directory.Issuer = func() string { return cmp.Or(issuer(), mock.MockIssuer) }
	directory.Base, directory.ClientIP, sessions.SignedIn, sessions.Admit = origin, ClientIP, directory.SignedIn, directory.Admit
	return New(Config{
		Alerts:            watch,
		SCIM:              directory,
		Identity:          sessions,
		CLITokens:         clitoken.New(pool),
		SSHKeys:           sshgate.NewKeys(pool),
		Keys:              keys,
		BaseURL:           origin,
		Roles:             access,
		Settings:          config,
		Groups:            memberships,
		Quotas:            quotas.New(pool),
		Policies:          policies.New(pool),
		EgressSets:        egress.NewSets(pool),
		NamingRules:       naming.NewRules(pool),
		RepoLocations:     projects.NewLocations(pool),
		BranchProtections: projects.NewProtections(pool),
		RepoTemplates:     templatesWithUploads(pool, keys),
		Projects:          projects.New(pool),
		Barriers:          barriers.New(pool, groups.New(pool)),
		Registries:        packages.NewRegistries(pool),
		DataSources:       datasources.NewCatalog(pool, func() []netip.Prefix { return nil }),
		DataAccess:        datasources.NewAccess(pool),
		DataCredentials:   datasources.NewCredentials(pool, keys),
		CABundles:         packages.NewCABundles(pool),
		SecretsCatalog:    secrets.NewCatalog(pool),
		PersonalSecrets:   secrets.NewPersonal(pool, keys),
		Profiles:          packages.NewProfiles(pool),
		CodeQuality:       codequality.NewProfiles(pool),
		AIProviders:       aiproviders.New(pool),
		Tickets:           ticketing.New(pool, origin, ticketing.NewFake("unset")),
		Learning:          learning.NewProgress(pool),
		Search:            search.New(pool),
		Pending:           invites,
		Privacy:           exports,
		Directory:         mock.Directory{},
		DLPPatterns:       downloads.NewPatterns(pool),
		Overrides:         overrides.New(pool),
		AccessRequests:    accessrequests.New(pool),
		AccessReviews:     accessreviews.New(pool),
		Export: &configio.Exporter{Keys: configio.NewKeys(pool, keys), Settings: settings.New(pool), Policies: policies.New(pool),
			Versions: changes.New(pool), Groups: groups.New(pool), Roles: roles.New(pool), Pool: pool, Version: "test", Now: time.Now,
			EgressSets: egress.NewSets(pool), Registries: packages.NewRegistries(pool), Profiles: packages.NewProfiles(pool),
			CABundles: packages.NewCABundles(pool), Secrets: secrets.NewCatalog(pool), Reviews: accessreviews.New(pool),
			DataSources: datasources.NewCatalog(pool, func() []netip.Prefix { return nil }), Audit: log,
			Entitlements: entitlements.NewService(pool, settings.New(pool)), Pending: invites},
		Entitlements: entitlements.NewService(pool, settings.New(pool)),
		Encryption:   atrest.New(pool, config.Decode),
		Audit:        log,
		Notify:       notify.New(pool),
		AllowedProviders: func() (allowed []identity.Provider) {
			_ = config.Decode("identity.login_providers", &allowed)
			return allowed
		},
		Providers: map[identity.Provider]identity.Authenticator{
			identity.Microsoft: mock.IdP(identity.Microsoft),
			identity.GitHub:    mock.IdP(identity.GitHub),
			identity.OIDC:      mock.OIDC{Issuer: issuer},
		},
		Mock: true,
	}), pool
}

// call sends one request the way a browser on the Iglu origin would.
func call(s *Server, method, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "iglu.firm.example"
	if method != http.MethodGet {
		req.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func cookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// signIn walks the whole flow for one mock person and returns the session cookie.
func signIn(t *testing.T, s *Server, provider, code string) *http.Cookie {
	t.Helper()
	start := call(s, http.MethodGet, "/auth/login/"+provider)
	loc, err := url.Parse(start.Header().Get("Location"))
	if start.Code != http.StatusFound || err != nil {
		t.Fatalf("login start = %d %q", start.Code, start.Header().Get("Location"))
	}
	done := call(s, http.MethodGet,
		"/auth/callback/"+provider+"?code="+code+"&state="+url.QueryEscape(loc.Query().Get("state")),
		cookie(start, loginCookie))
	if done.Code != http.StatusFound || done.Header().Get("Location") != "/" {
		t.Fatalf("callback = %d to %q, want 302 to /", done.Code, done.Header().Get("Location"))
	}
	session := cookie(done, sessionCookie)
	if session == nil {
		t.Fatal("callback set no session cookie")
	}
	return session
}

func count(t *testing.T, pool *pgxpool.Pool, table string) (n int) {
	t.Helper()
	// table is a constant from the test, never input.
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAuthProvidersListsWhatIsEnabled(t *testing.T) {
	s, _ := authServer(t)
	got := decode[AuthProviders](t, call(s, http.MethodGet, "/auth/providers"))
	if len(got.Providers) != 2 || got.Providers[0].Id != ProviderIDMicrosoft || got.Providers[0].Name != "Microsoft" || got.Providers[1].Name != "GitHub" || !got.Mock {
		t.Errorf("providers = %+v", got)
	}

	none := decode[AuthProviders](t, call(New(Config{InsecureDev: true}), http.MethodGet, "/auth/providers"))
	if none.Providers == nil || len(none.Providers) != 0 || none.Mock || !*none.InsecureDev || *got.InsecureDev {
		t.Errorf("with nothing configured: %+v, want an empty list", none)
	}
}

func TestLoginStartRedirectsWithAStateBoundToACookie(t *testing.T) {
	s, _ := authServer(t)
	rec := call(s, http.MethodGet, "/auth/login/microsoft")
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	state := loc.Query().Get("state")
	if loc.Path != "/mock/sign-in" || len(state) < 32 {
		t.Errorf("Location = %q, want the mock picker with a long random state", loc)
	}
	c := cookie(rec, loginCookie)
	if c == nil || len(c.Value) < 43 || stateOf(c) != state {
		t.Fatalf("login cookie = %+v, want a secret the state is derived from", c)
	}
	// The cookie's secret also proves the code exchange (PKCE), so it must
	// never appear in an address.
	if strings.Contains(loc.String(), c.Value) {
		t.Error("the login secret is in the redirect address")
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge != 600 || c.Domain != "" {
		t.Errorf("login cookie attributes = %+v", c)
	}
	if again := call(s, http.MethodGet, "/auth/login/microsoft"); stateOf(cookie(again, loginCookie)) == state {
		t.Error("two logins got the same state")
	}
}

func TestLoginStartRefusesAProviderThatIsNotEnabled(t *testing.T) {
	s := New(Config{Providers: map[identity.Provider]identity.Authenticator{identity.Microsoft: mock.IdP(identity.Microsoft)}})
	if rec := call(s, http.MethodGet, "/auth/login/github"); rec.Code != http.StatusNotFound {
		t.Errorf("disabled provider = %d, want 404", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/auth/login/okta"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown provider = %d, want 404", rec.Code)
	}
}

func TestLoginStartIsLimitedTo20AMinutePerClient(t *testing.T) {
	s, _ := authServer(t)
	for i := range loginRatePerMinute {
		if rec := call(s, http.MethodGet, "/auth/login/microsoft"); rec.Code != http.StatusFound {
			t.Fatalf("request %d = %d, want 302", i+1, rec.Code)
		}
	}
	rec := call(s, http.MethodGet, "/auth/login/microsoft")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("request 21 = %d (Retry-After %q), want 429", rec.Code, rec.Header().Get("Retry-After"))
	}
	if cookie(rec, loginCookie) != nil {
		t.Error("a refused login still set the state cookie")
	}
}

func TestSignInSetsAHardenedSessionCookieAndMeAnswers(t *testing.T) {
	s, _ := authServer(t)
	before := metricstest.Total(metrics.Logins, "provider", "microsoft", "outcome", "success")
	session := signIn(t, s, "microsoft", "alice")
	if metricstest.Total(metrics.Logins, "provider", "microsoft", "outcome", "success") < before+1 {
		t.Error("the sign-in was not counted for /metrics")
	}
	if !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteLaxMode || session.Path != "/" || session.Domain != "" {
		t.Errorf("session cookie attributes = %+v", session)
	}
	if sessionCookie != "__Host-iglu" {
		t.Errorf("session cookie is named %q, want __Host-iglu (spec §4)", sessionCookie)
	}

	rec := call(s, http.MethodGet, "/api/me", session)
	me := decode[Me](t, rec)
	if rec.Code != http.StatusOK || me.DisplayName != "Alice Adams" || me.AuthProvider != SessionProviderMicrosoft || me.Email == nil || *me.Email != "alice@firm.example" {
		t.Errorf("GET /api/me = %d %+v", rec.Code, me)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}
}

func TestCallbackClearsTheStateCookie(t *testing.T) {
	s, _ := authServer(t)
	start := call(s, http.MethodGet, "/auth/login/github")
	state := cookie(start, loginCookie)
	done := call(s, http.MethodGet, "/auth/callback/github?code=hugo&state="+stateOf(state), state)
	if c := cookie(done, loginCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("state cookie after the callback = %+v, want it deleted", c)
	}
}

func TestCallbackRefusesWithoutTheMatchingState(t *testing.T) {
	s, pool := authServer(t)
	start := call(s, http.MethodGet, "/auth/login/microsoft")
	state := cookie(start, loginCookie)

	for name, rec := range map[string]*httptest.ResponseRecorder{
		"no cookie":        call(s, http.MethodGet, "/auth/callback/microsoft?code=alice&state="+stateOf(state)),
		"wrong state":      call(s, http.MethodGet, "/auth/callback/microsoft?code=alice&state=forged", state),
		"no state":         call(s, http.MethodGet, "/auth/callback/microsoft?code=alice", state),
		"unknown code":     call(s, http.MethodGet, "/auth/callback/microsoft?code=mallory&state="+stateOf(state), state),
		"provider error":   call(s, http.MethodGet, "/auth/callback/microsoft?error=access_denied&state="+stateOf(state), state),
		"other provider":   call(s, http.MethodGet, "/auth/callback/github?code=mallory&state="+stateOf(state), state),
		"no code at all":   call(s, http.MethodGet, "/auth/callback/microsoft?state="+stateOf(state), state),
		"empty everything": call(s, http.MethodGet, "/auth/callback/microsoft"),
	} {
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/sign-in?error=sign_in_failed" {
			t.Errorf("%s: %d to %q, want 302 to /sign-in?error=sign_in_failed", name, rec.Code, rec.Header().Get("Location"))
		}
		if cookie(rec, sessionCookie) != nil {
			t.Errorf("%s: a session cookie was set", name)
		}
	}
	if n := count(t, pool, "users"); n != 0 {
		t.Errorf("users = %d after only failed sign-ins", n)
	}
}

func TestCallbackTellsASuspendedPersonTheyHaveNoAccess(t *testing.T) {
	s, pool := authServer(t)
	signIn(t, s, "microsoft", "alice")
	if _, err := pool.Exec(context.Background(), "UPDATE users SET status = 'suspended', suspended_reason = 'manual'"); err != nil {
		t.Fatal(err)
	}
	start := call(s, http.MethodGet, "/auth/login/microsoft")
	state := cookie(start, loginCookie)
	rec := call(s, http.MethodGet, "/auth/callback/microsoft?code=alice&state="+stateOf(state), state)
	if rec.Header().Get("Location") != "/sign-in?error=access_denied" || cookie(rec, sessionCookie) != nil {
		t.Errorf("suspended sign-in went to %q", rec.Header().Get("Location"))
	}
}

func TestMeRequiresASession(t *testing.T) {
	s, _ := authServer(t)
	// Cookies a browser sends back carry only a name and a value.
	for name, cookies := range map[string][]*http.Cookie{
		"no cookie":      nil,
		"unknown cookie": {{Name: sessionCookie, Value: strings.Repeat("A", 43)}}, //nolint:gosec // G124: request cookie
		"empty cookie":   {{Name: sessionCookie, Value: ""}},                      //nolint:gosec // G124: request cookie
	} {
		rec := call(s, http.MethodGet, "/api/me", cookies...)
		if rec.Code != http.StatusUnauthorized || decode[Error](t, rec).Error != "unauthenticated" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
}

// Someone who was signed out asks why. The log has to tell a session that ended
// from a browser that sent no cookie.
func TestARequestWhoseSessionHasEndedIsLogged(t *testing.T) {
	s, _ := authServer(t)
	logs := captureLogs(t)
	for sent, cookies := range map[bool][]*http.Cookie{
		true:  {{Name: sessionCookie, Value: strings.Repeat("A", 43)}}, //nolint:gosec // G124: request cookie
		false: nil,
	} {
		before := len(logs())
		call(s, http.MethodGet, "/api/me", cookies...)
		found := slices.ContainsFunc(logs()[before:], func(line map[string]any) bool { return line["event"] == "auth.session_ended" })
		if found != sent {
			t.Errorf("with a cookie: %t, logged: %t", sent, found)
		}
	}
}

// What a page asks by itself, with nobody at it, is not use of the session.
func TestABackgroundRequestIsNotUse(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	used := func(header, value string) bool {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `UPDATE sessions SET last_seen_at = now() - interval '5 minutes'`); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		req.AddCookie(alice)
		if header != "" {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s = %d", header, value, rec.Code)
		}
		var yes bool
		if err := pool.QueryRow(t.Context(), `SELECT last_seen_at > now() - interval '1 minute' FROM sessions`).Scan(&yes); err != nil {
			t.Fatal(err)
		}
		return yes
	}
	if !used("", "") {
		t.Error("a person's request is not use")
	}
	for header, value := range map[string]string{"Iglu-Background": "1", "Accept": "text/event-stream", "Upgrade": "websocket"} {
		if used(header, value) {
			t.Errorf("a request with %s: %s is use", header, value)
		}
	}
}

func TestLogoutEndsTheSessionAndClearsTheCookie(t *testing.T) {
	s, _ := authServer(t)
	session := signIn(t, s, "microsoft", "alice")
	rec := call(s, http.MethodPost, "/auth/logout", session)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want 204", rec.Code)
	}
	if c := cookie(rec, sessionCookie); c == nil || c.MaxAge >= 0 {
		t.Errorf("session cookie after logout = %+v, want it deleted", c)
	}
	if rec := call(s, http.MethodGet, "/api/me", session); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old cookie still works after logout: %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, "/auth/logout"); rec.Code != http.StatusNoContent {
		t.Errorf("logout with no session = %d, want 204", rec.Code)
	}
}

func TestChangesNeedAnOriginThatMatchesTheHost(t *testing.T) {
	// Spec §4: the cookie is SameSite=Lax, and on top of that a request that
	// changes something must come from Iglu's own pages.
	s, _ := authServer(t)
	session := signIn(t, s, "microsoft", "alice")
	for name, header := range map[string]string{"missing": "", "other site": "https://evil.example", "look-alike": "https://iglu.firm.example.evil.example", "null": "null"} {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
		req.Host = "iglu.firm.example"
		if header != "" {
			req.Header.Set("Origin", header)
		}
		req.AddCookie(session)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "bad_origin" {
			t.Errorf("Origin %s: %d %s, want 403 bad_origin", name, rec.Code, rec.Body.String())
		}
	}
	if rec := call(s, http.MethodGet, "/api/me", session); rec.Code != http.StatusOK {
		t.Errorf("a refused logout still ended the session: %d", rec.Code)
	}
}

func TestChangesWithABodyMustBeJSON(t *testing.T) {
	s, _ := authServer(t)
	req := httptest.NewRequest(http.MethodPost, "/auth/logout", strings.NewReader("a=b"))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("form post = %d, want 415", rec.Code)
	}
}

func TestMockPeopleOnlyExistInMockMode(t *testing.T) {
	s, _ := authServer(t)
	rec := call(s, http.MethodGet, "/api/mock/people?provider=github")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":"hugo"`) {
		t.Errorf("mock people = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(New(Config{}), http.MethodGet, "/api/mock/people?provider=github"); rec.Code != http.StatusNotFound {
		t.Errorf("outside mock mode = %d, want 404", rec.Code)
	}
}

func TestOnlyProvidersTheSettingAllowsAreOffered(t *testing.T) {
	allowed := []identity.Provider{identity.GitHub}
	_, pool := authServer(t)
	s := New(Config{
		Export: &configio.Exporter{Pool: pool}, // the sign-in limit is kept there
		Providers: map[identity.Provider]identity.Authenticator{
			identity.Microsoft: mock.IdP(identity.Microsoft),
			identity.GitHub:    mock.IdP(identity.GitHub),
		},
		AllowedProviders: func() []identity.Provider { return allowed },
	})
	listed := func() []string {
		var ids []string
		for _, p := range decode[AuthProviders](t, call(s, http.MethodGet, "/auth/providers")).Providers {
			ids = append(ids, string(p.Id))
		}
		return ids
	}

	if got := listed(); len(got) != 1 || got[0] != "github" {
		t.Errorf("providers = %q, want [github]", got)
	}
	if rec := call(s, http.MethodGet, "/auth/login/microsoft"); rec.Code != http.StatusNotFound {
		t.Errorf("login start for a provider that is not allowed = %d, want 404", rec.Code)
	}
	// A sign-in already under way must not finish once the provider is turned off.
	start := call(s, http.MethodGet, "/auth/login/github")
	state := cookie(start, loginCookie)
	allowed = nil
	rec := call(s, http.MethodGet, "/auth/callback/github?code=hugo&state="+stateOf(state), state)
	if loc := rec.Header().Get("Location"); loc != "/sign-in?error=sign_in_failed" {
		t.Errorf("callback after the provider was turned off went to %q", loc)
	}
	if got := listed(); len(got) != 0 {
		t.Errorf("providers = %q after the change, want none: the setting applies at once", got)
	}
}

// stateOf is the state a browser holding login cookie c was sent away with.
func stateOf(c *http.Cookie) string { return loginState(c.Value) }

// secretRecorder is a provider that records what the API hands it.
type secretRecorder struct{ authSecret, exchangeSecret string }

func (r *secretRecorder) AuthURL(state, secret string) string {
	r.authSecret = secret
	return "https://idp.example/authorize?state=" + state
}

func (r *secretRecorder) Exchange(_ context.Context, _, secret string) (identity.Profile, error) {
	r.exchangeSecret = secret
	return identity.Profile{}, errors.New("stop here")
}

func TestTheProviderGetsTheSameLoginSecretAtBothEnds(t *testing.T) {
	s, _ := authServer(t)
	r := &secretRecorder{}
	s.providers[identity.Microsoft] = r

	start := call(s, http.MethodGet, "/auth/login/microsoft")
	c := cookie(start, loginCookie)
	call(s, http.MethodGet, "/auth/callback/microsoft?code=x&state="+stateOf(c), c)
	if r.authSecret == "" || r.authSecret != c.Value || r.exchangeSecret != c.Value {
		t.Errorf("secrets: at start %q, at exchange %q, cookie %q; want all equal", r.authSecret, r.exchangeSecret, c.Value)
	}
}

func TestCallbackSendsAConditionalAccessRefusalToItsOwnPage(t *testing.T) {
	const ref = "7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
	s, _ := authServer(t)
	refuse := func(provider, description string) string {
		start := call(s, http.MethodGet, "/auth/login/"+provider)
		c := cookie(start, loginCookie)
		rec := call(s, http.MethodGet, "/auth/callback/"+provider+"?error=access_denied&state="+stateOf(c)+
			"&error_description="+url.QueryEscape(description), c)
		return rec.Header().Get("Location")
	}

	if got := refuse("microsoft", "AADSTS53000: Device is not compliant. Correlation ID: "+ref+" Timestamp: now"); got != "/sign-in?error=policy&ref="+ref {
		t.Errorf("device policy refusal went to %q", got)
	}
	if got := refuse("microsoft", "AADSTS53003: Blocked. Correlation ID: \"><script>"); got != "/sign-in?error=policy" {
		t.Errorf("refusal with a forged reference went to %q", got)
	}
	if got := refuse("microsoft", "AADSTS65004: User declined to consent."); got != "/sign-in?error=sign_in_failed" {
		t.Errorf("an ordinary refusal went to %q", got)
	}
	// Only Microsoft has conditional access; the same text from GitHub is nothing special.
	if got := refuse("github", "AADSTS53000: Device is not compliant."); got != "/sign-in?error=sign_in_failed" {
		t.Errorf("GitHub refusal went to %q", got)
	}
}

func TestCallbackIgnoresAPolicyErrorWithoutTheBrowsersOwnState(t *testing.T) {
	s, _ := authServer(t)
	rec := call(s, http.MethodGet, "/auth/callback/microsoft?error=access_denied&state=forged&error_description="+
		url.QueryEscape("AADSTS53000: Device is not compliant."))
	if got := rec.Header().Get("Location"); got != "/sign-in?error=sign_in_failed" {
		t.Errorf("a forged link reached the policy page: %q", got)
	}
}

// refuser is a provider that vouches for nobody: the person is real, but the
// provider's own rule (GitHub organisation membership) keeps them out.
type refuser struct{}

func (refuser) AuthURL(state, _ string) string { return "https://idp.example/authorize?state=" + state }

func (refuser) Exchange(context.Context, string, string) (identity.Profile, error) {
	return identity.Profile{}, fmt.Errorf("not a member: %w", identity.ErrDenied)
}

func TestCallbackTellsAPersonTheProviderKeepsOutTheyHaveNoAccess(t *testing.T) {
	s, pool := authServer(t)
	s.providers[identity.GitHub] = refuser{}

	start := call(s, http.MethodGet, "/auth/login/github")
	c := cookie(start, loginCookie)
	rec := call(s, http.MethodGet, "/auth/callback/github?code=x&state="+stateOf(c), c)
	if rec.Header().Get("Location") != "/sign-in?error=access_denied" || cookie(rec, sessionCookie) != nil {
		t.Errorf("refused sign-in went to %q", rec.Header().Get("Location"))
	}
	if n := count(t, pool, "users"); n != 0 {
		t.Errorf("users = %d after a refused sign-in", n)
	}
}

func TestMeListsThePermissionsOfTheSession(t *testing.T) {
	s, pool := authServer(t)
	carol := decode[Me](t, call(s, http.MethodGet, "/api/me", signIn(t, s, "microsoft", "carol")))
	if !slices.IsSorted(carol.Permissions) || len(slices.Compact(slices.Clone(carol.Permissions))) != len(carol.Permissions) {
		t.Errorf("an admin's permissions are not sorted and unique: %v", carol.Permissions)
	}
	for _, p := range []string{"settings.manage", "igloos.quarantine", "system.read"} {
		if !slices.Contains(carol.Permissions, p) {
			t.Errorf("an admin lacks %s: %v", p, carol.Permissions)
		}
	}
	if slices.Contains(carol.Permissions, "command_audit.read") {
		t.Error("an admin holds command_audit.read")
	}

	alice := call(s, http.MethodGet, "/api/me", signIn(t, s, "microsoft", "alice"))
	if !strings.Contains(alice.Body.String(), `"permissions":[]`) {
		t.Errorf("a person with no role: %s, want an empty list", alice.Body.String())
	}

	// A role given to a GitHub-only person does not count in their session.
	hugo := signIn(t, s, "github", "hugo")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'admin' AND u.display_name = 'Hugo Hale'`); err != nil {
		t.Fatal(err)
	}
	if got := decode[Me](t, call(s, http.MethodGet, "/api/me", hugo)); len(got.Permissions) != 0 {
		t.Errorf("a GitHub session holds %v", got.Permissions)
	}
}

// templatesWithUploads is the repository templates catalogue with uploaded
// starters sealed with keys, as the server wires it.
func templatesWithUploads(pool *pgxpool.Pool, keys *keyring.Keyring) *projects.Templates {
	t := projects.NewTemplates(pool)
	t.Archives = projects.NewArchives(pool, keys)
	return t
}

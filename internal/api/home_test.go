package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/home"
	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

const homeOrigin = "http://192.168.1.20:8080"

// homeServer is a server in home mode, whose owner is Robin with the passcode 246810.
func homeServer(t *testing.T) (*Server, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	s, pool := authServer(t)
	s.home = home.New(pool, s.keys)
	s.identity.Limits = func(context.Context, string, bool) (time.Duration, time.Duration, error) {
		return 10 * 365 * 24 * time.Hour, DeviceIdle, nil
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"home"'), ('identity.login_providers', '["home"]'),
		('identity.link_only_providers', '["github"]'), ('admins.require_four_eyes', 'false'), ('admins.min_admins', '1')
		ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	token, err := s.identity.SignIn(ctx, home.OwnerProfile("Robin"), identity.Client{})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.identity.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.home.Save(ctx, home.Setup{Home: true, OwnerID: owner.UserID, Passcode: "246810"}); err != nil {
		t.Fatal(err)
	}
	if err := s.home.GiveRights(ctx, owner.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.home.SyncPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	return s, pool
}

// nearby sends one request as a browser on the home network does.
func nearby(s *Server, method, path, body string, change func(*http.Request), cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = strings.TrimPrefix(homeOrigin, "http://")
	req.RemoteAddr = "192.168.1.77:50000"
	if method != http.MethodGet {
		req.Header.Set("Origin", homeOrigin)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	if change != nil {
		change(req)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func enter(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("the passcode = %d %s, want 200", rec.Code, rec.Body)
	}
	return cookie(rec, "iglu")
}

func TestThePasscodeStartsADevicesSession(t *testing.T) {
	ctx := context.Background()
	s, pool := homeServer(t)

	providers := decode[GetAuthProviders200JSONResponse](t, nearby(s, http.MethodGet, "/auth/providers", "", nil))
	if !providers.Home || len(providers.Providers) != 0 {
		t.Errorf("the sign-in page gets %+v, want home and no provider's button", providers)
	}
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"135791"}`, nil); rec.Code != http.StatusUnauthorized || cookie(rec, "iglu") != nil {
		t.Errorf("a wrong passcode = %d %s, want 401 and no cookie", rec.Code, rec.Body)
	}

	rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil)
	device := cookie(rec, "iglu")
	if rec.Code != http.StatusOK || device == nil {
		t.Fatalf("the passcode = %d %s, want 200 and a cookie", rec.Code, rec.Body)
	}
	// Over plain HTTP a browser refuses a __Host- name and a Secure cookie.
	if device.Secure || !device.HttpOnly || device.SameSite != http.SameSiteLaxMode || device.Path != "/" || device.Domain != "" {
		t.Errorf("over HTTP the cookie is %+v", device)
	}
	// It outlives the browser: a device is remembered (§44.2).
	if device.MaxAge < 180*24*60*60 {
		t.Errorf("the cookie goes after %d s, want at least 180 days", device.MaxAge)
	}

	me := decode[GetMe200JSONResponse](t, nearby(s, http.MethodGet, "/api/me", "", nil, device))
	if !me.Home || me.DisplayName != "Robin" || me.AuthProvider != SessionProviderHome || me.CompanyProvider != ProviderIDHome {
		t.Errorf("GET /api/me = %+v", me)
	}
	for _, p := range roles.Catalogue() {
		if !slices.Contains(me.Permissions, string(p.Name)) {
			t.Errorf("the owner does not hold %s", p.Name)
		}
	}

	var denied, success, told int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE outcome = 'denied'), count(*) FILTER (WHERE outcome = 'success')
		FROM audit_events WHERE action = 'auth.passcode'`).Scan(&denied, &success); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'device.new'`).Scan(&told); err != nil {
		t.Fatal(err)
	}
	if denied != 1 || success != 1 || told != 1 {
		t.Errorf("audit: %d denied, %d success; %d notices; want 1 of each", denied, success, told)
	}

	// The same browser again replaces its session, and is no new device.
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil, device); rec.Code != http.StatusOK {
		t.Fatalf("again = %d", rec.Code)
	}
	if rec := nearby(s, http.MethodGet, "/api/me", "", nil, device); rec.Code != http.StatusUnauthorized {
		t.Errorf("the replaced session = %d, want 401", rec.Code)
	}
}

func TestADeviceGoesBackToTheSiteItCameFor(t *testing.T) {
	s, _ := homeServer(t)
	asked := nearby(s, http.MethodGet, "/sites/open?name=kitchen&next=/x", "", nil)
	back := cookie(asked, "iglu-return")
	if asked.Header().Get("Location") != "/sign-in" || back == nil {
		t.Fatalf("a site without the passcode = %d to %q", asked.Code, asked.Header().Get("Location"))
	}
	for want, with := range map[string][]*http.Cookie{"/": nil, "/sites/open?name=kitchen&next=%2Fx": {back}} {
		rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil, with...)
		if got := decode[EnterPasscode200JSONResponse](t, rec).Location; got != want {
			t.Errorf("the passcode leads to %q, want %q", got, want)
		}
	}
}

func TestThePasscodeOverHTTPSGetsTheStrictCookie(t *testing.T) {
	s, _ := homeServer(t)
	secure := func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }
	rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, secure)
	device := cookie(rec, sessionCookie)
	if rec.Code != http.StatusOK || device == nil || !device.Secure || cookie(rec, "iglu") != nil {
		t.Fatalf("over HTTPS = %d, cookie %+v", rec.Code, device)
	}
	if rec := nearby(s, http.MethodGet, "/api/me", "", secure, device); rec.Code != http.StatusOK {
		t.Errorf("GET /api/me over HTTPS = %d", rec.Code)
	}
}

func TestAPasscodeIsTakenFromTheHomeNetworkOnly(t *testing.T) {
	s, _ := homeServer(t)
	far := func(r *http.Request) { r.RemoteAddr = "203.0.113.9:443" }
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, far); rec.Code != http.StatusForbidden {
		t.Errorf("from the internet = %d %s, want 403", rec.Code, rec.Body)
	}
	forwarded := func(r *http.Request) { r.Header.Set("X-Forwarded-For", "203.0.113.9") }
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, forwarded); rec.Code != http.StatusForbidden {
		t.Errorf("through a proxy from the internet = %d, want 403", rec.Code)
	}
	device := enter(t, s)
	if rec := nearby(s, http.MethodPut, "/api/home/passcode", `{"current":"246810","anywhere":true}`, nil, device); rec.Code != http.StatusNoContent {
		t.Fatalf("allowing other addresses = %d %s", rec.Code, rec.Body)
	}
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, far); rec.Code != http.StatusOK {
		t.Errorf("from the internet once allowed = %d, want 200", rec.Code)
	}
	if got := decode[GetHome200JSONResponse](t, nearby(s, http.MethodGet, "/api/home", "", nil, device)); !got.PasscodeAnywhere || got.Name != "Robin" {
		t.Errorf("GET /api/home = %+v", got)
	}
}

func TestTheOwnerChangesThePasscode(t *testing.T) {
	s, _ := homeServer(t)
	device, other := enter(t, s), enter(t, s)
	change := func(body string) int {
		return nearby(s, http.MethodPut, "/api/home/passcode", body, nil, device).Code
	}
	if got := change(`{"current":"000001","passcode":"975310"}`); got != http.StatusForbidden {
		t.Errorf("with a wrong passcode = %d, want 403", got)
	}
	if got := change(`{"current":"246810","passcode":"123456"}`); got != http.StatusBadRequest {
		t.Errorf("a passcode that is easy to guess = %d, want 400", got)
	}
	if got := change(`{"current":"246810","passcode":"975310","sign_out_others":true}`); got != http.StatusNoContent {
		t.Fatalf("a new passcode = %d, want 204", got)
	}
	if rec := nearby(s, http.MethodGet, "/api/me", "", nil, other); rec.Code != http.StatusUnauthorized {
		t.Errorf("another device after that = %d, want 401", rec.Code)
	}
	if rec := nearby(s, http.MethodGet, "/api/me", "", nil, device); rec.Code != http.StatusOK {
		t.Errorf("this device after that = %d, want 200", rec.Code)
	}
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"975310"}`, nil); rec.Code != http.StatusOK {
		t.Errorf("the new passcode = %d, want 200", rec.Code)
	}
}

func TestTheOwnerSwitchesFeatures(t *testing.T) {
	s, pool := homeServer(t)
	device := enter(t, s)
	on := func(rec *httptest.ResponseRecorder) map[string]bool {
		out := map[string]bool{}
		for _, f := range decode[GetHomeFeatures200JSONResponse](t, rec).Features {
			out[f.Id] = f.On
		}
		return out
	}
	if got := on(nearby(s, http.MethodGet, "/api/home/features", "", nil, device)); len(got) != len(home.Features) || !got["docker"] || !got["jobs"] {
		t.Fatalf("features = %v, want all of them on", got)
	}
	if rec := nearby(s, http.MethodPut, "/api/home/features", `{"off":["rockets"]}`, nil, device); rec.Code != http.StatusBadRequest {
		t.Errorf("a feature that does not exist = %d, want 400", rec.Code)
	}
	if got := on(nearby(s, http.MethodPut, "/api/home/features", `{"off":["docker"]}`, nil, device)); got["docker"] || !got["jobs"] {
		t.Errorf("after switching Docker off = %v", got)
	}
	var kept int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'home.features' AND details_json->'off' = '["docker"]'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Errorf("%d audit events, want 1", kept)
	}
}

func TestACompanyHasNoHome(t *testing.T) {
	s, _ := authServer(t)
	alice := signIn(t, s, "microsoft", "carol")
	for _, path := range []string{"/api/home", "/api/home/features", "/api/home/https", "/iglu.crt"} {
		if rec := call(s, http.MethodGet, path, alice); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s at a company = %d, want 404", path, rec.Code)
		}
	}
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a passcode at a company = %d, want 404", rec.Code)
	}
	if me := decode[GetMe200JSONResponse](t, call(s, http.MethodGet, "/api/me", alice)); me.Home {
		t.Error("GET /api/me says home at a company")
	}
	// A company's cookies stay strict whatever a request says about itself.
	plain := func(r *http.Request) { r.Host, r.RemoteAddr = "iglu.firm.example", "10.0.0.9:1" }
	if rec := nearby(s, http.MethodGet, "/auth/login/microsoft", "", plain); cookie(rec, loginCookie) == nil {
		t.Error("a company's sign-in lost its __Host- cookie over plain HTTP")
	}
	// The value home is for the first start alone (§44.1).
	rec := nearby(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"identity.company_provider","value":"home"},{"key":"identity.login_providers","value":["home","microsoft"]}]}`,
		func(r *http.Request) { r.Host = "iglu.firm.example"; r.Header.Set("Origin", origin) }, alice)
	if rec.Code/100 == 2 || !strings.Contains(rec.Body.String(), "first start") {
		t.Errorf("setting home at a company = %d %s, want a refusal", rec.Code, rec.Body)
	}
	if got := providersOffered(t, s, alice); !slices.Equal(got, []string{"microsoft", "oidc"}) {
		t.Errorf("a company may choose from %v, want no home", got)
	}
}

// providersOffered is what Admin → Settings offers as the company sign-in.
func providersOffered(t *testing.T, s *Server, device *http.Cookie) []string {
	t.Helper()
	for _, def := range decode[SettingsRegistry](t, call(s, http.MethodGet, "/api/admin/settings/registry", device)).Settings {
		if def.Key == "identity.company_provider" {
			return *def.Allowed
		}
	}
	t.Fatal("no identity.company_provider among the settings")
	return nil
}

func TestAHomeStaysOne(t *testing.T) {
	s, _ := homeServer(t)
	device := enter(t, s)
	if got := providersOffered(t, s, device); !slices.Equal(got, []string{"home"}) {
		t.Errorf("a home may choose from %v, want home alone", got)
	}
	rec := nearby(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"identity.company_provider","value":"microsoft"}]}`, func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }, device)
	if rec.Code/100 == 2 || !strings.Contains(rec.Body.String(), "first start") {
		t.Errorf("setting a company's sign-in at home = %d %s, want a refusal", rec.Code, rec.Body)
	}
}

// A home is one person (D-977): several need accounts, which a company has.
func TestNobodyElseGetsIntoAHome(t *testing.T) {
	s, pool := homeServer(t)
	device := enter(t, s)
	ask := func(path, body string) *httptest.ResponseRecorder {
		return nearby(s, http.MethodPost, path, body, func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) }, device)
	}
	if rec := ask("/api/admin/pending-users", `{"email":"sam@firm.example"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "one person") {
		t.Errorf("an invitation at home = %d %s", rec.Code, rec.Body)
	}
	var role, sam string
	if err := pool.QueryRow(t.Context(), `INSERT INTO users (display_name) VALUES ('Sam') RETURNING id::text, (SELECT id::text FROM roles WHERE name = 'admin')`).Scan(&sam, &role); err != nil {
		t.Fatal(err)
	}
	if rec := ask("/api/admin/role-assignments", `{"role_id":"`+role+`","principal_type":"user","principal_id":"`+sam+`","scope":{"type":"global"}}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "one person") {
		t.Errorf("a role for others at home = %d %s", rec.Code, rec.Body)
	}

	secret, err := s.identity.SetUpBreakGlass(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	password, _, err := s.identity.EnableBreakGlass(t.Context(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, err := identity.TOTPCode(secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec := ask("/auth/break-glass", `{"password":"`+password+`","code":"`+code+`"}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("the break-glass account at home = %d %s, want a refusal", rec.Code, rec.Body)
	}
}

// There is nobody to ask, and the features have switches.
func TestNothingIsRequestedAtHome(t *testing.T) {
	s, _ := homeServer(t)
	rec := nearby(s, http.MethodGet, "/api/me/access-requests/fields", "", nil, enter(t, s))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"fields":[]`) {
		t.Errorf("what can be requested = %d %.200s, want nothing", rec.Code, rec.Body)
	}
}

// Issue #451: at home an assistant may do everything from the start (assistants' spec §52).
func TestAnAssistantRunsAHomeAsItsOwner(t *testing.T) {
	s, pool := homeServer(t)
	s.cliTokens = clitoken.New(pool)
	device := enter(t, s)
	at := decode[ProtectedResource](t, nearby(s, http.MethodGet, "/.well-known/oauth-protected-resource"+mcpPath, "", nil))
	if want := homeOrigin + mcpPath; at.Resource != want || !slices.Equal(at.AuthorizationServers, []string{homeOrigin}) {
		t.Errorf("the address is %s with sign-in at %s, want the one that was asked, %s", at.Resource, at.AuthorizationServers, want)
	}
	rec := nearby(s, http.MethodPost, "/api/me/assistant-keys", `{"name":"laptop","days":365,"rights":["mcp","mcp:work","mcp:admin"]}`, nil, device)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a key = %d %s", rec.Code, rec.Body)
	}
	// Months after the passcode, which a device is asked for once.
	if _, err := pool.Exec(t.Context(), "UPDATE cli_tokens SET authenticated_at = now() - interval '100 days'"); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, mcpPath, nil)
	r.Header.Set("Authorization", "Bearer "+decode[struct{ Key string }](t, rec).Key)
	ctx := t.Context()
	got, err := s.assistantSession(&ctx, r)
	if err != nil || !got.Admin() || time.Since(got.AuthenticatedAt) > time.Minute {
		t.Errorf("the owner's assistant has the session %+v, %v", got, err)
	}
	if _, err := oneOperation(got, "setHomePasscode"); err == nil {
		t.Error("an assistant may change the passcode")
	}
	if _, err := oneOperation(got, "setHomeFeatures"); err != nil {
		t.Errorf("an assistant may not switch a feature: %v", err)
	}
	if _, err := oneOperation(identity.Session{AuthProvider: cliProvider}, "getHome"); err == nil {
		t.Error("Home settings are offered to an assistant without the owner's admin rights")
	}
}

// Extension spec §47: an app opens on a port of the address that the browser
// used, not on the one from the first start.
func TestAnIglooAtHomeOpensOnAPort(t *testing.T) {
	s, pool := homeServer(t)
	ports, err := homeports.New(pool, "http://10.0.0.5:8787")
	if err != nil {
		t.Fatal(err)
	}
	s.workspace = workspace.New(pool, s.identity, workspace.Config{Ports: ports})
	device := enter(t, s)
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, status)
		SELECT owner_id, 'risk', 'running' FROM installation RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if rec := nearby(s, http.MethodGet, "/api/igloos/"+id+"/open", "", nil, device); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "IGLU_HOME_PORTS") {
		t.Errorf("without a free port = %d %s", rec.Code, rec.Body)
	}
	for _, ln := range ports.Listen(t.Context(), 0, 0) { // any port that is free
		defer func() { _ = ln.Close() }()
	}
	rec := nearby(s, http.MethodGet, "/api/igloos/"+id+"/open", "", nil, device)
	if at := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.HasPrefix(at, "http://192.168.1.20:") || strings.HasPrefix(at, homeOrigin) {
		t.Errorf("open = %d to %q %s", rec.Code, at, rec.Body)
	}
}

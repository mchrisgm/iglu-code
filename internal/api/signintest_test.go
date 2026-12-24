package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/openid"
)

const oidcTest = "/api/admin/sign-in-test"

// testSignIn runs Test sign-in as from, who picks code in the mock picker.
func testSignIn(t *testing.T, s *Server, from *http.Cookie, code string) *httptest.ResponseRecorder {
	t.Helper()
	start := send(s, http.MethodPost, oidcTest, "", from)
	if start.Code != http.StatusOK {
		t.Fatalf("starting the test = %d %s", start.Code, start.Body)
	}
	to, err := url.Parse(decode[struct{ Location string }](t, start).Location)
	if err != nil {
		t.Fatal(err)
	}
	return call(s, http.MethodGet, "/auth/callback/oidc?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(to.Query().Get("state")), from, cookie(start, loginCookie))
}

// oidcOn offers OpenID Connect sign-in to people, past the checks an admin gets.
func oidcOn(t *testing.T, s *Server, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('identity.login_providers', '["microsoft","github","oidc"]')
		ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Extension spec §41.3, criterion 5: people cannot sign in with a provider
// before an admin has seen it work, and seeing it work signs nobody in.
func TestSignInWithOIDCNeedsAPassedTest(t *testing.T) {
	s, pool := authServer(t)
	carol, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	patch := func(changes string) (int, Error) {
		rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[`+changes+`]}`, carol)
		return rec.Code, decode[Error](t, rec)
	}
	const on = `{"key":"identity.login_providers","value":["microsoft","github","oidc"]}`
	refused := func(when string) {
		t.Helper()
		if code, got := patch(on); code != http.StatusConflict || !strings.Contains(got.Message, "Test sign-in") {
			t.Errorf("%s, adding oidc = %d %+v, want a refusal that names Test sign-in", when, code, got)
		}
	}
	for method, want := range map[string]int{http.MethodGet: http.StatusForbidden, http.MethodPost: http.StatusForbidden} {
		if rec := send(s, method, oidcTest, "", dave); rec.Code != want {
			t.Errorf("%s with no role = %d, want %d", method, rec.Code, want)
		}
	}
	if got := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)); got.CallbackUrl != origin+"/auth/callback/oidc" || got.On || got.Last != nil || len(got.Missing) != 0 {
		t.Errorf("before any test = %+v", got)
	}
	refused("before any test")

	users := count(t, pool, "identities")
	if done := testSignIn(t, s, carol, "nobody"); done.Code != http.StatusFound || !strings.HasPrefix(done.Header().Get("Location"), "/admin/settings/identity_sessions") {
		t.Errorf("a test that fails = %d to %q", done.Code, done.Header().Get("Location"))
	}
	if got := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)).Last; got == nil || got.Passed || got.Found.Problem == nil || strings.Contains(*got.Found.Problem, "mock:") {
		t.Errorf("after a test that failed = %+v", got)
	}
	refused("after a test that failed")

	done := testSignIn(t, s, carol, "alice")
	if done.Code != http.StatusFound || cookie(done, sessionCookie) != nil {
		t.Errorf("a test that passes = %d, session cookie %v", done.Code, cookie(done, sessionCookie))
	}
	if n := count(t, pool, "identities"); n != users {
		t.Errorf("the test added %d accounts", n-users)
	}
	last := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)).Last
	if last == nil || !last.Passed || !last.Current || last.TestedBy != "Carol Clark" {
		t.Fatalf("after a test that passed = %+v", last)
	}
	if f := last.Found; deref(f.Subject) != "mock-sub-alice" || deref(f.Login) != "alice@firm.example" || !f.RefreshToken || !f.Refreshed || !f.SignedInAgain ||
		!slices.Contains(f.Groups, "Everyone") || f.GroupsTotal != len(f.Groups) || deref(f.Department) == "" {
		t.Errorf("found = %+v", f)
	}
	// It passed with other settings than the ones that would be in force.
	if code, got := patch(on + `,{"key":"identity.oidc_login_claim","value":"email"}`); code != http.StatusConflict {
		t.Errorf("adding oidc and another claim at once = %d %+v", code, got)
	}
	if code, got := patch(on); code != http.StatusOK {
		t.Errorf("after a test that passed, adding oidc = %d %+v", code, got)
	}
	if code, got := patch(`{"key":"identity.oidc_login_claim","value":"email"}`); code != http.StatusOK {
		t.Errorf("changing a claim = %d %+v", code, got)
	}
	if got := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)).Last; got == nil || got.Current {
		t.Errorf("after a claim changed = %+v, want a report that no longer holds", got)
	}

	// What a provider that falls short leaves in the report.
	testSignIn(t, s, carol, "alice+no-refresh+no-auth-time+many-groups")
	f := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)).Last.Found
	if f.RefreshToken || f.Refreshed || f.SignedInAgain || f.AuthenticatedAt != nil || !f.GroupsCut || len(f.Groups) != 50 || f.GroupsTotal != 100 {
		t.Errorf("a provider that falls short = %+v", f)
	}
	var tests, failed int
	if err := pool.QueryRow(t.Context(), `SELECT count(*), count(*) FILTER (WHERE outcome = 'failure') FROM audit_events WHERE action = 'identity.test_sign_in'`).Scan(&tests, &failed); err != nil || tests != 3 || failed != 1 {
		t.Errorf("%d tests in the audit log, %d failed (%v), want 3 and 1", tests, failed, err)
	}
}

// The state of a test counts only in the session that started it, and only as
// a test.
func TestATestSignInCannotBecomeASignIn(t *testing.T) {
	s, pool := authServer(t)
	oidcOn(t, s, pool)
	carol, alice := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "alice")
	start := send(s, http.MethodPost, oidcTest, "", carol)
	to, _ := url.Parse(decode[struct{ Location string }](t, start).Location)
	for who, session := range map[string]*http.Cookie{"another person": alice, "nobody": nil} {
		cookies := []*http.Cookie{cookie(start, loginCookie)}
		if session != nil {
			cookies = append(cookies, session)
		}
		done := call(s, http.MethodGet, "/auth/callback/oidc?code=bob&state="+url.QueryEscape(to.Query().Get("state")), cookies...)
		if cookie(done, sessionCookie) != nil || !strings.HasPrefix(done.Header().Get("Location"), "/sign-in?error=") {
			t.Errorf("%s finishing the test = %d to %q", who, done.Code, done.Header().Get("Location"))
		}
	}
	if n := count(t, pool, "sign_in_tests"); n != 0 {
		t.Errorf("%d tests kept", n)
	}
}

type brokenOIDC struct{ identity.Authenticator }

func (brokenOIDC) FreshAuthURL(string, string) string { return openid.TryAgain }
func (brokenOIDC) Ready(context.Context) error {
	return &openid.Problem{Code: "discovery", Message: "Its discovery document cannot be read."}
}

func TestATestSaysWhatIsMissing(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	s.mock = false
	want := []string{"identity.oidc_issuer", "identity.oidc_client_id", "IGLU_OIDC_CLIENT_SECRET"}
	if got := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)); !slices.Equal(got.Missing, want) {
		t.Errorf("missing = %q, want %q", got.Missing, want)
	}
	if rec := send(s, http.MethodPost, oidcTest, "", carol); rec.Code != http.StatusConflict {
		t.Errorf("testing with nothing set = %d %s", rec.Code, rec.Body)
	}
	s.mock = true
	s.providers[identity.OIDC] = brokenOIDC{}
	if rec := send(s, http.MethodPost, oidcTest, "", carol); rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "discovery document cannot be read") {
		t.Errorf("a provider that does not answer = %d %s", rec.Code, rec.Body)
	}
	if got := oidcProblem(errors.New("what the provider wrote"), "It failed."); got != "It failed." {
		t.Errorf("oidcProblem repeats %q", got)
	}
}

// Extension spec §41.3, criterion 3: accounts at one provider never open
// those of another, and an admin confirms the change that cuts them off.
func TestAnotherIssuerDisablesTheAccountsOfTheLast(t *testing.T) {
	s, pool := authServer(t)
	oidcOn(t, s, pool)
	carol, alice := signIn(t, s, "microsoft", "carol"), signIn(t, s, "oidc", "alice")
	const changes = `"changes":[{"key":"identity.oidc_issuer","value":"https://login.other.example"},{"key":"identity.oidc_client_id","value":"iglu"}]`
	rec := send(s, http.MethodPatch, "/api/admin/settings", `{`+changes+`}`, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "other_provider" || !strings.Contains(got.Message, "1 person has") || got.Details == nil || (*got.Details)["accounts"] != float64(1) {
		t.Fatalf("another issuer = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/me", alice); rec.Code != http.StatusOK {
		t.Errorf("after the refusal Alice's session = %d", rec.Code)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{`+changes+`,"disable_oidc_accounts":true}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("another issuer, confirmed = %d %s", rec.Code, rec.Body)
	}
	if now, err := openid.Read(s.settings.Decode); err != nil || now.Issuer != "https://login.other.example" || now.ClientID != "iglu" {
		t.Errorf("in force = %+v (%v)", now, err)
	}
	if rec := call(s, http.MethodGet, "/api/me", alice); rec.Code != http.StatusUnauthorized {
		t.Errorf("Alice's session after the change = %d, want 401", rec.Code)
	}
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'identity.oidc_accounts_disable' AND details_json->>'accounts' = '1'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d audit entries (%v)", events, err)
	}
	// Nobody is left at the old one, so there is nothing to confirm again.
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"identity.oidc_issuer","value":"https://sign-in.firm.example"}]}`, carol); rec.Code != http.StatusOK {
		t.Errorf("a third issuer = %d %s", rec.Code, rec.Body)
	}
}

// A provider refuses a refresh token to another client ID with the words it
// has for a leaver. So people sign in again when the client ID changes, and
// only who has not done that within a day counts as one.
func TestAnotherClientIDSuspendsNobodyWhoComesBack(t *testing.T) {
	s, pool := authServer(t)
	oidcOn(t, s, pool)
	carol, alice, maya := signIn(t, s, "microsoft", "carol"), signIn(t, s, "oidc", "alice"), signIn(t, s, "oidc", "maya")
	mayaID := me(t, s, maya).Id.String()
	const changes = `"changes":[{"key":"identity.oidc_client_id","value":"iglu-2"}]`
	rec := send(s, http.MethodPatch, "/api/admin/settings", `{`+changes+`}`, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "signs_out" || !strings.Contains(got.Message, "2 people have") {
		t.Fatalf("another client ID = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{`+changes+`,"sign_out_everyone":true}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("another client ID, confirmed = %d %s", rec.Code, rec.Body)
	}
	for who, want := range map[*http.Cookie]int{alice: http.StatusUnauthorized, maya: http.StatusUnauthorized, carol: http.StatusOK} {
		if rec := call(s, http.MethodGet, "/api/me", who); rec.Code != want {
			t.Errorf("a session after it = %d, want %d", rec.Code, want)
		}
	}
	if n := count(t, pool, "audit_events WHERE action = 'identity.oidc_client_change' AND details_json->>'accounts' = '2'"); n != 1 {
		t.Errorf("%d audit entries, want 1", n)
	}

	// The provider refuses every token of the client before.
	refuses := map[identity.Provider]identity.Refresher{identity.OIDC: leftFirm{}}
	later := func(by string, revoked int) {
		t.Helper()
		exec(t, pool, "UPDATE identities SET token_checked_at = token_checked_at - interval '"+by+"' WHERE provider = 'oidc'")
		if got, err := s.identity.RefreshDue(t.Context(), refuses, 15*time.Minute); err != nil || got.Revoked != revoked {
			t.Errorf("%s later: %+v (%v), want %d refused", by, got, err, revoked)
		}
	}
	later("16 minutes", 0)
	if err := s.identity.RefreshNow(t.Context(), refuses, mayaID, identity.OIDC); !errors.Is(err, identity.ErrNoToken) {
		t.Errorf("Maya is asked about by hand: %v, want ErrNoToken", err)
	}
	if n := count(t, pool, "identities WHERE provider = 'oidc' AND token_checked_at > now() + interval '23 hours'"); n != 2 {
		t.Fatalf("%d accounts wait for a day, want 2", n)
	}
	later("23 hours 55 minutes", 0)
	alice = signIn(t, s, "oidc", "alice")
	later("10 minutes", 1)
	if n := count(t, pool, "users WHERE status = 'suspended' AND suspended_reason = 'provider' AND id = '"+mayaID+"'"); n != 1 {
		t.Error("Maya never came back and is not suspended")
	}
	if rec := call(s, http.MethodGet, "/api/me", alice); rec.Code != http.StatusOK {
		t.Errorf("Alice's new session = %d", rec.Code)
	}

	// Whoever changes it stays, to put a wrong one right.
	if err := s.identity.AnotherOIDCClient(t.Context(), me(t, s, alice).Id.String()); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, "/api/me", alice); rec.Code != http.StatusOK {
		t.Errorf("the session of who changed it = %d", rec.Code)
	}
}

// leftFirm is a provider that vouches for nobody any more.
type leftFirm struct{}

func (leftFirm) Refresh(context.Context, string) (identity.Refreshed, error) {
	return identity.Refreshed{}, identity.ErrRevoked
}

// §34.4: signing in again at the OIDC provider proves something only with an
// auth_time from the last minutes.
func TestAFreshOIDCSignInNeedsAuthTime(t *testing.T) {
	s, pool := authServer(t)
	oidcOn(t, s, pool)
	signIn(t, s, "oidc", "alice")
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"')`); err != nil {
		t.Fatal(err)
	}
	back := func(target, code string) *httptest.ResponseRecorder {
		start := call(s, http.MethodGet, target)
		to, err := url.Parse(start.Header().Get("Location"))
		if err != nil || !strings.HasPrefix(to.Path, "/mock/sign-in") {
			t.Fatalf("%s goes to %q", target, start.Header().Get("Location"))
		}
		return call(s, http.MethodGet, "/auth/callback/oidc?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(to.Query().Get("state")), cookie(start, loginCookie))
	}
	if done := back("/auth/login/company?fresh=true", "alice"); cookie(done, sessionCookie) == nil {
		t.Errorf("a fresh sign-in = %d to %q", done.Code, done.Header().Get("Location"))
	}
	done := back("/auth/login/company?fresh=true", "alice+no-auth-time")
	if to := done.Header().Get("Location"); cookie(done, sessionCookie) != nil || !strings.HasPrefix(to, "/sign-in?error=not_fresh&provider=oidc&ref=") {
		t.Errorf("a fresh sign-in without auth_time goes to %q", to)
	}
	if done := back("/auth/login/oidc", "alice+no-auth-time"); cookie(done, sessionCookie) == nil {
		t.Errorf("an ordinary sign-in without auth_time = %d to %q", done.Code, done.Header().Get("Location"))
	}
	var never bool
	if err := pool.QueryRow(t.Context(), `SELECT authenticated_at IS NULL FROM sessions ORDER BY created_at DESC LIMIT 1`).Scan(&never); err != nil || !never {
		t.Errorf("a session without auth_time counts as fresh (%v)", err)
	}
}

// Extension spec §35.2 and §35.4: a provider can leave the sign-in page and
// still be linked, once an admin has seen who loses their only way in.
func TestAProviderLeavesTheSignInPageAndCanStillBeLinked(t *testing.T) {
	s, pool := authServer(t)
	s.allowed = func() (on []identity.Provider) { // as the server reads it
		if err := s.settings.Decode("identity.login_providers", &on); err != nil {
			t.Error(err)
		}
		return on
	}
	carol, hugo, alice := signIn(t, s, "microsoft", "carol"), signIn(t, s, "github", "hugo"), signIn(t, s, "microsoft", "alice")
	change := func(body string) *httptest.ResponseRecorder {
		return send(s, http.MethodPatch, "/api/admin/settings", body, carol)
	}
	set := func(login, only string) string {
		return `{"changes":[{"key":"identity.login_providers","value":` + login + `},{"key":"identity.link_only_providers","value":` + only + `}]`
	}
	for what, body := range map[string]string{
		"both":                 set(`["microsoft","github"]`, `["github"]`) + `}`,
		"no company sign-in":   set(`["github"]`, `["microsoft"]`) + `}`,
		"OpenID Connect early": set(`["microsoft","github"]`, `["oidc"]`) + `}`,
	} {
		if rec := change(body); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "conflict" {
			t.Errorf("%s = %d %s", what, rec.Code, rec.Body)
		}
	}
	rec := change(set(`["microsoft"]`, `["github"]`) + `}`)
	got := decode[Error](t, rec)
	if rec.Code != http.StatusConflict || got.Error != "only_way_in" || got.Details == nil || fmt.Sprint((*got.Details)["names"]) != "[Hugo Hale]" {
		t.Fatalf("GitHub off the page = %d %s, want it to name Hugo", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/me", hugo); rec.Code != http.StatusOK {
		t.Errorf("before the confirmation Hugo's session = %d", rec.Code)
	}
	if rec := change(set(`["microsoft"]`, `["github"]`) + `,"suspend_left_out":true}`); rec.Code != http.StatusOK {
		t.Fatalf("confirmed = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/me", hugo); rec.Code != http.StatusUnauthorized {
		t.Errorf("Hugo's session after it = %d, want 401", rec.Code)
	}
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'user.suspend' AND details_json ? 'reason'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d audit entries (%v)", events, err)
	}
	offered := decode[AuthProviders](t, call(s, http.MethodGet, "/auth/providers"))
	if len(offered.Providers) != 1 || offered.Providers[0].Id != "microsoft" || len(offered.LinkOnly) != 1 || offered.LinkOnly[0].Id != "github" {
		t.Errorf("offered = %+v", offered)
	}
	if rec := call(s, http.MethodGet, "/auth/login/github"); rec.Code != http.StatusNotFound {
		t.Errorf("signing in with it = %d, want 404", rec.Code)
	}
	if to := link(t, s, "github", "alice", alice).Header().Get("Location"); to != "/profile?linked=github&sign_in=no" {
		t.Errorf("linking it goes to %q", to)
	}
}

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// me reads GET /api/me for a session.
func me(t *testing.T, s *Server, session *http.Cookie) Me {
	t.Helper()
	rec := call(s, http.MethodGet, "/api/me", session)
	var out Me
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		t.Fatalf("GET /api/me = %d %s", rec.Code, rec.Body)
	}
	return out
}

// startLink asks to link a provider and returns the login cookie and the
// state the provider would send back.
func startLink(t *testing.T, s *Server, provider string, session *http.Cookie) (*http.Cookie, string) {
	t.Helper()
	rec := call(s, http.MethodPost, "/api/me/link/"+provider, session)
	var body struct {
		Location string `json:"location"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("POST /api/me/link/%s = %d %s", provider, rec.Code, rec.Body)
	}
	loc, err := url.Parse(body.Location)
	login := cookie(rec, loginCookie)
	if err != nil || loc.Query().Get("state") == "" || login == nil {
		t.Fatalf("link start: location %q, login cookie %v", body.Location, login)
	}
	return login, loc.Query().Get("state")
}

// link walks the whole linking flow as one mock person and returns where the
// callback sent the browser.
func link(t *testing.T, s *Server, provider, code string, session *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	login, state := startLink(t, s, provider, session)
	return call(s, http.MethodGet, "/auth/callback/"+provider+"?code="+code+"&state="+url.QueryEscape(state), session, login)
}

func TestMeListsTheAccountSignedInWith(t *testing.T) {
	s, _ := authServer(t)
	got := me(t, s, signIn(t, s, "microsoft", "alice"))
	if len(got.Identities) != 1 || got.Identities[0].Provider != "microsoft" || got.Identities[0].Login != "alice@firm.example" ||
		!got.Identities[0].Active || got.Identities[0].LinkedAt.IsZero() {
		t.Errorf("identities = %+v", got.Identities)
	}
}

func TestLinkAddsTheOtherProviderToTheSignedInPerson(t *testing.T) {
	s, pool := authServer(t)
	session := signIn(t, s, "microsoft", "alice")
	before := me(t, s, session)

	rec := link(t, s, "github", "alice", session)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/profile?linked=github" {
		t.Fatalf("link callback = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	if cookie(rec, sessionCookie) != nil {
		t.Error("linking replaced the session cookie")
	}
	if c := cookie(rec, loginCookie); c == nil || c.MaxAge >= 0 {
		t.Error("the login cookie was not cleared")
	}
	after := me(t, s, session)
	if len(after.Identities) != 2 || after.Identities[1].Provider != "github" || after.Identities[1].Login != "alice-adams" {
		t.Errorf("identities after linking = %+v", after.Identities)
	}
	// Either account now signs in as the same person.
	if got := me(t, s, signIn(t, s, "github", "alice")); got.Id != before.Id {
		t.Errorf("signing in with the linked account gave user %s, want %s", got.Id, before.Id)
	}
	if n := count(t, pool, "users"); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}
}

func TestLinkStartNeedsASessionAndAnEnabledProvider(t *testing.T) {
	s, _ := authServer(t)
	if rec := call(s, http.MethodPost, "/api/me/link/github"); rec.Code != http.StatusUnauthorized || cookie(rec, loginCookie) != nil {
		t.Errorf("no session: %d, login cookie %v", rec.Code, cookie(rec, loginCookie))
	}
	session := signIn(t, s, "microsoft", "alice")
	delete(s.providers, identity.GitHub)
	if rec := call(s, http.MethodPost, "/api/me/link/github", session); rec.Code != http.StatusNotFound {
		t.Errorf("provider not enabled: %d, want 404", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/me/link/microsoft", nil)
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(session)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || cookie(rec, loginCookie) != nil {
		t.Errorf("cross-site start: %d, login cookie %v", rec.Code, cookie(rec, loginCookie))
	}
}

func TestLinkStartSharesTheSignInLimit(t *testing.T) {
	s, _ := authServer(t)
	session := signIn(t, s, "microsoft", "alice")
	last := http.StatusOK
	for range loginRatePerMinute + 1 {
		last = call(s, http.MethodPost, "/api/me/link/github", session).Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("after %d starts: %d, want 429", loginRatePerMinute+1, last)
	}
}

func TestALinkOnlyCompletesInTheSessionThatStartedIt(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	bob := signIn(t, s, "microsoft", "bob")
	login, state := startLink(t, s, "github", alice)
	target := "/auth/callback/github?code=alice&state=" + url.QueryEscape(state)

	for name, cookies := range map[string][]*http.Cookie{
		"signed out":      {login},
		"someone else":    {login, bob},
		"no login cookie": {alice},
		"made-up session": {login, {Name: sessionCookie, Value: "made-up"}},      //nolint:gosec // G124: request cookie
		"other login":     {alice, {Name: loginCookie, Value: "another-secret"}}, //nolint:gosec // G124: request cookie
	} {
		rec := call(s, http.MethodGet, target, cookies...)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/sign-in?error=sign_in_failed" {
			t.Errorf("%s: %d to %q, want the sign-in failure", name, rec.Code, rec.Header().Get("Location"))
		}
		if cookie(rec, sessionCookie) != nil {
			t.Errorf("%s: a session cookie was set", name)
		}
	}
	if n := count(t, pool, "identities"); n != 2 {
		t.Errorf("identities = %d, want only the two sign-ins", n)
	}
	// None of that stops the person linking for real afterwards.
	if rec := link(t, s, "github", "alice", alice); rec.Header().Get("Location") != "/profile?linked=github" {
		t.Errorf("fresh link went to %q", rec.Header().Get("Location"))
	}
}

func TestLinkRefusalsGoBackToTheProfileWithACode(t *testing.T) {
	s, pool := authServer(t)
	hugo := signIn(t, s, "github", "hugo") // owns the GitHub account "hugo"
	alice := signIn(t, s, "microsoft", "alice")

	if rec := link(t, s, "github", "hugo", alice); rec.Header().Get("Location") != "/profile?link_error=taken" {
		t.Errorf("someone else's account: went to %q", rec.Header().Get("Location"))
	}
	if got := me(t, s, hugo); len(got.Identities) != 1 || got.Id == me(t, s, alice).Id {
		t.Error("hugo's account moved")
	}

	if rec := link(t, s, "github", "alice", alice); rec.Header().Get("Location") != "/profile?linked=github" {
		t.Fatalf("first link went to %q", rec.Header().Get("Location"))
	}
	if rec := link(t, s, "github", "kim", alice); rec.Header().Get("Location") != "/profile?link_error=already" {
		t.Errorf("second GitHub account: went to %q", rec.Header().Get("Location"))
	}

	// The provider said no (GitHub: not a member), or failed.
	s.providers[identity.GitHub] = refuser{}
	if rec := link(t, s, "github", "x", alice); rec.Header().Get("Location") != "/profile?link_error=denied" {
		t.Errorf("provider refusal: went to %q", rec.Header().Get("Location"))
	}
	s.providers[identity.GitHub] = &secretRecorder{}
	if rec := link(t, s, "github", "x", alice); rec.Header().Get("Location") != "/profile?link_error=failed" {
		t.Errorf("provider failure: went to %q", rec.Header().Get("Location"))
	}
	login, state := startLink(t, s, "github", alice)
	rec := call(s, http.MethodGet, "/auth/callback/github?error=access_denied&state="+url.QueryEscape(state), alice, login)
	if rec.Header().Get("Location") != "/profile?link_error=failed" {
		t.Errorf("cancelled at the provider: went to %q", rec.Header().Get("Location"))
	}
	if n := count(t, pool, "identities"); n != 3 {
		t.Errorf("identities = %d, want hugo's and alice's two", n)
	}
}

func unlink(s *Server, provider string, cookies ...*http.Cookie) (*httptest.ResponseRecorder, bool) {
	rec := call(s, http.MethodDelete, "/api/me/identities/"+provider, cookies...)
	var body struct {
		SignedOut bool `json:"signed_out"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body.SignedOut
}

func TestUnlinkRemovesAnAccountButNeverTheLast(t *testing.T) {
	s, _ := authServer(t)
	session := signIn(t, s, "microsoft", "alice")

	if rec, _ := unlink(s, "microsoft", session); rec.Code != http.StatusConflict {
		t.Errorf("only account: %d, want 409", rec.Code)
	}
	if rec, _ := unlink(s, "github", session); rec.Code != http.StatusNotFound {
		t.Errorf("not linked: %d, want 404", rec.Code)
	}
	if rec, _ := unlink(s, "okta", session); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
		t.Errorf("unknown provider: %d", rec.Code)
	}
	if rec, _ := unlink(s, "github"); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d, want 401", rec.Code)
	}

	link(t, s, "github", "alice", session)
	viaGitHub := signIn(t, s, "github", "alice")
	// Microsoft says who works at the firm and in which groups, so nobody
	// takes that account off themselves.
	if rec, _ := unlink(s, "microsoft", viaGitHub); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "needs_admin") {
		t.Errorf("one's own Microsoft account: %d %s, want 409 needs_admin", rec.Code, rec.Body)
	}
	rec, signedOut := unlink(s, "github", session)
	if rec.Code != http.StatusOK || signedOut || cookie(rec, sessionCookie) != nil {
		t.Fatalf("unlink = %d %s", rec.Code, rec.Body)
	}
	if got := me(t, s, session); len(got.Identities) != 1 || got.Identities[0].Provider != "microsoft" {
		t.Errorf("identities after unlinking = %+v", got.Identities)
	}
	if call(s, http.MethodGet, "/api/me", viaGitHub).Code != http.StatusUnauthorized {
		t.Error("a session signed in with the unlinked account still works")
	}
}

func TestLinkingAndUnlinkingNeedARecentCompanySignIn(t *testing.T) {
	s, pool := authServer(t)
	company := signIn(t, s, "microsoft", "alice")
	link(t, s, "github", "alice", company)
	viaGitHub := signIn(t, s, "github", "alice")
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}

	unlinked, _ := unlink(s, "github", company)
	for what, rec := range map[string]*httptest.ResponseRecorder{
		"link":   call(s, http.MethodPost, "/api/me/link/github", company),
		"unlink": unlinked,
	} {
		if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
			t.Errorf("%s with an old sign-in = %d %s", what, rec.Code, rec.Body)
		}
	}
	if n := count(t, pool, "identities"); n != 2 {
		t.Errorf("identities = %d, want both still linked", n)
	}
	// GitHub has no way to ask for a recent sign-in.
	startLink(t, s, "microsoft", viaGitHub)
}

func TestUnlinkingTheAccountThisSessionUsedSignsItOut(t *testing.T) {
	s, _ := authServer(t)
	viaMicrosoft := signIn(t, s, "microsoft", "alice")
	link(t, s, "github", "alice", viaMicrosoft)
	viaGitHub := signIn(t, s, "github", "alice")

	rec, signedOut := unlink(s, "github", viaGitHub)
	if rec.Code != http.StatusOK || !signedOut {
		t.Fatalf("unlink = %d %s, want signed_out", rec.Code, rec.Body)
	}
	if c := cookie(rec, sessionCookie); c == nil || c.MaxAge >= 0 {
		t.Error("the session cookie was not cleared")
	}
	if call(s, http.MethodGet, "/api/me", viaGitHub).Code != http.StatusUnauthorized {
		t.Error("the session still works")
	}
	if call(s, http.MethodGet, "/api/me", viaMicrosoft).Code != http.StatusOK {
		t.Error("the other session was ended")
	}
}

func TestAnAccountThatGivesABarrierSideIsUnlinkedByAnAdminOnly(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	link(t, s, "github", "alice", alice)
	id := userID(t, pool, "Alice Adams")
	if _, err := pool.Exec(t.Context(), `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id),
		g AS (INSERT INTO groups (name) VALUES ('Research') RETURNING id),
		l AS (INSERT INTO group_external_links (group_id, provider, group_ref) SELECT id, 'github', '4242' FROM g),
		e AS (INSERT INTO external_groups (provider, subject, group_id, name) SELECT provider, subject, '4242', 'research' FROM identities WHERE user_id = $1 AND provider = 'github')
		INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, 'a', g.id FROM b, g`, id); err != nil {
		t.Fatal(err)
	}
	if rec, _ := unlink(s, "github", alice); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "needs_admin") {
		t.Fatalf("the account that puts her on a side: %d %s, want 409 needs_admin", rec.Code, rec.Body)
	}

	remove := func(who *http.Cookie, user, provider string) *httptest.ResponseRecorder {
		return send(s, http.MethodDelete, "/api/admin/users/"+user+"/identities/"+provider, "", who)
	}
	carol := signIn(t, s, "microsoft", "carol") // admin
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk
	if rec := remove(jane, id, "github"); rec.Code != http.StatusForbidden {
		t.Errorf("helpdesk: %d, want 403", rec.Code)
	}
	if rec := remove(carol, id, "github"); rec.Code != http.StatusNoContent {
		t.Fatalf("an admin: %d %s, want 204", rec.Code, rec.Body)
	}
	if got := me(t, s, alice); len(got.Identities) != 1 || got.Identities[0].Provider != "microsoft" {
		t.Errorf("identities left = %+v", got.Identities)
	}
	for who, want := range map[string]struct {
		user, provider, code string
		status               int
	}{
		"not linked":   {id, "github", "not_found", http.StatusNotFound},
		"the last one": {id, "microsoft", "last_identity", http.StatusConflict},
		"nobody":       {"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11", "github", "not_found", http.StatusNotFound},
		"yourself":     {userID(t, pool, "Carol Clark"), "microsoft", "conflict", http.StatusConflict},
	} {
		if rec := remove(carol, want.user, want.provider); rec.Code != want.status || !strings.Contains(rec.Body.String(), `"`+want.code+`"`) {
			t.Errorf("%s: %d %s, want %d %s", who, rec.Code, rec.Body, want.status, want.code)
		}
	}

	// Admin roles count only through a Microsoft account.
	signIn(t, s, "microsoft", "lucy")
	if _, err := pool.Exec(t.Context(), `INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', '77', $1, 'lucy')`, userID(t, pool, "Lucy Lopez")); err != nil {
		t.Fatal(err)
	}
	if rec := remove(carol, userID(t, pool, "Lucy Lopez"), "microsoft"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "min_admins") {
		t.Errorf("one of the last two admins: %d %s, want 409 min_admins", rec.Code, rec.Body)
	}
}

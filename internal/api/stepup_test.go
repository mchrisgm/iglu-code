package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// freshRecorder is a provider that can ask for credentials again and
// records which kind of sign-in it was asked for.
type freshRecorder struct {
	identity.Authenticator
	asked []string
}

func (r *freshRecorder) AuthURL(state, secret string) string {
	r.asked = append(r.asked, "ordinary")
	return r.Authenticator.AuthURL(state, secret)
}

func (r *freshRecorder) FreshAuthURL(state, secret string) string {
	r.asked = append(r.asked, "fresh")
	return r.Authenticator.AuthURL(state, secret)
}

func TestLoginStartAsksForAFreshSignInOnlyWhenTold(t *testing.T) {
	s, _ := authServer(t)
	r := &freshRecorder{Authenticator: s.providers[identity.Microsoft]}
	s.providers[identity.Microsoft] = r
	for _, target := range []string{"/auth/login/microsoft", "/auth/login/microsoft?fresh=false", "/auth/login/microsoft?fresh=true"} {
		if rec := call(s, http.MethodGet, target); rec.Code != http.StatusFound {
			t.Fatalf("GET %s = %d", target, rec.Code)
		}
	}
	if got := r.asked; len(got) != 3 || got[0] != "ordinary" || got[1] != "ordinary" || got[2] != "fresh" {
		t.Errorf("asked = %q, want ordinary, ordinary, fresh", got)
	}
	// A provider that cannot ask again gets an ordinary sign-in.
	if rec := call(s, http.MethodGet, "/auth/login/github?fresh=true"); rec.Code != http.StatusFound {
		t.Errorf("GitHub with fresh=true = %d, want an ordinary sign-in", rec.Code)
	}
}

func (r *freshRecorder) Exchange(ctx context.Context, code, secret string) (identity.Profile, error) {
	p, err := r.Authenticator.Exchange(ctx, code, secret)
	p.AuthenticatedAt = time.Time{} // as an app registration without the auth_time claim
	return p, err
}

// Without the claim no sign-in is ever recent, so an admin would be asked to
// sign in again for ever and never told why.
func TestAFreshMicrosoftSignInWithoutAuthTimeSaysSo(t *testing.T) {
	s, _ := authServer(t)
	s.providers[identity.Microsoft] = &freshRecorder{Authenticator: s.providers[identity.Microsoft]}
	for target, want := range map[string]string{"/auth/login/microsoft": "/", "/auth/login/company?fresh=true": "/sign-in?error=not_fresh"} {
		start := call(s, http.MethodGet, target)
		to, err := url.Parse(start.Header().Get("Location"))
		if err != nil {
			t.Fatal(err)
		}
		done := call(s, http.MethodGet, "/auth/callback/microsoft?code=carol&state="+url.QueryEscape(to.Query().Get("state")), cookie(start, loginCookie))
		if got := done.Header().Get("Location"); got != want || (cookie(done, sessionCookie) != nil) != (want == "/") {
			t.Errorf("%s ends at %q, want %q", target, got, want)
		}
	}
}

func TestSigningInAgainEndsTheSessionItReplaces(t *testing.T) {
	s, pool := authServer(t)
	old := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "alice") // someone else's session, left alone
	// An editor open in another tab, and a password kept for the session.
	for _, q := range []string{
		`INSERT INTO igloos (owner_id, name, status) SELECT id, 'work', 'running' FROM users WHERE display_name LIKE 'Carol%'`,
		`INSERT INTO workspace_sessions (hash, user_id, session_hash, igloo_id, expires_at, app, started_at, client_ip, user_agent)
			SELECT 'w', u.id, s.id_hash, i.id, now() + interval '1 hour', 'vscode', now(), '', '' FROM users u JOIN sessions s ON s.user_id = u.id JOIN igloos i ON i.owner_id = u.id`,
		`INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable) VALUES ('risk', 'Risk', 'postgres', 'prod', 'internal', '{service}', true)`,
		`INSERT INTO data_session_credentials (user_id, source_id, session_hash, username, secret_enc)
			SELECT w.user_id, d.id, w.session_hash, 'carol', 'x' FROM workspace_sessions w, data_sources d`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	again := func(who string, from *http.Cookie) (*httptest.ResponseRecorder, *http.Cookie) {
		start := call(s, http.MethodGet, "/auth/login/microsoft?fresh=true", from)
		done := call(s, http.MethodGet, "/auth/callback/microsoft?code="+who+"&state="+stateOf(cookie(start, loginCookie)), from, cookie(start, loginCookie))
		return done, cookie(done, sessionCookie)
	}

	done, fresh := again("carol", old)
	if done.Code != http.StatusFound || fresh == nil || fresh.Value == old.Value {
		t.Fatalf("callback = %d, session cookie %+v", done.Code, fresh)
	}
	if rec := call(s, http.MethodGet, "/api/me", old); rec.Code != http.StatusUnauthorized {
		t.Errorf("the replaced session still answers: %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/me", fresh); rec.Code != http.StatusOK {
		t.Errorf("the new session = %d", rec.Code)
	}
	if n := count(t, pool, "sessions"); n != 2 {
		t.Errorf("%d sessions, want the new one and the other person's", n)
	}
	if w, d := count(t, pool, "workspace_sessions"), count(t, pool, "data_session_credentials"); w != 1 || d != 1 {
		t.Errorf("after signing in again: %d open editors and %d passwords kept, want both still there", w, d)
	}

	// Somebody else in the same browser gets none of it.
	if _, theirs := again("bob", fresh); theirs == nil {
		t.Fatal("Bob is not signed in")
	}
	if rec := call(s, http.MethodGet, "/api/me", fresh); rec.Code != http.StatusUnauthorized {
		t.Errorf("Carol's session after Bob signed in = %d", rec.Code)
	}
	if w, d := count(t, pool, "workspace_sessions"), count(t, pool, "data_session_credentials"); w != 0 || d != 0 {
		t.Errorf("after someone else signed in: %d open editors and %d passwords kept", w, d)
	}
}

package api

import (
	"net/http"
	"testing"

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

func TestSigningInAgainEndsTheSessionItReplaces(t *testing.T) {
	s, pool := authServer(t)
	old := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "alice") // someone else's session, left alone

	start := call(s, http.MethodGet, "/auth/login/microsoft?fresh=true", old)
	done := call(s, http.MethodGet, "/auth/callback/microsoft?code=carol&state="+stateOf(cookie(start, loginCookie)), old, cookie(start, loginCookie))
	fresh := cookie(done, sessionCookie)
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
}

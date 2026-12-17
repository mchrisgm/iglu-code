package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// asked wraps a provider and answers Refresh with err.
type asked struct {
	identity.Authenticator
	err error
}

func (a asked) Refresh(context.Context, string) (identity.Refreshed, error) {
	return identity.Refreshed{}, a.err
}

func TestSomeoneWhoJustJoinedAGroupAsksIgluToLookAgain(t *testing.T) {
	s, pool := authServer(t)
	ctx := context.Background()
	const refresh = "/api/me/groups/refresh"
	permissions := func(who *http.Cookie) int {
		t.Helper()
		return len(decode[Me](t, call(s, http.MethodGet, "/api/me", who)).Permissions)
	}

	if rec := call(s, http.MethodPost, refresh); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}

	// Carol's stored groups are from before she activated her admin group at Microsoft.
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(ctx, "DELETE FROM external_groups"); err != nil {
		t.Fatal(err)
	}
	if n := permissions(carol); n != 0 {
		t.Fatalf("with no groups Carol holds %d permissions, want 0", n)
	}
	if rec := call(s, http.MethodPost, refresh, carol); rec.Code != http.StatusNoContent {
		t.Fatalf("refresh = %d %s, want 204", rec.Code, rec.Body)
	}
	if n := permissions(carol); n == 0 {
		t.Error("after the refresh Carol still holds nothing")
	}

	// The provider gives no answer: nothing changes, and the page can say so.
	real := s.providers[identity.Microsoft]
	s.providers[identity.Microsoft] = asked{real, errors.New("entra: status 503")}
	rec := call(s, http.MethodPost, refresh, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusBadGateway || got.Error != "provider_unavailable" {
		t.Errorf("an outage = %d %+v, want 502 provider_unavailable", rec.Code, got)
	}
	if n := permissions(carol); n == 0 {
		t.Error("an outage took Carol's permissions away")
	}

	// Nothing to ask with: the account has no refresh token.
	s.providers[identity.Microsoft] = real
	if _, err := pool.Exec(ctx, "UPDATE identities SET refresh_token = NULL"); err != nil {
		t.Fatal(err)
	}
	rec = call(s, http.MethodPost, refresh, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "no_refresh" {
		t.Errorf("no refresh token = %d %+v, want 409 no_refresh", rec.Code, got)
	}
}

func TestAnAccountTheProviderRefusesIsSignedOutWhenItAsks(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	s.providers[identity.Microsoft] = asked{s.providers[identity.Microsoft], identity.ErrRevoked}
	rec := call(s, http.MethodPost, "/api/me/groups/refresh", carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusUnauthorized || got.Error != "unauthenticated" {
		t.Errorf("a refused account = %d %+v, want 401", rec.Code, got)
	}
	if cleared := rec.Result().Cookies(); len(cleared) != 1 || cleared[0].Name != sessionCookie || cleared[0].MaxAge >= 0 {
		t.Errorf("the session cookie was not cleared: %+v", cleared)
	}
	if rec := call(s, http.MethodGet, "/api/me", carol); rec.Code != http.StatusUnauthorized {
		t.Errorf("the session of a refused account still works: %d", rec.Code)
	}
}

func TestAskingTheProviderAgainSharesTheSignInLimit(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	for i := range loginRatePerMinute + 1 {
		rec := call(s, http.MethodPost, "/api/me/groups/refresh", carol)
		if rec.Code == http.StatusTooManyRequests {
			if got := decode[Error](t, rec); got.Error != "rate_limited" || rec.Header().Get("Retry-After") == "" {
				t.Errorf("limited: %+v, Retry-After %q", got, rec.Header().Get("Retry-After"))
			}
			return
		}
		if rec.Code != http.StatusNoContent {
			t.Fatalf("refresh %d = %d %s", i+1, rec.Code, rec.Body)
		}
	}
	t.Errorf("%d refreshes in a row were all let through", loginRatePerMinute+1)
}

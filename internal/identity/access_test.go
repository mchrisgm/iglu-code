package identity

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// tokenProvider hands out numbered access tokens valid for an hour.
type tokenProvider struct{ n int }

func (p *tokenProvider) Refresh(_ context.Context, token string) (Refreshed, error) {
	p.n++
	return Refreshed{RefreshToken: token, AccessToken: "at-" + strconv.Itoa(p.n), AccessExpiry: time.Now().Add(time.Hour)}, nil
}

func TestAccessTokensAreRefreshedOnceAndReused(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	_, gh := f.aliceWithBoth(t)
	session, err := f.Session(ctx, gh)
	if err != nil {
		t.Fatal(err)
	}
	p := &tokenProvider{}
	providers := map[Provider]Refresher{GitHub: p}

	first, err := f.AccessToken(ctx, providers, session.UserID, GitHub)
	if err != nil || first != "at-1" {
		t.Fatalf("AccessToken = %q, %v", first, err)
	}
	again, err := f.AccessToken(ctx, providers, session.UserID, GitHub)
	if err != nil || again != "at-1" || p.n != 1 {
		t.Errorf("second AccessToken = %q, %v after %d refreshes", again, err, p.n)
	}
	if _, err := f.AccessToken(ctx, providers, session.UserID, Microsoft); !errors.Is(err, ErrNoToken) {
		t.Errorf("a provider that gives no access token: %v", err)
	}
}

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

// resourceProvider redeems refresh tokens for resource tokens, rotating the
// refresh token each time as Microsoft may.
type resourceProvider struct {
	tokenProvider
	got []string // the refresh tokens it was handed
}

func (p *resourceProvider) ResourceToken(_ context.Context, token, scope string) (Refreshed, error) {
	p.got = append(p.got, token)
	return Refreshed{RefreshToken: "rot-" + strconv.Itoa(len(p.got)), AccessToken: scope + "-" + strconv.Itoa(len(p.got)), AccessExpiry: time.Now().Add(time.Hour)}, nil
}

func TestResourceTokensAreKeptPerScopeAndRotateTheRefreshToken(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	ms, _ := f.aliceWithBoth(t)
	session, err := f.Session(ctx, ms)
	if err != nil {
		t.Fatal(err)
	}
	p := &resourceProvider{}
	providers := map[Provider]Refresher{Microsoft: p}

	sql, until, err := f.ResourceToken(ctx, providers, session.UserID, "sql")
	if err != nil || sql != "sql-1" || time.Until(until) < 50*time.Minute {
		t.Fatalf("ResourceToken = %q, %v, %v", sql, until, err)
	}
	if again, _, err := f.ResourceToken(ctx, providers, session.UserID, "sql"); err != nil || again != "sql-1" || len(p.got) != 1 {
		t.Errorf("second ResourceToken = %q, %v after %d redemptions; want the kept one", again, err, len(p.got))
	}
	if storage, _, err := f.ResourceToken(ctx, providers, session.UserID, "storage"); err != nil || storage != "storage-2" {
		t.Errorf("another scope = %q, %v", storage, err)
	}
	// The rotated refresh token was sealed and stored, and used next.
	if p.got[0] != "rt-1" || p.got[1] != "rot-1" {
		t.Errorf("redemptions used %q, want rt-1 then the rotated rot-1", p.got)
	}
	if _, _, err := f.ResourceToken(ctx, map[Provider]Refresher{Microsoft: &tokenProvider{}}, session.UserID, "other"); !errors.Is(err, ErrNoToken) {
		t.Errorf("a provider that cannot redeem for a resource: %v", err)
	}
}

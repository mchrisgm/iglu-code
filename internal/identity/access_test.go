package identity

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"sync"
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

// gitHubTokens works as GitHub does: one refresh token and one access token
// per account, and trading the refresh token ends both.
type gitHubTokens struct {
	mu   sync.Mutex
	n    int
	down error // the answer to the question after the trade
}

func (p *gitHubTokens) Refresh(_ context.Context, token string) (Refreshed, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.n > 0 && token != "rt-"+strconv.Itoa(p.n) {
		return Refreshed{}, ErrRevoked
	}
	p.n++
	return Refreshed{RefreshToken: "rt-" + strconv.Itoa(p.n), AccessToken: "at-" + strconv.Itoa(p.n), AccessExpiry: time.Now().Add(8 * time.Hour)}, p.down
}

func (p *gitHubTokens) valid() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return "at-" + strconv.Itoa(p.n)
}

func TestServersShareTheAccessTokenGitHubKeepsValid(t *testing.T) {
	ctx := context.Background()
	a := newFixture(t)
	a.now = time.Now()
	ms, _ := a.aliceWithBoth(t)
	user := a.userOf(t, ms)
	b := New(a.pool, a.keys, a.timeouts) // a second server on the same database
	later := a.now.Add(time.Hour)
	b.now = func() time.Time { return later }
	gh := &gitHubTokens{}
	providers := map[Provider]Refresher{GitHub: gh}
	check := func(when string, s *Service) {
		t.Helper()
		if got, err := s.AccessToken(ctx, providers, user, GitHub); err != nil || got != gh.valid() {
			t.Errorf("%s: token %q, %v; GitHub honours only %q", when, got, err, gh.valid())
		}
	}

	check("the first use", a.Service)
	if _, err := b.RefreshDue(ctx, providers, time.Minute); err != nil || gh.n != 2 {
		t.Fatalf("the other server's round: %v after %d refreshes", err, gh.n)
	}
	check("after another server refreshed", a.Service)

	// GitHub trades the token and then does not answer whether they are
	// still a member: the old access token has ended all the same.
	gh.down = errors.New("GitHub is down")
	if err := b.RefreshNow(ctx, providers, user, GitHub); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	check("after a refresh that half worked", a.Service)
	gh.down = nil

	// Many at once, with none held: one refresh serves them all.
	if _, err := a.pool.Exec(ctx, `UPDATE identities SET access_token = NULL`); err != nil {
		t.Fatal(err)
	}
	before := gh.n
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() { check("side by side", []*Service{a.Service, b}[i%2]) })
	}
	wg.Wait()
	if gh.n != before+1 {
		t.Errorf("%d refreshes for six at once, want 1: each ends the token the one before it got", gh.n-before)
	}

	// The database holds it only sealed, and bound to its row.
	var sealed []byte
	if err := a.pool.QueryRow(ctx, `SELECT access_token FROM identities WHERE provider = 'github'`).Scan(&sealed); err != nil || bytes.Contains(sealed, []byte("at-")) {
		t.Errorf("stored as %q, %v", sealed, err)
	}
	if err := a.Unlink(ctx, user, GitHub); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Service{a.Service, b} {
		if got, err := s.AccessToken(ctx, providers, user, GitHub); !errors.Is(err, ErrNoToken) {
			t.Errorf("after the unlink: %q, %v", got, err)
		}
	}
}

func TestNothingActsAsAnAccountUnlinkedOnAnotherServer(t *testing.T) {
	ctx := context.Background()
	a := newFixture(t)
	a.now = time.Now()
	_, ghSession := a.aliceWithBoth(t)
	user := a.userOf(t, ghSession)
	b := New(a.pool, a.keys, a.timeouts)
	providers := map[Provider]Refresher{Microsoft: &resourceProvider{}}
	if got, err := a.AccessToken(ctx, providers, user, Microsoft); err != nil || got == "" {
		t.Fatalf("%q, %v", got, err)
	}
	if got, _, err := a.ResourceToken(ctx, providers, user, "sql"); err != nil || got == "" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := a.LinkPush(ctx, user, alice.Subject, "rt-0", true); err != nil {
		t.Fatal(err)
	}
	if got, err := a.PushToken(ctx, &pushApp{}, user); err != nil || got == "" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := b.Unlink(ctx, user, Microsoft); err != nil {
		t.Fatal(err)
	}
	if got, err := a.AccessToken(ctx, providers, user, Microsoft); !errors.Is(err, ErrNoToken) {
		t.Errorf("Microsoft after the unlink: %q, %v", got, err)
	}
	if got, _, err := a.ResourceToken(ctx, providers, user, "sql"); !errors.Is(err, ErrNoToken) {
		t.Errorf("a data source's token after the unlink: %q, %v", got, err)
	}
	if got, err := a.PushToken(ctx, &pushApp{}, user); !errors.Is(err, ErrNoToken) {
		t.Errorf("Azure DevOps after the unlink: %q, %v", got, err)
	}

	// Another account linked since is asked for its own token, not lent the old one's.
	if _, err := a.pool.Exec(ctx, `INSERT INTO identities (provider, subject, user_id, login, linked_at) VALUES ('microsoft', 'oid-new', $1, 'new', now())`, user); err != nil {
		t.Fatal(err)
	}
	if got, _, err := a.ResourceToken(ctx, providers, user, "sql"); !errors.Is(err, ErrNoToken) {
		t.Errorf("a data source's token for the new account: %q, %v", got, err)
	}
	if err := a.LinkPush(ctx, user, "oid-new", "rt-new", true); err != nil {
		t.Fatal(err)
	}
	app := &pushApp{}
	if got, err := b.PushToken(ctx, app, user); err != nil || app.asked != "rt-new" {
		t.Errorf("Azure DevOps for the new account: %q, %v, asked with %q", got, err, app.asked)
	}
	if got, err := a.PushToken(ctx, app, user); err != nil || app.n != 2 {
		t.Errorf("the first server lent the old account's token: %q, %v", got, err)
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

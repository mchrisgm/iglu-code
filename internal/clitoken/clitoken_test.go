package clitoken

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

type fixture struct {
	*Service
	pool  *pgxpool.Pool
	clock time.Time
	alice string
}

func newFixture(t *testing.T) *fixture {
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
	f := &fixture{Service: New(pool), pool: pool, clock: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	f.now = func() time.Time { return f.clock }
	if err := pool.QueryRow(ctx, "INSERT INTO users (display_name, email) VALUES ('Alice Adams', 'alice@firm.example') RETURNING id::text").Scan(&f.alice); err != nil {
		t.Fatal(err)
	}
	return f
}

var laptop = Machine{Name: "ALICE-LAPTOP", OS: "windows", Version: "1.2.0", IP: netip.MustParseAddr("10.1.2.3")}

func (f *fixture) begin(t *testing.T) Device {
	t.Helper()
	d, err := f.Begin(context.Background(), laptop, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f *fixture) signIn(t *testing.T) Tokens {
	t.Helper()
	d := f.begin(t)
	if _, err := f.Decide(context.Background(), d.UserCode, f.alice, true); err != nil {
		t.Fatal(err)
	}
	tokens, err := f.Redeem(context.Background(), d.DeviceCode)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// refused fails the test unless err is an OAuth refusal with this code.
func refused(t *testing.T, err error, code string) *Revoked {
	t.Helper()
	var refusal *OAuthError
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("err = %v, want an OAuth error %s", err, code)
	}
	return refusal.Reused
}

func TestADeviceSignsInOnceItsPersonApproves(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	d := f.begin(t)
	if !regexp.MustCompile(`^[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}$`).MatchString(d.UserCode) || d.ExpiresIn != 10*time.Minute || d.Interval != 5*time.Second {
		t.Fatalf("device = %+v", d)
	}
	_, err := f.Redeem(ctx, d.DeviceCode)
	refused(t, err, "authorization_pending")

	// The person sees what asks, however they type the code.
	typed := " " + strings.ToLower(strings.ReplaceAll(d.UserCode, "-", " "))
	r, err := f.Pending(ctx, typed)
	if err != nil || r.Machine != laptop || !slices.Equal(r.Scopes, []string{"igloos:read", "tunnel"}) || !r.ExpiresAt.Equal(f.clock.Add(10*time.Minute)) {
		t.Fatalf("pending = %+v, %v", r, err)
	}
	if _, err := f.Decide(ctx, typed, f.alice, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Pending(ctx, d.UserCode); !errors.Is(err, ErrNoRequest) {
		t.Errorf("a decided request still waits: %v", err)
	}
	f.clock = f.clock.Add(5 * time.Second)
	tokens, err := f.Redeem(ctx, d.DeviceCode)
	if err != nil || tokens.UserID != f.alice || tokens.ExpiresIn != 12*time.Hour {
		t.Fatalf("tokens = %+v, %v", tokens, err)
	}
	_, err = f.Redeem(ctx, d.DeviceCode)
	refused(t, err, "invalid_grant") // a code works once

	got, err := f.Check(ctx, tokens.Access)
	if err != nil || got.UserID != f.alice || got.DisplayName != "Alice Adams" || got.Email != "alice@firm.example" || !slices.Equal(got.Scopes, []string{"igloos:read", "tunnel"}) {
		t.Fatalf("token = %+v, %v", got, err)
	}
	if _, err := f.Check(ctx, tokens.Refresh); !errors.Is(err, ErrNoToken) {
		t.Errorf("a refresh token opened a door: %v", err)
	}
	list, err := f.Of(ctx, f.alice)
	if err != nil || len(list) != 1 || list[0].ID != tokens.ID || list[0].Machine != laptop || !list[0].ExpiresAt.Equal(f.clock.Add(30*24*time.Hour)) {
		t.Fatalf("list = %+v, %v", list, err)
	}
}

func TestTheDatabaseHoldsNoSecret(t *testing.T) {
	f := newFixture(t)
	waiting, tokens := f.begin(t), f.signIn(t)
	for _, secret := range []string{waiting.DeviceCode, tokens.Access, tokens.Refresh} {
		var n int
		if err := f.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM device_codes d WHERE d::text LIKE '%' || encode($1::bytea, 'hex') || '%' OR d::text LIKE '%' || $2 || '%')
			+ (SELECT count(*) FROM cli_tokens c WHERE c::text LIKE '%' || encode($1::bytea, 'hex') || '%' OR c::text LIKE '%' || $2 || '%')`, []byte(secret), secret).Scan(&n); err != nil || n != 0 {
			t.Errorf("%.8s is stored in clear in %d rows (%v)", secret, n, err)
		}
	}
}

func TestADeniedOrExpiredRequestGivesNothing(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	denied := f.begin(t)
	if _, err := f.Decide(ctx, denied.UserCode, f.alice, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Decide(ctx, denied.UserCode, f.alice, true); !errors.Is(err, ErrNoRequest) {
		t.Errorf("a denied request was approved after all: %v", err)
	}
	_, err := f.Redeem(ctx, denied.DeviceCode)
	refused(t, err, "access_denied")

	late := f.begin(t)
	f.clock = f.clock.Add(10 * time.Minute)
	if _, err := f.Pending(ctx, late.UserCode); !errors.Is(err, ErrNoRequest) {
		t.Errorf("an expired request can be seen: %v", err)
	}
	if _, err := f.Decide(ctx, late.UserCode, f.alice, true); !errors.Is(err, ErrNoRequest) {
		t.Errorf("an expired request was approved: %v", err)
	}
	_, err = f.Redeem(ctx, late.DeviceCode)
	refused(t, err, "expired_token")

	for _, code := range []string{"", "AAAA-AAAA", "BCDF-GHJ", "BCDF-GHJKL", "' OR 1=1"} {
		if _, err := f.Pending(ctx, code); !errors.Is(err, ErrNoRequest) {
			t.Errorf("code %q: %v", code, err)
		}
	}
}

func TestAMachineThatAsksTooOftenIsSlowedDown(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	d := f.begin(t)
	for _, step := range []struct {
		after time.Duration
		want  string
	}{
		{0, "authorization_pending"},
		{4500 * time.Millisecond, "authorization_pending"}, // a little early is the network
		{time.Second, "slow_down"},
		{5 * time.Second, "slow_down"}, // now it must wait ten
		{15 * time.Second, "authorization_pending"},
	} {
		f.clock = f.clock.Add(step.after)
		_, err := f.Redeem(ctx, d.DeviceCode)
		refused(t, err, step.want)
	}
}

func TestOnlyKnownScopesAreGiven(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	_, err := f.Begin(ctx, laptop, []string{"tunnel", "admin"})
	refused(t, err, "invalid_scope")
	for asked, want := range map[string][]string{
		"igloos:read igloos:read": {"igloos:read"},
		"igloos:read tunnel mcp":  {"igloos:read", "mcp", "tunnel"},
		"":                        {"igloos:read", "tunnel"}, // AI tools only when asked for
	} {
		d, err := f.Begin(ctx, laptop, strings.Fields(asked))
		if err != nil {
			t.Fatal(err)
		}
		if r, err := f.Pending(ctx, d.UserCode); err != nil || !slices.Equal(r.Scopes, want) {
			t.Errorf("asked for %q, scopes = %v, %v", asked, r.Scopes, err)
		}
	}
}

func TestWhatAMachineSaysAboutItselfIsCutToShow(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	d, err := f.Begin(ctx, Machine{Name: "a\x1b[31m\nb\xff\u202e" + strings.Repeat("é", 200), OS: " linux "}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.Pending(ctx, d.UserCode)
	if err != nil || !strings.HasPrefix(r.Name, "a[31mbé") || len([]rune(r.Name)) != 100 || r.OS != "linux" || r.IP.IsValid() {
		t.Errorf("machine = %+v, %v", r.Machine, err)
	}
}

func TestRefreshRotatesTheTokensUntilThirtyDays(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	first := f.signIn(t)
	f.clock = f.clock.Add(12 * time.Hour)
	if _, err := f.Check(ctx, first.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("an access token outlived its 12 hours: %v", err)
	}
	second, err := f.Refresh(ctx, first.Refresh)
	if err != nil || second.ID != first.ID || second.Refresh == first.Refresh || second.ExpiresIn != 12*time.Hour {
		t.Fatalf("second = %+v, %v", second, err)
	}
	if _, err := f.Check(ctx, second.Access); err != nil {
		t.Error(err)
	}
	f.clock = f.clock.Add(29*24*time.Hour + 11*time.Hour)
	third, err := f.Refresh(ctx, second.Refresh)
	if err != nil || third.ExpiresIn != time.Hour {
		t.Fatalf("third = %+v, %v; want what is left of the 30 days", third, err)
	}
	f.clock = f.clock.Add(time.Hour)
	_, err = f.Refresh(ctx, third.Refresh)
	refused(t, err, "invalid_grant")
}

func TestARefreshTokenUsedTwiceEndsTheSignIn(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	first := f.signIn(t)
	second, err := f.Refresh(ctx, first.Refresh)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Refresh(ctx, first.Refresh)
	if reused := refused(t, err, "invalid_grant"); reused == nil || reused.ID != first.ID || reused.UserID != f.alice {
		t.Errorf("reused = %+v", reused)
	}
	if _, err := f.Check(ctx, second.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("the copied sign-in goes on: %v", err)
	}
	_, err = f.Refresh(ctx, second.Refresh)
	refused(t, err, "invalid_grant")
}

func TestRevokingEndsATokenAtOnce(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	var bob string
	if err := f.pool.QueryRow(ctx, "INSERT INTO users (display_name, email) VALUES ('Bob', '') RETURNING id::text").Scan(&bob); err != nil {
		t.Fatal(err)
	}
	profile, laptop := f.signIn(t), f.signIn(t)
	if ok, err := f.Revoke(ctx, bob, profile.ID); ok || err != nil {
		t.Errorf("Bob revoked Alice's token: %v, %v", ok, err)
	}
	if ok, err := f.Revoke(ctx, f.alice, profile.ID); !ok || err != nil {
		t.Fatalf("revoke = %v, %v", ok, err)
	}
	if ok, err := f.Revoke(ctx, f.alice, profile.ID); ok || err != nil {
		t.Errorf("revoked twice: %v, %v", ok, err)
	}
	if r, err := f.SignOut(ctx, laptop.Refresh); err != nil || r.ID != laptop.ID || r.UserID != f.alice {
		t.Errorf("sign out = %+v, %v", r, err)
	}
	if _, err := f.SignOut(ctx, laptop.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("signed out twice: %v", err)
	}
	for _, token := range []Tokens{profile, laptop} {
		if _, err := f.Check(ctx, token.Access); !errors.Is(err, ErrNoToken) {
			t.Errorf("a revoked token still works: %v", err)
		}
	}
	if list, err := f.Of(ctx, f.alice); err != nil || len(list) != 0 {
		t.Errorf("list = %+v, %v", list, err)
	}
}

func TestSuspensionRevokesTokensForGood(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	tokens, approved := f.signIn(t), f.begin(t)
	if _, err := f.Decide(ctx, approved.UserCode, f.alice, true); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", f.alice)
	if _, err := f.Check(ctx, tokens.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("a suspended person's token works: %v", err)
	}
	_, err := f.Redeem(ctx, approved.DeviceCode)
	refused(t, err, "access_denied")
	f.exec(t, "UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1", f.alice)
	if _, err := f.Check(ctx, tokens.Access); !errors.Is(err, ErrNoToken) {
		t.Errorf("the token came back with the person: %v", err)
	}
	_, err = f.Refresh(ctx, tokens.Refresh)
	refused(t, err, "invalid_grant")
}

func TestSweepKeepsOnlyWhatHolds(t *testing.T) {
	f, ctx := newFixture(t), context.Background()
	f.begin(t)
	gone := f.signIn(t)
	if _, err := f.SignOut(ctx, gone.Access); err != nil {
		t.Fatal(err)
	}
	f.clock = f.clock.Add(11 * time.Minute)
	kept, waiting := f.signIn(t), f.begin(t)
	if err := f.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Check(ctx, kept.Access); err != nil {
		t.Error(err)
	}
	if _, err := f.Pending(ctx, waiting.UserCode); err != nil {
		t.Error(err)
	}
	var codes, tokens int
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM device_codes), (SELECT count(*) FROM cli_tokens)").Scan(&codes, &tokens); err != nil || codes != 1 || tokens != 1 {
		t.Errorf("left %d codes and %d tokens, %v; want 1 and 1", codes, tokens, err)
	}
}

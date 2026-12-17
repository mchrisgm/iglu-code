package identity

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const (
	lifetime = 8 * time.Hour
	idle     = 30 * time.Minute
)

var start = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

// fixture is a Service on an empty database with a clock the test moves.
type fixture struct {
	*Service
	pool *pgxpool.Pool
	now  time.Time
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
	f := &fixture{pool: pool, now: start}
	f.Service = New(pool, func() (time.Duration, time.Duration) { return lifetime, idle })
	f.Service.now = func() time.Time { return f.now }
	return f
}

var alice = Profile{Provider: Microsoft, Subject: "oid-alice", Login: "alice@firm.example", DisplayName: "Alice Adams", Email: "alice@firm.example"}

var laptop = Client{IP: netip.MustParseAddr("10.1.2.3"), UserAgent: "Firefox"}

func (f *fixture) signIn(t *testing.T, p Profile) string {
	t.Helper()
	token, err := f.SignIn(context.Background(), p, laptop)
	if err != nil {
		t.Fatalf("SignIn(%s): %v", p.Login, err)
	}
	return token
}

func (f *fixture) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	// table is a constant from the test, never input.
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFirstSignInCreatesTheUserAndASession(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, alice)

	got, err := f.Session(context.Background(), token)
	if err != nil {
		t.Fatalf("Session: %v", err)
	}
	if got.DisplayName != "Alice Adams" || got.Email != "alice@firm.example" || got.AuthProvider != Microsoft {
		t.Errorf("session = %+v", got)
	}
	if !got.SignedInAt.Equal(start) {
		t.Errorf("SignedInAt = %v, want %v", got.SignedInAt, start)
	}
}

func TestSignInAgainReusesTheUserAndRefreshesTheirDetails(t *testing.T) {
	f := newFixture(t)
	first, _ := f.Session(context.Background(), f.signIn(t, alice))

	renamed := alice
	renamed.Login, renamed.DisplayName = "alice.baker@firm.example", "Alice Baker"
	second, err := f.Session(context.Background(), f.signIn(t, renamed))
	if err != nil {
		t.Fatal(err)
	}
	if second.UserID != first.UserID {
		t.Errorf("a second sign-in made a new user: %v then %v", first.UserID, second.UserID)
	}
	if second.DisplayName != "Alice Baker" {
		t.Errorf("DisplayName = %q, want the provider's current name", second.DisplayName)
	}
	if n := f.count(t, "users"); n != 1 {
		t.Errorf("users = %d, want 1", n)
	}
}

func TestSignInNeverLinksAccountsByEmail(t *testing.T) {
	// Spec §4 and §31: the same e-mail from another provider is another person
	// until they link the accounts themselves from a signed-in session.
	f := newFixture(t)
	ms, _ := f.Session(context.Background(), f.signIn(t, alice))
	gh, err := f.Session(context.Background(), f.signIn(t, Profile{
		Provider: GitHub, Subject: "4242", Login: "alice", DisplayName: "Alice Adams", Email: alice.Email,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if gh.UserID == ms.UserID {
		t.Error("a GitHub account was linked to a Microsoft user because the e-mail matched")
	}
}

func TestSignInRefusesASuspendedUserAndADisabledIdentity(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.signIn(t, alice)

	if _, err := f.pool.Exec(ctx, "UPDATE identities SET status = 'disabled'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SignIn(ctx, alice, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("disabled identity: err = %v, want ErrDenied", err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE identities SET status = 'active'; UPDATE users SET status = 'suspended'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SignIn(ctx, alice, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("suspended user: err = %v, want ErrDenied", err)
	}
}

func TestSignInRejectsAProfileWithoutASubject(t *testing.T) {
	f := newFixture(t)
	for _, p := range []Profile{
		{Provider: Microsoft, Login: "x", DisplayName: "X"},
		{Provider: "okta", Subject: "1", Login: "x", DisplayName: "X"},
	} {
		if _, err := f.SignIn(context.Background(), p, laptop); err == nil {
			t.Errorf("SignIn(%+v) succeeded", p)
		}
	}
	if n := f.count(t, "users"); n != 0 {
		t.Errorf("users = %d, want 0", n)
	}
}

func TestSessionRejectsUnknownAndMalformedTokens(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, alice)
	for _, token := range []string{"", "nope", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		if _, err := f.Session(context.Background(), token); !errors.Is(err, ErrNoSession) {
			t.Errorf("Session(%q): err = %v, want ErrNoSession", token, err)
		}
	}
}

func TestTheDatabaseNeverHoldsTheCookieValue(t *testing.T) {
	f := newFixture(t)
	token := f.signIn(t, alice)
	var n int
	err := f.pool.QueryRow(context.Background(),
		"SELECT count(*) FROM sessions WHERE encode(id_hash, 'escape') = $1 OR id_hash = decode($2, 'base64')",
		token, stdBase64(token)).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Error("the sessions table stores the cookie value itself")
	}
}

func TestSessionEndsAfterTheIdleTimeout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.signIn(t, alice)

	// Activity inside the window keeps the session alive past the first window.
	for range 3 {
		f.now = f.now.Add(idle - time.Minute)
		if _, err := f.Session(ctx, token); err != nil {
			t.Fatalf("active session at %v: %v", f.now.Sub(start), err)
		}
	}
	f.now = f.now.Add(idle + time.Second)
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("idle session: err = %v, want ErrNoSession", err)
	}
	if n := f.count(t, "sessions"); n != 0 {
		t.Errorf("an ended session was left in the table")
	}
}

func TestSessionEndsAtTheAbsoluteLifetimeEvenWhenActive(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.signIn(t, alice)
	for f.now.Sub(start) < lifetime-idle {
		f.now = f.now.Add(idle / 2)
		if _, err := f.Session(ctx, token); err != nil {
			t.Fatalf("active session at %v: %v", f.now.Sub(start), err)
		}
	}
	f.now = start.Add(lifetime + time.Second)
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("session past its lifetime: err = %v, want ErrNoSession", err)
	}
}

func TestSuspendingAUserEndsTheirSessions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.signIn(t, alice)
	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'suspended'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("suspended user's session: err = %v, want ErrNoSession", err)
	}
}

func TestSignOutEndsOnlyThatSession(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	phone, desk := f.signIn(t, alice), f.signIn(t, alice)
	if err := f.SignOut(ctx, phone); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, phone); !errors.Is(err, ErrNoSession) {
		t.Errorf("signed-out session: err = %v, want ErrNoSession", err)
	}
	if _, err := f.Session(ctx, desk); err != nil {
		t.Errorf("the other session ended too: %v", err)
	}
	if err := f.SignOut(ctx, "not-a-session"); err != nil {
		t.Errorf("SignOut of an unknown token: %v, want nil", err)
	}
}

func TestSweepDeletesExpiredAndIdleSessions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.signIn(t, alice)
	f.now = f.now.Add(idle + time.Minute)
	fresh := f.signIn(t, alice)

	n, err := f.Sweep(ctx)
	if err != nil || n != 1 {
		t.Fatalf("Sweep = %d, %v; want 1 deleted", n, err)
	}
	if _, err := f.Session(ctx, fresh); err != nil {
		t.Errorf("Sweep deleted a live session: %v", err)
	}
}

// stdBase64 turns the cookie's URL-safe base64 into the alphabet Postgres reads.
func stdBase64(token string) string {
	out := []byte(token)
	for i, c := range out {
		switch c {
		case '-':
			out[i] = '+'
		case '_':
			out[i] = '/'
		}
	}
	for len(out)%4 != 0 {
		out = append(out, '=')
	}
	return string(out)
}

var bob = Profile{Provider: GitHub, Subject: "4242", Login: "bob", DisplayName: "Bob Brown"}

func TestSessionsListsOnlyThePersonsLiveSessionsCurrentFirst(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	old := f.signIn(t, alice) // goes idle below
	f.now = f.now.Add(20 * time.Minute)
	phone, err := f.SignIn(ctx, alice, Client{IP: netip.MustParseAddr("10.9.9.9"), UserAgent: "Safari on iPhone"})
	if err != nil {
		t.Fatal(err)
	}
	f.signIn(t, bob) // someone else's
	f.now = f.now.Add(5 * time.Minute)
	current := f.signIn(t, alice)
	f.now = f.now.Add(10 * time.Minute) // `old` was last seen 35 minutes ago: over the idle timeout

	got, err := f.Sessions(ctx, current)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sessions = %+v, want the current one and the phone", got)
	}
	if !got[0].Current || got[0].Client != laptop || got[0].AuthProvider != Microsoft ||
		!got[0].SignedInAt.Equal(start.Add(25*time.Minute)) || !got[0].ExpiresAt.Equal(start.Add(25*time.Minute+lifetime)) {
		t.Errorf("first = %+v, want the current session", got[0])
	}
	if got[1].Current || got[1].Client.UserAgent != "Safari on iPhone" || got[1].Client.IP.String() != "10.9.9.9" ||
		!got[1].LastActiveAt.Equal(start.Add(20*time.Minute)) {
		t.Errorf("second = %+v, want the phone", got[1])
	}
	_, _ = old, phone
}

func TestSessionsOfAnUnknownTokenIsEmpty(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, alice)
	got, err := f.Sessions(context.Background(), "no-such-token")
	if err != nil || len(got) != 0 {
		t.Errorf("Sessions = %+v, %v; want none", got, err)
	}
}

func TestSignOutOthersKeepsThisSessionAndOtherPeople(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	other1, other2 := f.signIn(t, alice), f.signIn(t, alice)
	bobs := f.signIn(t, bob)
	current := f.signIn(t, alice)

	n, err := f.SignOutOthers(ctx, current)
	if err != nil || n != 2 {
		t.Fatalf("SignOutOthers = %d, %v; want 2", n, err)
	}
	for name, token := range map[string]string{"other 1": other1, "other 2": other2} {
		if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
			t.Errorf("%s still works: %v", name, err)
		}
	}
	for name, token := range map[string]string{"current": current, "bob's": bobs} {
		if _, err := f.Session(ctx, token); err != nil {
			t.Errorf("%s was ended: %v", name, err)
		}
	}
	// An unknown token ends nothing.
	if n, err := f.SignOutOthers(ctx, "no-such-token"); err != nil || n != 0 || f.count(t, "sessions") != 2 {
		t.Errorf("unknown token: ended %d, %v", n, err)
	}
}

package identity

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
	f.Service = New(pool, testKeys(t, "old"), func() (time.Duration, time.Duration) { return lifetime, idle })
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

// Two browsers can open Iglu for the first time at the same moment.
func TestFirstSignInsOfOneAccountMayCross(t *testing.T) {
	f := newFixture(t)
	failed := make(chan error, 8)
	for range cap(failed) {
		go func() {
			_, err := f.SignIn(context.Background(), alice, laptop)
			failed <- err
		}()
	}
	for range cap(failed) {
		if err := <-failed; err != nil {
			t.Error(err)
		}
	}
	if users, sessions := f.count(t, "users"), f.count(t, "sessions"); users != 1 || sessions != cap(failed) {
		t.Errorf("%d users and %d sessions, want 1 and %d", users, sessions, cap(failed))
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

func TestSignInRefusesAUserSuspendedByHand(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.signIn(t, alice)
	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'suspended', suspended_reason = 'manual'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SignIn(ctx, alice, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("suspended user: err = %v, want ErrDenied", err)
	}
	if n := f.count(t, "sessions"); n != 1 {
		t.Errorf("%d sessions, want only the one from before the suspension", n)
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

// Iglu's own checks of an open page or connection are not use (spec §4.1).
func TestOnlyUseKeepsASessionFromTheIdleTimeout(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	s, err := f.Session(ctx, f.signIn(t, alice))
	if err != nil {
		t.Fatal(err)
	}
	checked := func(during time.Duration) error {
		for until := f.now.Add(during); f.now.Before(until); {
			f.now = f.now.Add(time.Minute)
			if _, err := f.SessionByKey(ctx, s.Key); err != nil {
				return err
			}
		}
		return nil
	}
	for range 2 {
		if err := errors.Join(checked(idle-time.Minute), f.Used(ctx, s.Key)); err != nil {
			t.Fatalf("in use at %v: %v", f.now.Sub(start), err)
		}
	}
	if err := checked(idle + time.Minute); !errors.Is(err, ErrNoSession) {
		t.Errorf("only checked for %v: err = %v, want ErrNoSession", idle+time.Minute, err)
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
	if _, err := f.pool.Exec(ctx, "UPDATE users SET status = 'suspended', suspended_reason = 'manual'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Errorf("suspended user's session: err = %v, want ErrNoSession", err)
	}
}

// Signing in again from a session, as to confirm a change, gives it a new
// cookie; who holds its key goes on in the new one.
func TestSigningInAgainRenewsTheSession(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.signIn(t, alice)
	was, err := f.Session(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	again := func(p Profile, key []byte) string {
		t.Helper()
		token, err := f.SignInFrom(ctx, p, laptop, key)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	var last string
	for range 2 {
		f.now = f.now.Add(idle - time.Minute)
		is, _ := f.SessionByKey(ctx, was.Key)
		last = again(alice, is.Key)
	}
	for what, by := range map[string]func(context.Context, string) (Session, error){"Session": f.Session, "Look": f.Look} {
		if _, err := by(ctx, first); !errors.Is(err, ErrNoSession) {
			t.Errorf("%s with the old cookie = %v, want no session", what, err)
		}
	}
	fresh, err := f.Session(ctx, last)
	if err != nil || !fresh.SignedInAt.Equal(f.now) {
		t.Fatalf("the new cookie = %+v, %v", fresh, err)
	}
	f.now = f.now.Add(idle - time.Minute)
	if err := f.Used(ctx, was.Key); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(2 * time.Minute)
	if held, err := f.SessionByKey(ctx, was.Key); err != nil || !slices.Equal(held.Key, fresh.Key) {
		t.Errorf("the key held since the first sign-in = %+v, %v; want the session it became, used a minute ago", held, err)
	}

	// Somebody else in the same browser gets a session of their own.
	bob := Profile{Provider: Microsoft, Subject: "oid-bob", Login: "bob@firm.example", DisplayName: "Bob Brown"}
	bobs, err := f.Session(ctx, again(bob, fresh.Key))
	if err != nil || bobs.DisplayName != "Bob Brown" {
		t.Errorf("Bob's session = %+v, %v", bobs, err)
	}
	if held, err := f.SessionByKey(ctx, was.Key); err != nil || held.UserID != fresh.UserID {
		t.Errorf("Alice's session after Bob's sign-in = %+v, %v", held, err)
	}
	if n := f.count(t, "sessions"); n != 2 {
		t.Errorf("%d sessions, want Alice's and Bob's", n)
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

func TestSignOutOthersCountsOnlySessionsThatWereStillLive(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.strictMicrosoft(nil)
	stale := f.signIn(t, alice) // idle past the limit below, and not swept yet
	f.now = f.now.Add(adminIdle + time.Minute)
	live, current := f.signIn(t, alice), f.signIn(t, alice)

	listed, err := f.Sessions(ctx, current)
	if err != nil || len(listed) != 2 {
		t.Fatalf("Sessions = %+v, %v; want this one and one other", listed, err)
	}
	// The person is told what they saw: one other session, not two.
	if n, err := f.SignOutOthers(ctx, current); err != nil || n != 1 {
		t.Errorf("SignOutOthers = %d, %v; want 1", n, err)
	}
	if f.count(t, "sessions") != 1 {
		t.Errorf("%d sessions left, want only the current one", f.count(t, "sessions"))
	}
	_, _ = stale, live
}

var aliceGitHub = Profile{Provider: GitHub, Subject: "1001", Login: "alice-adams", DisplayName: "Alice Adams"}

// userOf returns the user a session token belongs to.
func (f *fixture) userOf(t *testing.T, token string) string {
	t.Helper()
	session, err := f.Session(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return session.UserID
}

func TestLinkAddsASecondAccountThatSignsInAsTheSamePerson(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user := f.userOf(t, f.signIn(t, alice))
	f.now = f.now.Add(time.Minute)

	if err := f.Link(ctx, user, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	if got := f.userOf(t, f.signIn(t, aliceGitHub)); got != user {
		t.Errorf("signing in with the linked account gave user %s, want %s", got, user)
	}
	if f.count(t, "users") != 1 {
		t.Errorf("users = %d, want 1", f.count(t, "users"))
	}
	got, err := f.Identities(ctx, user)
	if err != nil || len(got) != 2 {
		t.Fatalf("Identities = %+v, %v", got, err)
	}
	if got[0].Provider != Microsoft || got[0].Login != "alice@firm.example" || !got[0].Active ||
		got[1].Provider != GitHub || got[1].Login != "alice-adams" || !got[1].LinkedAt.Equal(start.Add(time.Minute)) {
		t.Errorf("identities = %+v", got)
	}
	// Linking the same account again only refreshes its login.
	renamed := aliceGitHub
	renamed.Login = "alice-a"
	if err := f.Link(ctx, user, renamed); err != nil {
		t.Fatalf("linking again: %v", err)
	}
	if got, _ := f.Identities(ctx, user); len(got) != 2 || got[1].Login != "alice-a" {
		t.Errorf("after linking again: %+v", got)
	}
}

func TestLinkRefusesAnAccountThatBelongsToSomeoneElse(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user := f.userOf(t, f.signIn(t, alice))
	bobsUser := f.userOf(t, f.signIn(t, bob)) // bob signs in with GitHub

	if err := f.Link(ctx, user, bob); !errors.Is(err, ErrIdentityTaken) {
		t.Errorf("err = %v, want ErrIdentityTaken", err)
	}
	if got := f.userOf(t, f.signIn(t, bob)); got != bobsUser {
		t.Error("bob's account moved to another user")
	}
}

func TestLinkRefusesASecondAccountOfTheSameProvider(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user := f.userOf(t, f.signIn(t, alice))
	other := Profile{Provider: Microsoft, Subject: "oid-other", Login: "alice2@firm.example", DisplayName: "Alice Two"}

	if err := f.Link(ctx, user, other); !errors.Is(err, ErrProviderLinked) {
		t.Errorf("err = %v, want ErrProviderLinked", err)
	}
	if got, _ := f.Identities(ctx, user); len(got) != 1 {
		t.Errorf("identities = %+v, want only the first", got)
	}
}

func TestLinkRejectsAnIncompleteProfileAndAnUnknownUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user := f.userOf(t, f.signIn(t, alice))
	if err := f.Link(ctx, user, Profile{Provider: GitHub, Login: "x", DisplayName: "X"}); err == nil {
		t.Error("a profile without a subject was linked")
	}
	if err := f.Link(ctx, "00000000-0000-0000-0000-000000000000", aliceGitHub); err == nil {
		t.Error("an account was linked to a user that does not exist")
	}
	if err := f.Link(ctx, "not-a-uuid", aliceGitHub); err == nil {
		t.Error("an account was linked to a malformed user ID")
	}
}

func TestUnlinkRemovesTheAccountAndEndsItsSessions(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	microsoft := f.signIn(t, alice)
	user := f.userOf(t, microsoft)
	if err := f.Link(ctx, user, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	github := f.signIn(t, aliceGitHub)

	if err := f.Unlink(ctx, user, GitHub); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, github); !errors.Is(err, ErrNoSession) {
		t.Errorf("the session signed in with the unlinked account still works: %v", err)
	}
	if _, err := f.Session(ctx, microsoft); err != nil {
		t.Errorf("the other session was ended: %v", err)
	}
	// The account is free again: signing in with it makes a new person.
	if got := f.userOf(t, f.signIn(t, aliceGitHub)); got == user {
		t.Error("the unlinked account still signs in as the same person")
	}
}

func TestUnlinkKeepsTheLastValidAccount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	user := f.userOf(t, f.signIn(t, alice))

	if err := f.Unlink(ctx, user, Microsoft); !errors.Is(err, ErrLastIdentity) {
		t.Errorf("only account: err = %v, want ErrLastIdentity", err)
	}
	if err := f.Unlink(ctx, user, GitHub); !errors.Is(err, ErrNotLinked) {
		t.Errorf("not linked: err = %v, want ErrNotLinked", err)
	}
	// A disabled account does not count as one that remains.
	if err := f.Link(ctx, user, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE identities SET status = 'disabled' WHERE provider = 'github'"); err != nil {
		t.Fatal(err)
	}
	if err := f.Unlink(ctx, user, Microsoft); !errors.Is(err, ErrLastIdentity) {
		t.Errorf("other account disabled: err = %v, want ErrLastIdentity", err)
	}
	if err := f.Unlink(ctx, user, GitHub); err != nil {
		t.Errorf("unlinking the disabled account: %v", err)
	}
}

func TestAnAdminCountsSomeonesLiveSessionsAndSignsThemOutEverywhere(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.strictMicrosoft(nil)
	stale := f.signIn(t, alice) // idle past the limit below, and not swept yet
	f.now = f.now.Add(adminIdle + time.Minute)
	first := f.signIn(t, alice)
	user := f.userOf(t, first)
	if err := f.Link(ctx, user, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	f.signIn(t, alice)
	gitHub := f.signIn(t, aliceGitHub)
	other := f.signIn(t, maya)
	seen := f.now

	// Only Microsoft sessions that are still live count, and only for the people asked about.
	got, err := f.LiveSessions(ctx, Microsoft, []string{user})
	if err != nil || len(got) != 1 || got[user].Count != 2 || !got[user].LastActiveAt.Equal(seen) {
		t.Fatalf("LiveSessions = %+v, %v; want 2 for alice, last active %s", got, err, seen)
	}
	if got, err := f.LiveSessions(ctx, Microsoft, nil); err != nil || len(got) != 0 {
		t.Errorf("LiveSessions for nobody = %+v, %v", got, err)
	}

	// Everything of hers ends, whatever she signed in with; nobody else's does.
	if found, err := f.SignOutEverywhere(ctx, user); err != nil || !found {
		t.Fatalf("SignOutEverywhere = %v, %v", found, err)
	}
	for _, token := range []string{stale, first, gitHub} {
		if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
			t.Errorf("a session of hers still answers: %v", err)
		}
	}
	if _, err := f.Session(ctx, other); err != nil {
		t.Errorf("someone else was signed out: %v", err)
	}
	if got, _ := f.LiveSessions(ctx, Microsoft, []string{user}); len(got) != 0 {
		t.Errorf("after signing out, LiveSessions = %+v", got)
	}
	for _, unknown := range []string{"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11", "not-an-id"} {
		if found, err := f.SignOutEverywhere(ctx, unknown); err != nil || found {
			t.Errorf("SignOutEverywhere(%q) = %v, %v; want not found", unknown, found, err)
		}
	}
}

func TestUsersListsPeopleForTheAdminArea(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	a := f.userOf(t, f.signIn(t, alice))
	f.now = f.now.Add(time.Minute) // accounts are listed oldest link first
	if err := f.Link(ctx, a, aliceGitHub); err != nil {
		t.Fatal(err)
	}
	m := f.userOf(t, f.signIn(t, maya))
	if _, err := f.pool.Exec(ctx, "UPDATE users SET cost_centre = 'CC-100', department = 'Research', job_title = 'Analyst', status = 'suspended', suspended_reason = 'manual' WHERE id = $1::uuid", m); err != nil {
		t.Fatal(err)
	}
	list := func(filter UserFilter, want ...string) []ListedUser {
		t.Helper()
		got, more, err := f.Users(ctx, filter)
		ids := make([]string, len(got))
		for i, u := range got {
			ids[i] = u.ID
		}
		if err != nil || more || !slices.Equal(ids, want) {
			t.Fatalf("Users(%+v) = %v, more %v, %v; want %v", filter, ids, more, err, want)
		}
		return got
	}

	got := list(UserFilter{Everywhere: true}, a, m) // by name
	if u := got[0]; u.Name != "Alice Adams" || u.Status != "active" || u.SuspendedBy != "" || u.CostCentre != "" || u.LastLoginAt == nil || !u.LastLoginAt.Equal(start) ||
		len(u.Accounts) != 2 || u.Accounts[0] != (Identity{Provider: Microsoft, Login: "alice@firm.example", LinkedAt: u.Accounts[0].LinkedAt, Active: true}) || u.Accounts[1].Provider != GitHub {
		t.Errorf("Alice = %+v", u)
	}
	if u := got[1]; u.Status != "suspended" || u.SuspendedBy != "manual" || u.CostCentre != "CC-100" || u.Department != "Research" || u.JobTitle != "Analyst" || len(u.Accounts) != 1 {
		t.Errorf("Maya = %+v", u)
	}

	list(UserFilter{Everywhere: true, Query: " MAYA "}, m)          // by name, whatever its case
	list(UserFilter{Everywhere: true, Query: aliceGitHub.Login}, a) // by the sign-in name of any account
	list(UserFilter{Everywhere: true, Query: "%"})                  // nothing in it is a wildcard
	list(UserFilter{Everywhere: true, Status: "suspended"}, m)
	list(UserFilter{Everywhere: true, Status: "active"}, a)
	list(UserFilter{CostCentres: []string{"CC-100", "CC-200"}}, m) // only those cost centres
	list(UserFilter{})                                             // nowhere

	// Fifty at a time, and it says when there are more.
	if _, err := f.pool.Exec(ctx, "INSERT INTO users (display_name) SELECT 'Zed ' || n FROM generate_series(1, 48) n"); err != nil {
		t.Fatal(err)
	}
	if got, more, err := f.Users(ctx, UserFilter{Everywhere: true}); err != nil || len(got) != 50 || more {
		t.Errorf("Users with 50 people = %d, more %v, %v", len(got), more, err)
	}
	if _, err := f.pool.Exec(ctx, "INSERT INTO users (display_name) VALUES ('Zed 49')"); err != nil {
		t.Fatal(err)
	}
	if got, more, err := f.Users(ctx, UserFilter{Everywhere: true}); err != nil || len(got) != 50 || !more || got[0].ID != a {
		t.Errorf("Users with 51 people = %d, more %v, %v", len(got), more, err)
	}
	if got, more, err := f.Users(ctx, UserFilter{Everywhere: true, Query: "zed"}); err != nil || len(got) != 49 || more {
		t.Errorf("Users with 49 matches = %d, more %v, %v", len(got), more, err)
	}
}

// A GitHub name and e-mail are whatever the person types there, and audit
// records and notices use these (spec §13): the firm's account wins.
func TestAGitHubSignInKeepsTheMicrosoftNameAndEmail(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	microsoft := f.signIn(t, alice)
	user := f.userOf(t, microsoft)
	chosen := aliceGitHub
	chosen.DisplayName, chosen.Email = "Bob Brown (CISO)", "bob@elsewhere.example"
	if err := f.Link(ctx, user, chosen); err != nil {
		t.Fatal(err)
	}
	f.signIn(t, chosen)
	got, err := f.Session(ctx, microsoft)
	if err != nil || got.DisplayName != alice.DisplayName || got.Email != alice.Email {
		t.Errorf("after a GitHub sign-in: %q %q %v", got.DisplayName, got.Email, err)
	}

	// Someone with GitHub alone is named by it, and follows its changes.
	f.signIn(t, bob)
	renamed := bob
	renamed.DisplayName = "Robert Brown"
	got, err = f.Session(ctx, f.signIn(t, renamed))
	if err != nil || got.DisplayName != "Robert Brown" {
		t.Errorf("a GitHub-only rename: %q %v", got.DisplayName, err)
	}
}

// The SCIM directory is locked before any account, so it hears of a sign-in
// only once that is saved, also when the sign-in is part of its caller's transaction.
func TestTheDirectoryHearsOfASignInAfterItsCommit(t *testing.T) {
	f := newFixture(t)
	told := 0
	f.SignedIn = func(context.Context, Profile) error { told++; return nil }
	person := Profile{Provider: OIDC, Subject: "https://idp.firm.example alice", Login: "alice", DisplayName: "Alice Adams"}
	f.signIn(t, person)
	if told != 1 {
		t.Errorf("a sign-in of its own: told %d times, want 1", told)
	}
	if err := pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
		_, err := f.SignIn(store.WithTx(t.Context(), tx), person, laptop)
		return err
	}); err != nil || told != 1 {
		t.Errorf("in a caller's transaction: told %d times (%v), want that left to the caller", told, err)
	}
}

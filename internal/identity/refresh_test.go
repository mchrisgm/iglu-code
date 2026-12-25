package identity

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// fakeProvider answers Refresh as the test tells it to.
type fakeProvider struct {
	next      string
	groups    []ExternalGroup
	directory *Directory
	err       error
	got       []string // the refresh tokens it was given
	during    func()   // runs while the provider is being asked
}

func (p *fakeProvider) Refresh(_ context.Context, token string) (Refreshed, error) {
	p.got = append(p.got, token)
	if p.during != nil {
		p.during()
	}
	return Refreshed{RefreshToken: p.next, Groups: p.groups, Directory: p.directory}, p.err
}

var (
	octo     = Profile{Provider: GitHub, Subject: "1001", Login: "alice-gh", DisplayName: "Alice Adams"}
	interval = 15 * time.Minute
)

// refresh runs one round and fails the test on an error.
func (f *fixture) refresh(t *testing.T, providers map[Provider]Refresher) RefreshResult {
	t.Helper()
	got, err := f.RefreshDue(context.Background(), providers, interval)
	if err != nil {
		t.Fatalf("RefreshDue: %v", err)
	}
	return got
}

// aliceWithBoth signs alice in with Microsoft, links her GitHub account and
// signs in with that too. It returns the two session tokens.
func (f *fixture) aliceWithBoth(t *testing.T) (microsoft, github string) {
	t.Helper()
	microsoft = f.signIn(t, withToken(alice, "rt-1"))
	session, err := f.Session(context.Background(), microsoft)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Link(context.Background(), session.UserID, withToken(octo, "ghr-1")); err != nil {
		t.Fatal(err)
	}
	return microsoft, f.signIn(t, withToken(octo, "ghr-1"))
}

func (f *fixture) live(t *testing.T, token string) bool {
	t.Helper()
	_, err := f.Session(context.Background(), token)
	if err != nil && !errors.Is(err, ErrNoSession) {
		t.Fatal(err)
	}
	return err == nil
}

func (f *fixture) status(t *testing.T, p Profile) (identity, user string) {
	t.Helper()
	err := f.pool.QueryRow(context.Background(),
		`SELECT i.status, u.status FROM identities i JOIN users u ON u.id = i.user_id WHERE i.provider = $1 AND i.subject = $2`,
		string(p.Provider), p.Subject).Scan(&identity, &user)
	if err != nil {
		t.Fatal(err)
	}
	return identity, user
}

func TestRefreshAsksEachProviderOnceAnIntervalAndKeepsTheNewToken(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "rt-1"))
	microsoft := &fakeProvider{next: "rt-2"}
	providers := map[Provider]Refresher{Microsoft: microsoft}

	// The sign-in itself was a check, so nothing is due yet.
	f.now = start.Add(interval - time.Second)
	if got := f.refresh(t, providers); got != (RefreshResult{}) {
		t.Fatalf("before the interval: %+v, want nothing", got)
	}
	f.now = start.Add(interval)
	if got := f.refresh(t, providers); got != (RefreshResult{Checked: 1}) {
		t.Fatalf("at the interval: %+v, want one account checked", got)
	}
	if len(microsoft.got) != 1 || microsoft.got[0] != "rt-1" {
		t.Errorf("the provider was given %q, want rt-1", microsoft.got)
	}
	if got := f.storedToken(t, alice); got != "rt-2" {
		t.Errorf("stored token = %q, want rt-2", got)
	}
	if got := f.refresh(t, providers); got != (RefreshResult{}) {
		t.Fatalf("straight after: %+v, want nothing", got)
	}
}

func TestARevokedMicrosoftAccountSuspendsTheUserUntilMicrosoftVouchesAgain(t *testing.T) {
	f := newFixture(t)
	msSession, ghSession := f.aliceWithBoth(t)
	f.now = start.Add(interval)
	got := f.refresh(t, map[Provider]Refresher{
		Microsoft: &fakeProvider{err: errors.Join(errors.New("invalid_grant"), ErrRevoked)},
		GitHub:    &fakeProvider{next: "ghr-2"},
	})
	if got.Revoked != 1 || got.Suspended != 1 {
		t.Fatalf("result = %+v, want one account revoked and one user suspended", got)
	}
	if identity, user := f.status(t, alice); identity != "disabled" || user != "suspended" {
		t.Errorf("Microsoft account %s, user %s; want disabled, suspended", identity, user)
	}
	if f.sealedToken(t, alice) != nil {
		t.Error("the revoked account's token is still stored")
	}
	if f.live(t, msSession) || f.live(t, ghSession) {
		t.Error("a suspended user still has a live session")
	}
	// Their GitHub account is fine, but Microsoft says the person is gone.
	if _, err := f.SignIn(context.Background(), octo, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("GitHub sign-in while Microsoft refuses: err = %v, want ErrDenied", err)
	}
	// Microsoft lets them sign in again, so the account is good again.
	back := f.signIn(t, withToken(alice, "rt-3"))
	if !f.live(t, back) {
		t.Error("the session after signing in again is not live")
	}
	if identity, user := f.status(t, alice); identity != "active" || user != "active" {
		t.Errorf("after signing in again: account %s, user %s; want active, active", identity, user)
	}
}

func TestALostGitHubMembershipDisablesOnlyThatAccount(t *testing.T) {
	f := newFixture(t)
	msSession, ghSession := f.aliceWithBoth(t)
	f.now = start.Add(interval)
	got := f.refresh(t, map[Provider]Refresher{
		Microsoft: &fakeProvider{next: "rt-2"},
		GitHub:    &fakeProvider{next: "ghr-2", err: ErrRevoked},
	})
	if got.Revoked != 1 || got.Suspended != 0 || got.Checked != 2 {
		t.Fatalf("result = %+v, want two checked, one revoked, nobody suspended", got)
	}
	if identity, user := f.status(t, octo); identity != "disabled" || user != "active" {
		t.Errorf("GitHub account %s, user %s; want disabled, active", identity, user)
	}
	if !f.live(t, msSession) {
		t.Error("the Microsoft session ended")
	}
	if f.live(t, ghSession) {
		t.Error("the session signed in with the disabled account is still live")
	}
	// Back in the organisation: GitHub vouches again at the next sign-in.
	f.signIn(t, withToken(octo, "ghr-3"))
	if identity, _ := f.status(t, octo); identity != "active" {
		t.Errorf("after signing in again the GitHub account is %s", identity)
	}
}

// A provider refuses a token to another client ID with the words it has for a
// leaver, so Iglu does not ask with it (issue #434).
func TestAnotherClientIDHasPeopleSignInAgainWithinADay(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	clients := map[Provider]string{Microsoft: "app-1", GitHub: "app-1"}
	f.ClientID = func(p Provider) string { return clients[p] }
	msSession, ghSession := f.aliceWithBoth(t)
	user := f.userOf(t, msSession)
	leaver := &fakeProvider{err: ErrRevoked}
	refuses := map[Provider]Refresher{Microsoft: leaver, GitHub: leaver}

	// Another GitHub App: only what rests on it ends.
	clients[GitHub] = "app-2"
	f.now = start.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{Microsoft: &fakeProvider{next: "rt-2"}, GitHub: leaver}); got != (RefreshResult{Checked: 1, Skipped: 1}) {
		t.Fatalf("result = %+v, want one checked, one skipped", got)
	}
	if f.live(t, ghSession) || !f.live(t, msSession) {
		t.Error("want only the GitHub session ended")
	}

	// Another Microsoft application: she signs in again, and nobody asked
	// about her with the token of the one before.
	clients[Microsoft] = "app-2"
	resources := &resourceProvider{}
	if _, _, err := f.ResourceToken(ctx, map[Provider]Refresher{Microsoft: resources}, user, "sql"); !errors.Is(err, ErrNoToken) || len(resources.got) != 0 {
		t.Errorf("a token for her data: %v after %d redemptions, want ErrNoToken and none", err, len(resources.got))
	}
	if err := f.RefreshNow(ctx, refuses, user, Microsoft); !errors.Is(err, ErrNoToken) {
		t.Errorf("asked about by hand: %v, want ErrNoToken", err)
	}
	if f.live(t, msSession) || len(leaver.got) != 0 {
		t.Errorf("her session is live, or the provider was asked %d times", len(leaver.got))
	}
	back := f.signIn(t, withToken(alice, "rt-3"))
	f.now = f.now.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{Microsoft: &fakeProvider{next: "rt-4"}}); got.Checked != 1 || !f.live(t, back) {
		t.Errorf("after signing in again: %+v, live %v", got, f.live(t, back))
	}

	// She never signed in with GitHub again, which counts as gone after a day.
	f.now = start.Add(interval + newClientGrace - time.Minute)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: leaver}); got.Revoked != 0 {
		t.Errorf("within the day: %+v", got)
	}
	f.now = f.now.Add(time.Minute + interval)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: leaver}); got.Revoked != 1 || got.Suspended != 0 {
		t.Errorf("after the day: %+v, want one account gone", got)
	}
}

func TestLosingTheLastValidAccountSuspendsTheUser(t *testing.T) {
	f := newFixture(t)
	session := f.signIn(t, withToken(octo, "ghr-1"))
	f.now = start.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: &fakeProvider{err: ErrRevoked}}); got.Suspended != 1 {
		t.Fatalf("result = %+v, want the user suspended", got)
	}
	if f.live(t, session) {
		t.Error("the session is still live")
	}
	f.signIn(t, withToken(octo, "ghr-2"))
	if identity, user := f.status(t, octo); identity != "active" || user != "active" {
		t.Errorf("after signing in again: account %s, user %s; want active, active", identity, user)
	}
}

func TestAProviderOutageChangesNothingButKeepsANewToken(t *testing.T) {
	f := newFixture(t)
	session := f.signIn(t, withToken(octo, "ghr-1"))
	github := &fakeProvider{next: "ghr-2", err: errors.New("github: status 500")}
	f.now = start.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: github}); got != (RefreshResult{Checked: 1, Failed: 1}) {
		t.Fatalf("result = %+v, want one checked and failed", got)
	}
	if identity, user := f.status(t, octo); identity != "active" || user != "active" || !f.live(t, session) {
		t.Errorf("an outage changed the account (%s), the user (%s) or the session", identity, user)
	}
	// GitHub had already retired ghr-1.
	if got := f.storedToken(t, octo); got != "ghr-2" {
		t.Errorf("stored token = %q, want ghr-2", got)
	}
	// No hammering: the next try waits for the next interval.
	if got := f.refresh(t, map[Provider]Refresher{GitHub: github}); got != (RefreshResult{}) {
		t.Fatalf("straight after a failure: %+v, want nothing", got)
	}
}

func TestRefreshSkipsWhatItCannotCheck(t *testing.T) {
	f := newFixture(t)
	f.aliceWithBoth(t)
	f.keys = testKeys(t, "new") // the stored tokens no longer open
	f.now = start.Add(interval)
	github := &fakeProvider{next: "x"}
	// Microsoft is not configured; GitHub is, but its token cannot be opened.
	if got := f.refresh(t, map[Provider]Refresher{GitHub: github}); got != (RefreshResult{Skipped: 2}) {
		t.Fatalf("result = %+v, want two skipped", got)
	}
	if len(github.got) != 0 {
		t.Error("the provider was asked without a token")
	}
	if identity, user := f.status(t, octo); identity != "active" || user != "active" {
		t.Errorf("skipping changed the account (%s) or the user (%s)", identity, user)
	}
}

func TestAUserSuspendedByHandIsNotRefreshedAndCannotSignInAgain(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "rt-1"))
	if _, err := f.pool.Exec(context.Background(), "UPDATE users SET status = 'suspended', suspended_reason = 'manual'"); err != nil {
		t.Fatal(err)
	}
	microsoft := &fakeProvider{next: "rt-2"}
	f.now = start.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{Microsoft: microsoft}); got != (RefreshResult{}) || len(microsoft.got) != 0 {
		t.Fatalf("result = %+v, provider asked %d times; want nothing", got, len(microsoft.got))
	}
	if _, err := f.SignIn(context.Background(), alice, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("sign-in while suspended by hand: err = %v, want ErrDenied", err)
	}
}

func TestAnAccountBeingCheckedIsSavedEvenWhenTheServerIsStopping(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(octo, "ghr-1"))
	f.now = start.Add(interval)
	ctx, stop := context.WithCancel(context.Background())
	// GitHub retires ghr-1 as it answers; losing ghr-2 would lock the person out.
	github := &fakeProvider{next: "ghr-2", during: stop}
	if _, err := f.RefreshDue(ctx, map[Provider]Refresher{GitHub: github}, interval); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := f.storedToken(t, octo); got != "ghr-2" {
		t.Errorf("stored token = %q, want ghr-2", got)
	}
}

func TestRefreshNowAsksAboutOneAccountWithoutWaitingForTheInterval(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	msSession, _ := f.aliceWithBoth(t)
	user := f.userOf(t, msSession)
	microsoft := &fakeProvider{next: "rt-2", groups: []ExternalGroup{quant}}
	github := &fakeProvider{next: "ghr-2"}
	providers := map[Provider]Refresher{Microsoft: microsoft, GitHub: github}

	// A moment after signing in, long before the interval: she activated a role at the provider.
	f.now = start.Add(time.Minute)
	if err := f.RefreshNow(ctx, providers, user, Microsoft); err != nil {
		t.Fatalf("RefreshNow: %v", err)
	}
	if got := f.groupsOf(t, alice); len(got) != 1 || got[0] != quant {
		t.Errorf("groups = %+v, want quant", got)
	}
	if got := f.storedToken(t, alice); got != "rt-2" {
		t.Errorf("stored token = %q, want rt-2", got)
	}
	if len(github.got) != 0 {
		t.Error("her other account was asked about too")
	}
	// It counts as a check: the round that follows leaves the account alone.
	f.now = start.Add(interval)
	if got := f.refresh(t, providers); got != (RefreshResult{Checked: 1}) || len(microsoft.got) != 1 || len(github.got) != 1 {
		t.Errorf("the round after: %+v, want only her GitHub account checked", got)
	}
}

func TestRefreshNowSaysWhyItCouldNotRefresh(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	msSession, ghSession := f.aliceWithBoth(t)
	user := f.userOf(t, msSession)
	f.now = start.Add(time.Minute)

	// The provider is not set up to be asked again.
	if err := f.RefreshNow(ctx, map[Provider]Refresher{}, user, Microsoft); !errors.Is(err, ErrNoToken) {
		t.Errorf("no refresher: %v, want ErrNoToken", err)
	}
	// Nobody has such an account.
	if err := f.RefreshNow(ctx, map[Provider]Refresher{}, "00000000-0000-4000-8000-000000000000", Microsoft); !errors.Is(err, ErrNoToken) {
		t.Errorf("an unknown person: %v, want ErrNoToken", err)
	}
	// An outage changes nothing.
	down := &fakeProvider{err: errors.New("entra: status 503")}
	if err := f.RefreshNow(ctx, map[Provider]Refresher{Microsoft: down}, user, Microsoft); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an outage: %v, want ErrUnavailable", err)
	}
	if identity, _ := f.status(t, alice); identity != "active" || !f.live(t, msSession) {
		t.Error("an outage changed the account or ended the session")
	}
	// A refusal is the same as in the background round: the account is disabled and its sessions end.
	gone := &fakeProvider{err: errors.Join(errors.New("bad_refresh_token"), ErrRevoked)}
	if err := f.RefreshNow(ctx, map[Provider]Refresher{GitHub: gone}, user, GitHub); !errors.Is(err, ErrRevoked) {
		t.Errorf("a refusal: %v, want ErrRevoked", err)
	}
	if identity, user := f.status(t, octo); identity != "disabled" || user != "active" || f.live(t, ghSession) || !f.live(t, msSession) {
		t.Errorf("after a refusal: account %s, user %s; want the GitHub account disabled and only its session ended", identity, user)
	}
}

// Every notice makes all servers drop their caches and check whatever is open
// again, so an account that is as it was must send none.
func TestARefreshThatChangesNothingTellsNobody(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withGroups(withToken(octo, "ghr-1"), devs, quant))
	listen, err := f.pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer listen.Release()
	if _, err := listen.Exec(t.Context(), "LISTEN iglu_entitlements"); err != nil {
		t.Fatal(err)
	}
	told := func() (what []string) {
		for {
			wait, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			n, err := listen.Conn().WaitForNotification(wait)
			cancel()
			if err != nil {
				return what
			}
			what = append(what, n.Payload)
		}
	}
	github := &fakeProvider{next: "ghr-2", groups: []ExternalGroup{quant, devs, devs}}
	f.now = f.now.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: github}); got.Checked != 1 {
		t.Fatalf("checked %+v", got)
	}
	if got := told(); len(got) != 0 {
		t.Errorf("a refresh without a change told every server about %q", got)
	}
	github.groups = []ExternalGroup{quant}
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: github})
	if got := told(); !slices.Equal(got, []string{"external_groups"}) {
		t.Errorf("leaving a team told %q", got)
	}
	github.err = ErrRevoked
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{GitHub: github})
	if got := told(); !slices.Contains(got, "identities") {
		t.Errorf("a refused account told %q", got)
	}
}

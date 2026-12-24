package identity

import (
	"context"
	"errors"
	"testing"
)

var olga = Profile{Provider: OIDC, Subject: "sub-alice", Login: "alice.adams", DisplayName: "Alice A. Adams", Email: "a.adams@firm.example"}

// companyIs stores the company sign-in, as the settings page does.
func (f *fixture) companyIs(t *testing.T, p Provider) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', to_jsonb($1::text))
		ON CONFLICT (key) DO UPDATE SET value_json = EXCLUDED.value_json`, string(p)); err != nil {
		t.Fatal(err)
	}
	f.signInWith(t, Microsoft, GitHub, OIDC)
}

// signInWith stores the providers on the sign-in page.
func (f *fixture) signInWith(t *testing.T, on ...Provider) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO settings (key, value_json) VALUES ('identity.login_providers', to_jsonb($1::text[]))
		ON CONFLICT (key) DO UPDATE SET value_json = EXCLUDED.value_json`, on); err != nil {
		t.Fatal(err)
	}
}

// olgaWithMicrosoft is one person with an account at the OpenID Connect
// provider, which is the company sign-in, and a Microsoft account beside it.
func (f *fixture) olgaWithMicrosoft(t *testing.T) (company, other string) {
	t.Helper()
	f.companyIs(t, OIDC)
	company = f.signIn(t, withToken(olga, "ort-1"))
	if err := f.Link(context.Background(), f.userOf(t, company), withToken(alice, "rt-1")); err != nil {
		t.Fatal(err)
	}
	return company, f.signIn(t, withToken(alice, "rt-1"))
}

func TestMicrosoftIsTheCompanySignInUntilTheSettingSaysOtherwise(t *testing.T) {
	f := newFixture(t)
	if got, err := f.Company(context.Background()); err != nil || got != Microsoft {
		t.Fatalf("Company() = %q, %v; want microsoft", got, err)
	}
	f.companyIs(t, OIDC)
	if got, err := f.Company(context.Background()); err != nil || got != OIDC {
		t.Fatalf("Company() = %q, %v; want oidc", got, err)
	}
}

func TestOnlyASessionOfTheCompanySignInIsAnAdminSession(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	var asked []string
	f.strictMicrosoft(&asked) // admin sessions have the tighter limits
	company, other := f.olgaWithMicrosoft(t)
	for token, want := range map[string]bool{company: true, other: false} {
		asked = nil
		s, err := f.Session(ctx, token)
		if err != nil {
			t.Fatal(err)
		}
		if s.Admin() != want || s.Company != want {
			t.Errorf("a %s session: Admin() = %v, Company = %v; want %v", s.AuthProvider, s.Admin(), s.Company, want)
		}
		if want := map[bool]string{true: s.UserID + " true", false: s.UserID + " false"}[want]; len(asked) != 1 || asked[0] != want {
			t.Errorf("a %s session asked for the limits of %q, want %q", s.AuthProvider, asked, want)
		}
	}
	listed, err := f.Sessions(ctx, company)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range listed {
		want := lifetime
		if s.AuthProvider == OIDC {
			want = adminLifetime
		}
		if got := s.ExpiresAt.Sub(s.SignedInAt); got != want {
			t.Errorf("the listed %s session lasts %v, want %v", s.AuthProvider, got, want)
		}
	}
}

func TestLosingTheCompanyAccountSuspendsWhateverTheProvider(t *testing.T) {
	f := newFixture(t)
	company, other := f.olgaWithMicrosoft(t)
	f.now = start.Add(interval)
	// Losing the Microsoft account is now what losing GitHub's was.
	got := f.refresh(t, map[Provider]Refresher{Microsoft: &fakeProvider{err: ErrRevoked}, OIDC: &fakeProvider{next: "ort-2"}})
	if got.Revoked != 1 || got.Suspended != 0 {
		t.Fatalf("Microsoft refused the account: %+v, want one revoked and nobody suspended", got)
	}
	if f.live(t, other) || !f.live(t, company) {
		t.Error("only the Microsoft session should have ended")
	}
	f.signIn(t, withToken(alice, "rt-2"))

	f.now = f.now.Add(interval)
	got = f.refresh(t, map[Provider]Refresher{Microsoft: &fakeProvider{next: "rt-3"}, OIDC: &fakeProvider{err: ErrRevoked}})
	if got.Revoked != 1 || got.Suspended != 1 {
		t.Fatalf("the company sign-in refused the account: %+v, want the user suspended", got)
	}
	if f.live(t, company) {
		t.Error("a suspended user still has a live session")
	}
	if _, err := f.SignIn(context.Background(), alice, laptop); !errors.Is(err, ErrDenied) {
		t.Errorf("Microsoft sign-in while the company sign-in refuses: err = %v, want ErrDenied", err)
	}
	if !f.live(t, f.signIn(t, olga)) {
		t.Error("signing in there again did not lift the suspension")
	}
}

func TestTheCompanySignInSaysWhoSomeoneIs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	company, _ := f.olgaWithMicrosoft(t)
	s, err := f.Session(ctx, company)
	if err != nil {
		t.Fatal(err)
	}
	if s.DisplayName != olga.DisplayName || s.Email != olga.Email {
		t.Errorf("after a Microsoft sign-in they are %q, %q; want the company sign-in's name and address", s.DisplayName, s.Email)
	}

	f.signIn(t, withDirectory(olga, Directory{Department: "Research", CostCentre: "CC-100"}))
	f.signIn(t, withDirectory(alice, Directory{Department: "Old directory", CostCentre: "CC-999"}))
	if got := f.directoryOf(t, olga); got.Department != "Research" || got.CostCentre != "CC-100" {
		t.Errorf("stored %+v, want what the company sign-in said", got)
	}
}

// Extension spec §35.2: an account at a provider without a button on the
// sign-in page is no way in.
func TestAnAccountThatCanOnlyBeLinkedIsNoWayIn(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.companyIs(t, OIDC)
	github := f.signIn(t, withToken(aliceGitHub, "gho-1"))
	user := f.userOf(t, github)
	if err := f.Link(ctx, user, withToken(alice, "rt-1")); err != nil {
		t.Fatal(err)
	}
	// GitHub alone keeps Alice in once Microsoft has no button.
	if ids, names, err := f.PeopleLeftOut(ctx, []Provider{OIDC, GitHub}); err != nil || len(ids) != 0 {
		t.Errorf("left out without Microsoft = %q %q (%v)", ids, names, err)
	}
	ids, names, err := f.PeopleLeftOut(ctx, []Provider{OIDC})
	if err != nil || len(ids) != 1 || ids[0] != user || names[0] != "Alice Adams" {
		t.Errorf("left out without either = %q %q (%v)", ids, names, err)
	}
	f.signInWith(t, OIDC, GitHub)
	if err := f.Unlink(ctx, user, GitHub); !errors.Is(err, ErrLastIdentity) {
		t.Errorf("unlinking the only account with a button = %v, want ErrLastIdentity", err)
	}
	f.now = start.Add(interval)
	if got := f.refresh(t, map[Provider]Refresher{GitHub: &fakeProvider{err: ErrRevoked}, Microsoft: &fakeProvider{next: "rt-2"}}); got.Suspended != 1 {
		t.Errorf("GitHub refusing = %+v, want her suspended", got)
	}
	// It comes back with the button.
	f.signInWith(t, OIDC, GitHub, Microsoft)
	if _, err := f.SignIn(ctx, withToken(alice, "rt-3"), Client{}); err != nil {
		t.Errorf("signing in with Microsoft once it is back = %v", err)
	}
	if err := f.SuspendLeftOut(ctx, []string{user}); err != nil {
		t.Fatal(err)
	}
	var status string
	var sessions int
	if err := f.pool.QueryRow(ctx, `SELECT status || '/' || suspended_reason, (SELECT count(*) FROM sessions s WHERE s.user_id = u.id) FROM users u WHERE id = $1`, user).Scan(&status, &sessions); err != nil || status != "suspended/provider" || sessions != 0 {
		t.Errorf("suspended by hand = %s with %d sessions (%v)", status, sessions, err)
	}
}

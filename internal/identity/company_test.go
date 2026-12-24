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

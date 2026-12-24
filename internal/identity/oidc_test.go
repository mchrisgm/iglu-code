package identity

import (
	"context"
	"errors"
	"testing"
	"time"
)

const okta, ping = "https://firm.okta.example", "https://auth.ping.example/as"

func at(issuer, sub string) Profile {
	return Profile{Provider: OIDC, Subject: OIDCSubject(issuer, sub), Login: "alice@firm.example", DisplayName: "Alice Adams"}
}

func TestTheSameSubOfTwoIssuersIsTwoPeople(t *testing.T) {
	f := newFixture(t)
	one, two := f.signIn(t, at(okta, "42")), f.signIn(t, at(ping, "42"))
	if f.userOf(t, one) == f.userOf(t, two) {
		t.Error("the same sub at another issuer signed in as the same person")
	}
	if again := f.signIn(t, at(okta, "42")); f.userOf(t, again) != f.userOf(t, one) {
		t.Error("the same account became another person")
	}
}

func TestMovingToAnotherOIDCProviderDisablesTheAccountsAtTheOneBefore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// Alice also has a Microsoft account; Bob has only the OIDC one.
	microsoft := f.signIn(t, alice)
	if err := f.Link(ctx, f.userOf(t, microsoft), withGroups(at(okta, "alice"), ExternalGroup{ID: "Developers"})); err != nil {
		t.Fatal(err)
	}
	company, bob, newer := f.signIn(t, at(okta, "alice")), f.signIn(t, withToken(at(okta, "bob"), "rt-bob")), f.signIn(t, at(ping, "carol"))
	aliceID, bobID := f.userOf(t, microsoft), f.userOf(t, bob)
	for _, user := range []string{aliceID, bobID} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO cli_tokens (user_id, scopes, token_hash, token_expires_at, refresh_hash, machine, os, client_version, created_at, last_used_at, expires_at)
			VALUES ($1, '{}', $2, now() + interval '1 hour', $3, 'pc', 'linux', '1', now(), now(), now() + interval '1 day')`, user, []byte("t"+user), []byte("r"+user)); err != nil {
			t.Fatal(err)
		}
	}

	if n, err := f.OIDCAccountsElsewhere(ctx, ping); err != nil || n != 2 {
		t.Fatalf("OIDCAccountsElsewhere = %d, %v; want 2", n, err)
	}
	if n, err := f.DisableOIDCAccountsElsewhere(ctx, ping); err != nil || n != 2 {
		t.Fatalf("DisableOIDCAccountsElsewhere = %d, %v; want 2", n, err)
	}
	for name, want := range map[string]struct {
		token string
		live  bool
	}{"alice at Microsoft": {microsoft, true}, "alice at the old provider": {company, false}, "bob": {bob, false}, "carol at the new provider": {newer, true}} {
		if f.live(t, want.token) != want.live {
			t.Errorf("%s: live = %v, want %v", name, !want.live, want.live)
		}
	}
	for _, p := range []Profile{at(okta, "alice"), at(okta, "bob")} {
		if account, user := f.status(t, p); account != "disabled" || user != "active" {
			t.Errorf("%s: account %s and user %s, want disabled and active", p.Subject, account, user)
		}
	}
	if f.count(t, "external_groups") != 0 {
		t.Error("a disabled account kept its groups")
	}
	var token []byte
	if err := f.pool.QueryRow(ctx, "SELECT refresh_token FROM identities WHERE login = 'alice@firm.example' AND subject LIKE '%bob'").Scan(&token); err != nil || token != nil {
		t.Errorf("a disabled account kept its token: %v, %v", token, err)
	}
	var revoked, kept bool
	if err := f.pool.QueryRow(ctx, "SELECT (SELECT revoked_at IS NOT NULL FROM cli_tokens WHERE user_id = $1), (SELECT revoked_at IS NULL FROM cli_tokens WHERE user_id = $2)", bobID, aliceID).Scan(&revoked, &kept); err != nil || !revoked || !kept {
		t.Errorf("bob, with no account left, lost the command's sign-in: %v; alice kept hers: %v (%v)", revoked, kept, err)
	}

	// Each links again; until then the disabled account does not stand in the way.
	if err := f.Link(ctx, aliceID, at(ping, "alice")); err != nil {
		t.Fatalf("linking the account at the new provider: %v", err)
	}
	if again := f.signIn(t, at(ping, "alice")); f.userOf(t, again) != aliceID {
		t.Error("the new account signs in as somebody else")
	}
	if err := f.Link(ctx, aliceID, at(ping, "somebody")); !errors.Is(err, ErrProviderLinked) {
		t.Errorf("a second account at the same provider: %v, want ErrProviderLinked", err)
	}
}

func TestADisabledAccountOfTheSameOIDCProviderIsNotReplaced(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := f.userOf(t, f.signIn(t, alice))
	if err := f.Link(ctx, id, withToken(at(okta, "alice"), "rt")); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{OIDC: &fakeProvider{err: ErrRevoked}})
	if account, _ := f.status(t, at(okta, "alice")); account != "disabled" {
		t.Fatal("a refused account stayed active")
	}
	if err := f.Link(ctx, id, at(okta, "other")); !errors.Is(err, ErrProviderLinked) {
		t.Errorf("linking another account there: %v, want ErrProviderLinked", err)
	}
}

func TestARefreshThatSaysNothingAboutGroupsKeepsThem(t *testing.T) {
	f := newFixture(t)
	p := withToken(withGroups(at(okta, "alice"), ExternalGroup{ID: "Developers"}), "rt-1")
	f.signIn(t, p)
	for _, answer := range []Refreshed{
		{GroupsUnknown: true},
		{Subject: OIDCSubject(okta, "mallory"), Groups: []ExternalGroup{{ID: "Admins"}}}, // about somebody else
	} {
		f.now = f.now.Add(interval)
		f.refresh(t, map[Provider]Refresher{OIDC: answers(answer)})
		if groups := f.groupsOf(t, p); len(groups) != 1 || groups[0].ID != "Developers" {
			t.Errorf("after %+v the groups are %v", answer, groups)
		}
		if account, _ := f.status(t, p); account != "active" {
			t.Errorf("after %+v the account is %s", answer, account)
		}
	}
	f.now = f.now.Add(interval)
	f.refresh(t, map[Provider]Refresher{OIDC: answers{Subject: p.Subject}})
	if groups := f.groupsOf(t, p); len(groups) != 0 {
		t.Errorf("an answer without groups left %v", groups)
	}
}

// answers is a provider that answers every refresh with itself.
type answers Refreshed

func (a answers) Refresh(context.Context, string) (Refreshed, error) { return Refreshed(a), nil }

func TestTheLastSignInTestReplacesTheOneBefore(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, found, err := f.LastSignInTest(ctx); found || err != nil {
		t.Fatalf("a test nobody ran: %v, %v", found, err)
	}
	id := f.userOf(t, f.signIn(t, alice))
	for _, passed := range []bool{false, true} {
		if err := f.SaveSignInTest(ctx, id, SignInTest{SettingsHash: "h", Passed: passed, Report: []byte(`{"login":"alice"}`)}); err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := f.LastSignInTest(ctx)
	if err != nil || !found || !got.Passed || got.SettingsHash != "h" || got.By != alice.DisplayName || got.At.Sub(f.now).Abs() > time.Second {
		t.Errorf("LastSignInTest = %+v, %v, %v", got, found, err)
	}
}

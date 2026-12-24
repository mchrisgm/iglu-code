package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/keyring"
)

// testKeys is a keyring whose keys are named and derived from ids, newest first.
func testKeys(t *testing.T, ids ...string) *keyring.Keyring {
	t.Helper()
	entries := make([]string, len(ids))
	for i, id := range ids {
		entries[i] = id + ":" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte(id[:1]), 32))
	}
	keys, err := keyring.Parse(strings.Join(entries, ","))
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func (f *fixture) sealedToken(t *testing.T, p Profile) []byte {
	t.Helper()
	var sealed []byte
	err := f.pool.QueryRow(context.Background(),
		"SELECT refresh_token FROM identities WHERE provider = $1 AND subject = $2", string(p.Provider), p.Subject).Scan(&sealed)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func (f *fixture) storedToken(t *testing.T, p Profile) string {
	t.Helper()
	plain, err := f.keys.Open(f.sealedToken(t, p), tokenContext(p.Provider, p.Subject))
	if err != nil {
		t.Fatalf("opening the stored token of %s: %v", p.Login, err)
	}
	return string(plain)
}

func withToken(p Profile, token string) Profile {
	p.RefreshToken = token
	return p
}

func TestSignInStoresTheRefreshTokenSealed(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "refresh-one"))

	sealed := f.sealedToken(t, alice)
	if bytes.Contains(sealed, []byte("refresh-one")) {
		t.Fatal("the refresh token is stored in the clear")
	}
	if got := f.storedToken(t, alice); got != "refresh-one" {
		t.Fatalf("stored token = %q, want refresh-one", got)
	}
	// Bound to its row: the same bytes in another account's row do not open.
	if _, err := f.keys.Open(sealed, tokenContext(Microsoft, "oid-someone-else")); err == nil {
		t.Fatal("the sealed token opens for another account")
	}
}

func TestALaterSignInReplacesTheTokenAndOneWithoutKeepsIt(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "refresh-one"))
	f.signIn(t, withToken(alice, "refresh-two"))
	if got := f.storedToken(t, alice); got != "refresh-two" {
		t.Fatalf("after a second sign-in the token = %q, want refresh-two", got)
	}
	f.signIn(t, alice)
	if got := f.storedToken(t, alice); got != "refresh-two" {
		t.Fatalf("a sign-in with no token changed it to %q", got)
	}
	// Unless it waits because it is another client's (AnotherOIDCClient).
	ctx := context.Background()
	if _, err := f.pool.Exec(ctx, "UPDATE identities SET token_checked_at = now() + interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	f.signIn(t, alice)
	var left int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM identities WHERE refresh_token IS NOT NULL").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d tokens of the client before are left (%v)", left, err)
	}
}

func TestLinkStoresTheRefreshToken(t *testing.T) {
	f := newFixture(t)
	session, err := f.Session(context.Background(), f.signIn(t, alice))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Link(context.Background(), session.UserID, withToken(octo, "ghr_one")); err != nil {
		t.Fatal(err)
	}
	if got := f.storedToken(t, octo); got != "ghr_one" {
		t.Fatalf("token after linking = %q, want ghr_one", got)
	}
	// Linking the same account again brings a newer token.
	if err := f.Link(context.Background(), session.UserID, withToken(octo, "ghr_two")); err != nil {
		t.Fatal(err)
	}
	if got := f.storedToken(t, octo); got != "ghr_two" {
		t.Fatalf("token after linking again = %q, want ghr_two", got)
	}
}

func TestResealMovesStoredTokensToTheNewestKey(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "refresh-one"))
	bob := Profile{Provider: GitHub, Subject: "1002", Login: "bob", DisplayName: "Bob Brown"}
	f.signIn(t, bob) // no token: nothing to seal again
	session, err := f.Session(context.Background(), f.signIn(t, withToken(alice, "refresh-one")))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.LinkPush(context.Background(), session.UserID, alice.Subject, "push-refresh", false); err != nil {
		t.Fatal(err)
	}

	if _, err := f.pool.Exec(context.Background(), `UPDATE identities SET access_token = 'sealed with the old key', access_expires_at = now()`); err != nil {
		t.Fatal(err)
	}

	f.keys = testKeys(t, "new", "old")
	done, failed, err := f.Reseal(context.Background())
	if err != nil || done != 2 || failed != 0 {
		t.Fatalf("Reseal = %d, %d, %v; want 2 (the sign-in and push tokens), 0, nil", done, failed, err)
	}
	if f.keys.Stale(f.sealedToken(t, alice)) {
		t.Fatal("the token is still sealed with the old key")
	}
	var kept int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM identities WHERE refresh_token IS NOT NULL AND access_token IS NOT NULL`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("%d access tokens left under the old key, %v", kept, err)
	}
	// The old key can now be retired.
	f.keys = testKeys(t, "new")
	if got := f.storedToken(t, alice); got != "refresh-one" {
		t.Fatalf("token after rotation = %q, want refresh-one", got)
	}
	app := &pushApp{}
	if _, err := f.PushToken(context.Background(), app, session.UserID); err != nil || app.asked != "push-refresh" {
		t.Fatalf("push token after rotation: %v, asked with %q", err, app.asked)
	}
	if done, failed, err := f.Reseal(context.Background()); err != nil || done != 0 || failed != 0 {
		t.Fatalf("a second Reseal = %d, %d, %v; want 0, 0, nil", done, failed, err)
	}
}

func TestResealLeavesATokenItCannotOpen(t *testing.T) {
	f := newFixture(t)
	f.signIn(t, withToken(alice, "refresh-one"))
	before := f.sealedToken(t, alice)

	f.keys = testKeys(t, "new") // the old key was removed too early
	done, failed, err := f.Reseal(context.Background())
	if err != nil || done != 0 || failed != 1 {
		t.Fatalf("Reseal = %d, %d, %v; want 0, 1, nil", done, failed, err)
	}
	if !bytes.Equal(before, f.sealedToken(t, alice)) {
		t.Fatal("a token that could not be opened was changed")
	}
}

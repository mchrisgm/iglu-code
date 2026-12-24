package identity

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// pushApp hands out numbered push tokens and rotates the refresh token.
type pushApp struct {
	n       int
	asked   string // the refresh token it was last given
	revoked bool
}

func (p *pushApp) Token(_ context.Context, rt string) (Refreshed, error) {
	p.asked = rt
	if p.revoked {
		return Refreshed{}, ErrRevoked
	}
	p.n++
	return Refreshed{AccessToken: "push-" + strconv.Itoa(p.n), RefreshToken: "rt-" + strconv.Itoa(p.n), AccessExpiry: time.Now().Add(time.Hour)}, nil
}

func TestThePushAppLinksOnlyThePersonsOwnMicrosoftAccount(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	session, err := f.Session(ctx, f.signIn(t, alice))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.LinkPush(ctx, session.UserID, "oid-mallory", "rt-0", false); !errors.Is(err, ErrOtherAccount) {
		t.Fatalf("linking another account: %v", err)
	}
	if _, _, ok, _ := f.PushLinked(ctx, session.UserID); ok {
		t.Fatal("a refused link was kept")
	}
	if err := f.LinkPush(ctx, session.UserID, alice.Subject, "rt-0", false); err != nil {
		t.Fatal(err)
	}
	if at, _, ok, err := f.PushLinked(ctx, session.UserID); !ok || err != nil || at.IsZero() {
		t.Errorf("PushLinked = %v, %v, %v", at, ok, err)
	}
	var sealed []byte
	if err := f.pool.QueryRow(ctx, "SELECT refresh_token FROM ado_push_links").Scan(&sealed); err != nil || string(sealed) == "rt-0" {
		t.Errorf("the refresh token is stored as %q, %v; want it sealed", sealed, err)
	}
	// A merge moves the link to another user; the token still opens.
	other, err := f.Session(ctx, f.signIn(t, bob))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE ado_push_links SET user_id = $1", other.UserID); err != nil {
		t.Fatal(err)
	}
	if got, err := f.PushToken(ctx, &pushApp{}, other.UserID); err != nil || got != "push-1" {
		t.Errorf("PushToken after a merge = %q, %v", got, err)
	}
}

func TestPushTokensAreReusedRotatedAndForgottenWhenMicrosoftRefuses(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	session, err := f.Session(ctx, f.signIn(t, alice))
	if err != nil {
		t.Fatal(err)
	}
	app := &pushApp{}
	if _, err := f.PushToken(ctx, app, session.UserID); !errors.Is(err, ErrNoToken) {
		t.Fatalf("PushToken before linking: %v", err)
	}
	if err := f.LinkPush(ctx, session.UserID, alice.Subject, "rt-0", false); err != nil {
		t.Fatal(err)
	}
	if got, err := f.PushToken(ctx, app, session.UserID); err != nil || got != "push-1" || app.asked != "rt-0" {
		t.Fatalf("PushToken = %q, %v (asked with %q)", got, err, app.asked)
	}
	if got, _ := f.PushToken(ctx, app, session.UserID); got != "push-1" || app.n != 1 {
		t.Errorf("the token was not reused: %q after %d asks", got, app.n)
	}
	// Unlinked on another server, this one stops pushing at once.
	if err := New(f.pool, f.keys, f.timeouts).UnlinkPush(ctx, session.UserID); err != nil {
		t.Fatal(err)
	}
	if got, err := f.PushToken(ctx, app, session.UserID); !errors.Is(err, ErrNoToken) {
		t.Errorf("PushToken after an unlink elsewhere = %q, %v", got, err)
	}
	if err := f.LinkPush(ctx, session.UserID, alice.Subject, "rt-1", false); err != nil {
		t.Fatal(err)
	}
	// Once the token is due, the rotated refresh token is the one used.
	f.now = f.now.Add(2 * time.Hour)
	f.Service.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if got, err := f.PushToken(ctx, app, session.UserID); err != nil || got != "push-2" || app.asked != "rt-1" {
		t.Fatalf("PushToken when due = %q, %v (asked with %q)", got, err, app.asked)
	}
	// Microsoft refusing (consent withdrawn) forgets the link.
	app.revoked = true
	f.Service.now = func() time.Time { return time.Now().Add(4 * time.Hour) }
	if _, err := f.PushToken(ctx, app, session.UserID); !errors.Is(err, ErrNoToken) {
		t.Fatalf("PushToken after a refusal: %v", err)
	}
	if f.count(t, "ado_push_links") != 0 {
		t.Error("the refused link was kept")
	}
	if err := f.UnlinkPush(ctx, session.UserID); !errors.Is(err, ErrNotLinked) {
		t.Errorf("UnlinkPush with nothing linked: %v", err)
	}
}

func TestManageTokensNeedALinkThatCarriesManage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	session, err := f.Session(ctx, f.signIn(t, alice))
	if err != nil {
		t.Fatal(err)
	}
	app := &pushApp{}
	if err := f.LinkPush(ctx, session.UserID, alice.Subject, "rt-0", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ManageToken(ctx, app, session.UserID); !errors.Is(err, ErrNoToken) || app.n != 0 {
		t.Errorf("ManageToken on a push-only link: %v after %d asks", err, app.n)
	}
	if err := f.LinkPush(ctx, session.UserID, alice.Subject, "rt-0", true); err != nil {
		t.Fatal(err)
	}
	if got, err := f.ManageToken(ctx, app, session.UserID); err != nil || got != "push-1" {
		t.Errorf("ManageToken = %q, %v", got, err)
	}
}

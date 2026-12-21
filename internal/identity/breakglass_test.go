package identity

import (
	"context"
	"encoding/base32"
	"errors"
	"testing"
	"time"
)

// RFC 6238 Appendix B, SHA-1: the last six digits of each eight-digit value.
func TestTOTPMatchesTheRFCVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	for _, c := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"}, {1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"}} {
		if got := totp(secret, c.unix/30); got != c.want {
			t.Errorf("totp at %d = %s, want %s", c.unix, got, c.want)
		}
	}
}

// glass sets the account up and returns its TOTP secret.
func (f *fixture) glass(t *testing.T) []byte {
	t.Helper()
	encoded, err := f.SetUpBreakGlass(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if err != nil {
		t.Fatalf("secret %q is not base32: %v", encoded, err)
	}
	return secret
}

func (f *fixture) code(secret []byte) string { return totp(secret, f.now.Unix()/30) }

func TestBreakGlassIsOffUntilEnabled(t *testing.T) {
	f := newFixture(t)
	secret := f.glass(t)
	if _, err := f.SignInBreakGlass(context.Background(), "anything", f.code(secret), laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("sign-in before enable: %v, want ErrBreakGlassRefused", err)
	}
}

func TestBreakGlassSignsInOnceWithThePasswordAndACode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	secret := f.glass(t)
	password, until, err := f.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if !until.Equal(f.now.Add(time.Hour)) {
		t.Errorf("until = %v, want an hour from now", until)
	}
	wrong := "000000"
	if f.code(secret) == wrong {
		wrong = "111111"
	}
	if _, err := f.SignInBreakGlass(ctx, password, wrong, laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("wrong code: %v, want ErrBreakGlassRefused", err)
	}
	if _, err := f.SignInBreakGlass(ctx, password+"x", f.code(secret), laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("wrong password: %v, want ErrBreakGlassRefused", err)
	}
	token, err := f.SignInBreakGlass(ctx, password, f.code(secret), laptop)
	if err != nil {
		t.Fatal(err)
	}
	s, err := f.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if s.AuthProvider != BreakGlass || !s.Admin() {
		t.Errorf("session provider %q, admin %v; want breakglass and admin", s.AuthProvider, s.Admin())
	}
	if _, err := f.SignInBreakGlass(ctx, password, f.code(secret), laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("second use of the password: %v, want ErrBreakGlassRefused", err)
	}

	// A new password still needs a new code: the step was used.
	again, _, err := f.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.SignInBreakGlass(ctx, again, f.code(secret), laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("reused code: %v, want ErrBreakGlassRefused", err)
	}
	f.now = f.now.Add(30 * time.Second)
	if _, err := f.SignInBreakGlass(ctx, again, f.code(secret), laptop); err != nil {
		t.Fatalf("next step's code: %v", err)
	}
}

func TestABreakGlassSessionEndsWithItsWindowAndAlwaysCountsAsFresh(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	secret := f.glass(t)
	password, _, err := f.EnableBreakGlass(ctx, 20*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.SignInBreakGlass(ctx, password, f.code(secret), laptop)
	if err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(15 * time.Minute)
	if _, err := f.Session(ctx, token); err != nil { // touches it, so idle does not end it
		t.Fatal(err)
	}
	f.now = f.now.Add(4 * time.Minute)
	s, err := f.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if !s.AuthenticatedAt.Equal(f.now) {
		t.Errorf("authenticated at %v, want now (%v): it cannot step up", s.AuthenticatedAt, f.now)
	}
	f.now = f.now.Add(2 * time.Minute)
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("after the window: %v, want ErrNoSession", err)
	}
}

func TestDisablingBreakGlassEndsItsSessions(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	secret := f.glass(t)
	password, _, err := f.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.SignInBreakGlass(ctx, password, f.code(secret), laptop)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.DisableBreakGlass(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, token); !errors.Is(err, ErrNoSession) {
		t.Fatalf("after disable: %v, want ErrNoSession", err)
	}
}

func TestEnablingBreakGlassNeedsSetUpFirst(t *testing.T) {
	f := newFixture(t)
	if _, _, err := f.EnableBreakGlass(context.Background(), time.Hour); !errors.Is(err, ErrNoBreakGlass) {
		t.Fatalf("enable before set-up: %v, want ErrNoBreakGlass", err)
	}
}

func TestSettingUpAgainGivesANewSecretAndSwitchesItOff(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	old := f.glass(t)
	password, _, err := f.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	fresh := f.glass(t)
	if string(fresh) == string(old) {
		t.Fatal("set-up kept the old secret")
	}
	if _, err := f.SignInBreakGlass(ctx, password, f.code(fresh), laptop); !errors.Is(err, ErrBreakGlassRefused) {
		t.Fatalf("old password after set-up: %v, want ErrBreakGlassRefused", err)
	}
}

// An account suspended before suspending it was refused comes back when an
// operator switches break-glass on.
func TestEnablingBreakGlassReinstatesTheAccount(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	secret := f.glass(t)
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_reason = 'manual', suspended_at = now()
		WHERE id = (SELECT user_id FROM break_glass)`); err != nil {
		t.Fatal(err)
	}
	password, _, err := f.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.SignInBreakGlass(ctx, password, f.code(secret), laptop)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Session(ctx, token); err != nil {
		t.Fatalf("the session: %v", err)
	}
}

package main

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestBreakGlassSetupEnableAndDisable(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}

	if code, _, errs := admin(env, "breakglass", "enable", "--minutes", "30"); code != 1 || !strings.Contains(errs, "breakglass setup") {
		t.Fatalf("enable before setup = %d %q, want 1 naming setup", code, errs)
	}
	code, out, errs := admin(env, "breakglass", "setup")
	if code != 0 {
		t.Fatalf("setup = %d %s", code, errs)
	}
	secret := regexp.MustCompile(`secret=([A-Z2-7]+)`).FindStringSubmatch(out)
	if secret == nil || !strings.Contains(out, "otpauth://totp/Iglu:break-glass") {
		t.Fatalf("setup printed no otpauth URI:\n%s", out)
	}
	if code, _, _ := admin(env, "breakglass", "enable", "--minutes", "500"); code != 2 {
		t.Errorf("enable for 500 minutes = %d, want 2 (at most 240)", code)
	}
	code, out, errs = admin(env, "breakglass", "enable", "--minutes", "30")
	if code != 0 {
		t.Fatalf("enable = %d %s", code, errs)
	}
	password := regexp.MustCompile(`One-time password: ([A-Z2-7]{24})`).FindStringSubmatch(out)
	if password == nil {
		t.Fatalf("enable printed no password:\n%s", out)
	}

	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, _ := keyring.Parse(oldKey)
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	totp, _ := identity.TOTPCode(secret[1], time.Now())
	token, err := people.SignInBreakGlass(ctx, password[1], totp, identity.Client{})
	if err != nil {
		t.Fatalf("sign in with the printed password and secret: %v", err)
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('break_glass.setup', 'break_glass.enable')`).Scan(&events); err != nil || events != 2 {
		t.Errorf("audit events = %d (%v), want setup and enable", events, err)
	}

	if code, _, errs := admin(env, "breakglass", "disable"); code != 0 {
		t.Fatalf("disable = %d %s", code, errs)
	}
	if _, err := people.Session(ctx, token); err == nil {
		t.Error("the session outlived disable")
	}
}

func TestRotateKeysAlsoSealsTheBreakGlassSecret(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	code, out, errs := admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}, "breakglass", "setup")
	if code != 0 {
		t.Fatalf("setup = %d %s", code, errs)
	}
	secret := regexp.MustCompile(`secret=([A-Z2-7]+)`).FindStringSubmatch(out)[1]
	code, out, errs = admin(map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": newKey + "," + oldKey}, "rotate-keys")
	if code != 0 || !strings.Contains(out, "2 stored secrets") {
		t.Fatalf("rotate-keys = %d %q %q, want the token and the TOTP secret", code, out, errs)
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	keys, _ := keyring.Parse(newKey)
	people := identity.New(pool, keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	password, _, err := people.EnableBreakGlass(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	totp, _ := identity.TOTPCode(secret, time.Now())
	if _, err := people.SignInBreakGlass(ctx, password, totp, identity.Client{}); err != nil {
		t.Fatalf("sign in with only the new key: %v", err)
	}
}

// The admins hear that the account is on even when the audit event cannot be
// written.
func TestBreakGlassAlertsAdminsThoughTheAuditWriteFails(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}
	if code, _, errs := admin(env, "breakglass", "setup"); code != 0 {
		t.Fatalf("setup = %d %s", code, errs)
	}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := roles.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		WITH u AS (INSERT INTO users (display_name) VALUES ('Ann') RETURNING id),
		i AS (INSERT INTO identities (provider, subject, user_id, login) SELECT 'microsoft', 'ann', id, 'ann' FROM u)
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', u.id::text, '{"type":"global"}' FROM roles r, u WHERE r.name = 'admin';
		CREATE FUNCTION no_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'audit is down'; END $$;
		CREATE TRIGGER no_audit BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION no_audit();`); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := admin(env, "breakglass", "enable"); code != 1 || !strings.Contains(errs, "audit event was not written") {
		t.Fatalf("enable = %d %q", code, errs)
	}
	var told int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE u.display_name = 'Ann'`).Scan(&told); err != nil || told != 1 {
		t.Errorf("notices to the admin = %d (%v), want 1", told, err)
	}
}

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Extension spec §35.4: the way back works when nobody can sign in as an
// admin, and it is audited and told to every admin.
func TestCompanyProviderIsTheWayBack(t *testing.T) {
	ctx := context.Background()
	url := databaseWithToken(t)
	env := map[string]string{"IGLU_DATABASE_URL": url, "IGLU_ENC_KEYS": oldKey}
	pool, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := roles.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`WITH u AS (INSERT INTO users (display_name) VALUES ('Carol Clark') RETURNING id),
			a AS (INSERT INTO identities (user_id, provider, subject, login) SELECT id, 'microsoft', 'sub-carol', 'carol' FROM u),
			s AS (INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) SELECT '\x01', id, 'microsoft', '', now(), now(), now() + interval '1 hour' FROM u)
			INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT r.id, 'user', u.id::text FROM roles r, u WHERE r.name = 'admin'`,
		`INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"'), ('identity.login_providers', '["oidc"]'), ('identity.link_only_providers', '["microsoft"]')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}

	if code, _, _ := admin(env, "company-provider", "github"); code != 2 {
		t.Errorf("GitHub = %d, want 2", code)
	}
	code, out, errs := admin(env, "company-provider", "microsoft")
	if code != 0 || !strings.Contains(out, "Admin sessions ended: 1.") || !strings.Contains(out, "admin role with it: 1") {
		t.Fatalf("microsoft = %d %q %q", code, out, errs)
	}
	var stored string
	if err := pool.QueryRow(ctx, `SELECT string_agg(key || '=' || value_json::text, ' ' ORDER BY key) FROM settings`).Scan(&stored); err != nil ||
		stored != `identity.company_provider="microsoft" identity.link_only_providers=[] identity.login_providers=["oidc", "microsoft"]` {
		t.Errorf("settings = %s (%v)", stored, err)
	}
	var events, notices, sessions int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM audit_events WHERE action = 'identity.company_change' AND details_json ? 'host'),
		(SELECT count(*) FROM notifications WHERE kind = 'alert.company_sign_in' AND severity = 'critical'), (SELECT count(*) FROM sessions WHERE id_hash = '\x01')`).Scan(&events, &notices, &sessions); err != nil || events != 1 || notices != 1 || sessions != 0 {
		t.Errorf("%d audit events, %d notices, %d sessions (%v), want 1, 1 and none", events, notices, sessions, err)
	}
	if code, out, _ := admin(env, "company-provider", "microsoft"); code != 0 || !strings.Contains(out, "Nothing changed") {
		t.Errorf("a second time = %d %q", code, out)
	}
	if code, _, errs := admin(env, "company-provider", "oidc"); code != 1 || !strings.Contains(errs, "No OpenID Connect provider") {
		t.Errorf("oidc with none set up = %d %q", code, errs)
	}
}

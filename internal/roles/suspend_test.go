package roles

import (
	"context"
	"testing"
)

// standing reads a person's status and why they are suspended ("" when not).
func (f *authFixture) standing(t *testing.T, user string) (status, reason string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), "SELECT status, coalesce(suspended_reason, '') FROM users WHERE id = $1::uuid", user).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	return status, reason
}

func TestSuspendAndReinstateByHand(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, _ := f.admin(t, "carol")
	jane, dave := f.user(t, "jane"), f.user(t, "dave")
	reinstate := func(id string) error { _, err := f.Reinstate(ctx, id); return err }
	for i, who := range []string{jane, dave} {
		exec(t, f.pool, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
			VALUES ($1, $2::uuid, 'microsoft', '', now(), now(), now() + interval '1 hour')`, []byte{byte(i)}, who)
	}

	for range 2 { // a second time changes nothing
		if err := f.Suspend(ctx, carol, jane); err != nil {
			t.Fatalf("Suspend: %v", err)
		}
		if status, reason := f.standing(t, jane); status != "suspended" || reason != "manual" {
			t.Fatalf("jane is %s (%s), want suspended by hand", status, reason)
		}
	}
	// Her sessions end; nobody else's do.
	var left string
	if err := f.pool.QueryRow(ctx, "SELECT string_agg(user_id::text, ',') FROM sessions").Scan(&left); err != nil || left != dave {
		t.Errorf("sessions left belong to %q, %v; want only dave's", left, err)
	}

	for range 2 {
		if still, err := f.Reinstate(ctx, jane); err != nil || still != "" {
			t.Fatalf("Reinstate: %v, %v", still, err)
		}
		if status, reason := f.standing(t, jane); status != "active" || reason != "" {
			t.Fatalf("jane is %s (%s), want active", status, reason)
		}
	}

	// Someone a provider stopped vouching for comes back by signing in, not
	// by hand; suspending them by hand keeps them out when the provider
	// vouches again.
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'provider' WHERE id = $1::uuid", dave)
	wantProblem(t, "reinstating someone a provider refused", reinstate(dave), "conflict", "sign in")
	if status, reason := f.standing(t, dave); status != "suspended" || reason != "provider" {
		t.Errorf("dave is %s (%s), want still suspended by the provider", status, reason)
	}
	if err := f.Suspend(ctx, carol, dave); err != nil {
		t.Fatalf("Suspend after the provider: %v", err)
	}
	if _, reason := f.standing(t, dave); reason != "manual" {
		t.Errorf("dave's reason = %q, want manual", reason)
	}
	// Taking that back leaves the provider's word: while Microsoft refuses
	// the account, neither GitHub nor an SSH key lets them in.
	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE user_id = $1::uuid AND provider = 'microsoft'", dave)
	if still, err := f.Reinstate(ctx, dave); err != nil || still != "provider" {
		t.Errorf("reinstating someone Microsoft refuses = %q, %v; want them told so", still, err)
	}
	if status, reason := f.standing(t, dave); status != "suspended" || reason != "provider" {
		t.Errorf("dave is %s (%s), want suspended by the provider again", status, reason)
	}
	// The same for somebody the SCIM directory says has left (extension spec §36.4).
	exec(t, f.pool, `INSERT INTO settings (key, value_json) VALUES ('identity.scim_enabled', 'true'), ('identity.company_provider', '"oidc"')`)
	exec(t, f.pool, "INSERT INTO identities (provider, subject, user_id, login) VALUES ('oidc', 'https://idp sub-jane', $1::uuid, 'jane')", jane)
	exec(t, f.pool, "INSERT INTO scim_people (subject, user_name, active, created_at, changed_at) VALUES ('https://idp sub-jane', 'jane', false, now(), now())")
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1::uuid", jane)
	if still, err := f.Reinstate(ctx, jane); err != nil || still != "directory" {
		t.Errorf("reinstating someone the directory keeps out = %q, %v; want them told so", still, err)
	}
	wantProblem(t, "reinstating someone the directory suspended", reinstate(jane), "conflict", "SCIM")
	// A provider that the firm has left refuses nobody: no sign-in there could lift it.
	exec(t, f.pool, `INSERT INTO settings (key, value_json) VALUES ('identity.oidc_issuer', '"https://idp"')`)
	exec(t, f.pool, "INSERT INTO identities (provider, subject, user_id, login, status) VALUES ('oidc', 'https://idp sub-dave', $1::uuid, 'dave', 'disabled')", dave)
	for issuer, want := range map[string]string{`"https://idp"`: "provider", `"https://new"`: ""} {
		exec(t, f.pool, "UPDATE settings SET value_json = $1::jsonb WHERE key = 'identity.oidc_issuer'", issuer)
		exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1::uuid", dave)
		if still, err := f.Reinstate(ctx, dave); err != nil || still != want {
			t.Errorf("reinstating someone refused at https://idp, with %s set = %q, %v; want %q", issuer, still, err, want)
		}
	}
	exec(t, f.pool, `DELETE FROM settings WHERE key IN ('identity.scim_enabled', 'identity.company_provider')`)

	const nobody = "7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"
	wantProblem(t, "suspending yourself", f.Suspend(ctx, carol, carol), "conflict", "yourself")
	if status, _ := f.standing(t, carol); status != "active" {
		t.Errorf("carol is %s after suspending herself", status)
	}
	for _, id := range []string{nobody, "jane"} {
		wantProblem(t, "suspending "+id, f.Suspend(ctx, carol, id), "not_found", "no such person")
		wantProblem(t, "reinstating "+id, reinstate(id), "not_found", "no such person")
	}
}

func TestSuspendKeepsTheMinimumNumberOfAdmins(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, _ := f.admin(t, "carol")
	lucy, _ := f.admin(t, "lucy")
	dave, _ := f.admin(t, "dave")
	jane := f.user(t, "jane")

	// Three admins, two needed.
	if err := f.Suspend(ctx, carol, dave); err != nil {
		t.Fatalf("the third of three admins: %v", err)
	}
	wantProblem(t, "the second of two admins", f.Suspend(ctx, carol, lucy), "min_admins", "at least 2 people")
	if status, _ := f.standing(t, lucy); status != "active" {
		t.Errorf("lucy is %s after the refusal", status)
	}
	// Someone who is not an admin can always be suspended.
	if err := f.Suspend(ctx, carol, jane); err != nil {
		t.Errorf("someone with no role: %v", err)
	}
	f.MinAdmins = func() int { return 1 }
	if err := f.Suspend(ctx, carol, lucy); err != nil {
		t.Errorf("the second of two when one is needed: %v", err)
	}
}

func TestResourceOfIsThePersonsCostCentre(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	jane := f.user(t, "jane")
	exec(t, f.pool, "UPDATE users SET cost_centre = 'CC-100' WHERE id = $1::uuid", jane)
	if got, err := f.ResourceOf(ctx, jane); err != nil || got.CostCentre != "CC-100" {
		t.Errorf("ResourceOf(jane) = %+v, %v", got, err)
	}
	// Nobody is no part of the organisation, so only a role for all of it covers them.
	for _, id := range []string{"7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11", "x"} {
		if got, err := f.ResourceOf(ctx, id); err != nil || got.CostCentre != "" {
			t.Errorf("ResourceOf(%s) = %+v, %v", id, got, err)
		}
	}
}

// Suspending the emergency account would switch off the way in for when the
// sign-in provider is down.
func TestTheBreakGlassAccountCannotBeSuspended(t *testing.T) {
	f := newAuthFixture(t)
	carol, _ := f.admin(t, "carol")
	glass := f.user(t, "glass")
	exec(t, f.pool, `INSERT INTO break_glass (user_id, totp_secret_enc) VALUES ($1::uuid, '\x00')`, glass)
	wantProblem(t, "suspending break-glass", f.Suspend(context.Background(), carol, glass), "conflict", "emergency")
	if status, _ := f.standing(t, glass); status != "active" {
		t.Errorf("break-glass is %s", status)
	}
}

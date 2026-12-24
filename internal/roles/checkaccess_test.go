package roles

import (
	"context"
	"testing"
)

func TestCheckAccessExplainsAnAllowAndADeny(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, jane, dave := f.user(t, "carol", groupOne), f.user(t, "jane"), f.user(t, "dave")
	inside, outside := f.user(t, "inside"), f.user(t, "outside")
	exec(t, f.pool, "UPDATE users SET cost_centre = 'CC-100' WHERE id = $1::uuid", inside)
	exec(t, f.pool, "UPDATE users SET cost_centre = 'CC-200' WHERE id = $1::uuid", outside)
	f.assign(t, "admin", PrincipalEntraGroup, groupOne, everywhere)
	f.assign(t, "helpdesk", PrincipalUser, jane, cc100)
	quants := f.group(t, "Quant Research")
	sam, member := f.user(t, "sam"), f.user(t, "member")
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", quants, member)
	f.assign(t, "helpdesk", PrincipalUser, sam, `{"type":"groups","group_ids":["`+quants+`"]}`)
	// Hugo has only a GitHub account, and a role that can never count.
	var hugo string
	if err := f.pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('hugo') RETURNING id::text").Scan(&hugo); err != nil {
		t.Fatal(err)
	}
	f.account(t, hugo, "github", "4242")
	f.assign(t, "admin", PrincipalUser, hugo, everywhere)

	gone := f.user(t, "gone")
	f.assign(t, "admin", PrincipalUser, gone, everywhere)
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1::uuid", gone)

	for _, c := range []struct {
		name, user, target string
		allowed            bool
		why                string
	}{
		{"an admin through a group", carol, "", true,
			`Allowed: users.suspend via role "admin" (inherits "helpdesk"), assigned to Entra group ` + groupOne + `, scope global.`},
		{"an admin, for a particular person", carol, outside, true,
			`Allowed: users.suspend via role "admin" (inherits "helpdesk"), assigned to Entra group ` + groupOne + `, scope global.`},
		{"no role", dave, "", false, "Denied: no role assigned to this person gives users.suspend."},
		{"a scoped role, for someone inside it", jane, inside, true,
			`Allowed: users.suspend via role "helpdesk", assigned directly, scope cost centres CC-100.`},
		{"a scoped role, for someone outside it", jane, outside, false,
			"Denied: users.suspend is held only for cost centres CC-100, and this is outside them."},
		{"a scoped role, for the whole organisation", jane, "", false,
			"Denied: users.suspend is held only for cost centres CC-100, and this is outside them."},
		{"a role for a group, for a member of it", sam, member, true,
			`Allowed: users.suspend via role "helpdesk", assigned directly, scope 1 group.`},
		{"a role for a group, for someone outside it", sam, outside, false,
			"Denied: users.suspend is held only for 1 group, and this is outside them."},
		{"suspended", gone, "", false, "Denied: this person is suspended and cannot sign in."},
		{"no Microsoft account", hugo, "", false, "Denied: admin permissions count only in a session signed in with a company account."},
	} {
		got, err := f.CheckAccess(ctx, c.user, "users.suspend", c.target)
		if err != nil || got.Allowed != c.allowed || got.Why != c.why {
			t.Errorf("%s: CheckAccess = %+v, %v\nwant %v %q", c.name, got, err, c.allowed, c.why)
		}
	}

	const nobody = "7b0c7a52-93f4-4d53-8b0c-4e2f6d1a9c11"
	for _, c := range []struct{ name, user, permission, target, code string }{
		{"a permission that does not exist", carol, "users.fly", "", "invalid"},
		{"nobody", nobody, "users.suspend", "", "not_found"},
		{"not an id", "carol", "users.suspend", "", "not_found"},
		{"for nobody", carol, "users.suspend", nobody, "not_found"},
		{"for something that is not an id", carol, "users.suspend", "x", "not_found"},
	} {
		if _, err := f.CheckAccess(ctx, c.user, Permission(c.permission), c.target); problemCode(err) != c.code {
			t.Errorf("%s: CheckAccess error = %v, want %s", c.name, err, c.code)
		}
	}
}

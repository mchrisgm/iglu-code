package roles

import (
	"context"
	"slices"
	"testing"
)

func TestImpactSaysWhoAChangeReachesAndWhatItGivesAndTakes(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	admin := f.holder(t, "admin")
	viewer := f.roleID(t, "viewer")
	base, err := f.Create(ctx, admin, Draft{Name: "base", Permissions: []Permission{"groups.members.manage"}, Parents: []string{viewer}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Create(ctx, admin, Draft{Name: "top", Parents: []string{base.ID}}); err != nil {
		t.Fatal(err)
	}
	jane, bob, dave, erin := f.user(t, "jane", groupOne), f.user(t, "bob"), f.user(t, "dave"), f.user(t, "erin")
	f.user(t, "kim", groupOne)
	f.user(t, "nobody")
	f.assign(t, "base", PrincipalUser, jane, everywhere)
	f.assign(t, "base", PrincipalEntraGroup, groupOne, everywhere) // Jane again, and Kim
	f.assign(t, "top", PrincipalUser, bob, cc100)                  // through a role that inherits it, for part of the firm
	f.assign(t, "base", PrincipalUser, dave, everywhere)
	f.assign(t, "base", PrincipalUser, erin, everywhere)
	f.assign(t, "helpdesk", PrincipalUser, dave, everywhere) // another role does not count
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = '2026-01-01' WHERE principal_id = $1::text AND role_id = $2", dave, base.ID)
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1", erin)

	// users.read comes from viewer already, so adding it gives nothing new.
	got, err := f.Impact(ctx, base.ID, []Permission{"access_requests.decide", "users.read"}, []string{viewer})
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if got.People != 3 || !slices.Equal(got.Gained, []Permission{"access_requests.decide"}) || !slices.Equal(got.Lost, []Permission{"groups.members.manage"}) {
		t.Errorf("Impact = %+v, want 3 people, + access_requests.decide, - groups.members.manage", got)
	}

	got, err = f.Impact(ctx, base.ID, []Permission{"groups.members.manage"}, nil)
	if err != nil {
		t.Fatalf("Impact: %v", err)
	}
	if got.People != 3 || len(got.Gained) != 0 || len(got.Lost) != 7 || !slices.IsSorted(got.Lost) || !slices.Contains(got.Lost, "roles.read") {
		t.Errorf("without its parent, Impact = %+v, want viewer's 7 permissions lost", got)
	}

	// People whose account is off the admin account rule cannot use the role.
	f.AccountRule = rule(`^oid-(jane|bob)$`)
	if got, err = f.Impact(ctx, base.ID, nil, nil); err != nil || got.People != 2 {
		t.Errorf("with an account rule that leaves Kim out, Impact = %+v, %v, want 2 people", got, err)
	}
	f.AccountRule = nil

	// Asking changes nothing.
	if now, err := f.Roles(ctx); err != nil || now[slices.IndexFunc(now, func(l Listed) bool { return l.ID == base.ID })].Role.Version != 1 {
		t.Errorf("the role changed, or: %v", err)
	}
}

func TestImpactRefusesWhatSavingWouldRefuse(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	admin := f.holder(t, "admin")
	base, err := f.Create(ctx, admin, Draft{Name: "base"})
	if err != nil {
		t.Fatal(err)
	}
	top, err := f.Create(ctx, admin, Draft{Name: "top", Parents: []string{base.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		why, id     string
		permissions []Permission
		parents     []string
		code, says  string
	}{
		{"a built-in role", f.roleID(t, "viewer"), nil, nil, "builtin", "Built-in"},
		{"a role that does not exist", "00000000-0000-4000-8000-000000000000", nil, nil, "not_found", "no role"},
		{"a permission that does not exist", base.ID, []Permission{"igloos.fly"}, nil, "invalid", "igloos.fly"},
		{"a parent that does not exist", base.ID, nil, []string{"00000000-0000-4000-8000-000000000000"}, "invalid", "a role that exists"},
		{"a cycle", base.ID, nil, []string{top.ID}, "invalid", "cycle"},
	} {
		_, err := f.Impact(ctx, tc.id, tc.permissions, tc.parents)
		wantProblem(t, tc.why, err, tc.code, tc.says)
	}
}

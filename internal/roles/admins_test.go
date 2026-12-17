package roles

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestTheAdminDirectoryListsEveryoneWhoHoldsARoleAndHow(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol := f.user(t, "carol", groupOne)
	dave := f.user(t, "dave")
	maya := f.user(t, "maya")
	nobody := f.user(t, "nobody")
	// A role that gives nothing makes nobody an admin.
	exec(t, f.pool, "INSERT INTO roles (name) VALUES ('empty')")
	f.assign(t, "empty", PrincipalUser, nobody, everywhere)
	f.account(t, carol, "github", "4242")
	f.account(t, maya, "github", "4343")
	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE subject = '4343'")
	viaGroup := f.assign(t, "admin", PrincipalEntraGroup, groupOne, everywhere)
	direct := f.assign(t, "helpdesk", PrincipalUser, carol, cc100)
	ends := noon.Add(48 * time.Hour)
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = $2 WHERE id = $1::uuid", direct, ends)
	over := f.assign(t, "viewer", PrincipalUser, dave, everywhere)
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = $2 WHERE id = $1::uuid", over, noon.Add(-time.Hour))
	onCall := f.eligible(t, "security", PrincipalUser, maya, everywhere, 2)

	list := func() []Admin {
		t.Helper()
		got, err := f.Admins(ctx)
		if err != nil {
			t.Fatalf("Admins: %v", err)
		}
		return got
	}
	got := list()
	// By name. Dave's only role has ended and "nobody" holds only the empty one, so neither is listed.
	if len(got) != 2 || got[0].UserID != carol || got[0].Name != "carol" || got[0].Login != "oid-carol" || got[1].UserID != maya {
		t.Fatalf("Admins = %+v, want carol then maya", got)
	}
	// The accounts they can sign in with; a disabled one is not among them.
	if !slices.Equal(got[0].Providers, []string{"github", "microsoft"}) || !slices.Equal(got[1].Providers, []string{"microsoft"}) {
		t.Errorf("providers = %q and %q", got[0].Providers, got[1].Providers)
	}
	if len(got[0].Roles) != 2 {
		t.Fatalf("carol's roles = %+v, want two", got[0].Roles)
	}
	if r := got[0].Roles[0]; r.AssignmentID != viaGroup || r.RoleName != "admin" || r.RoleID != f.roleID(t, "admin") ||
		r.PrincipalType != PrincipalEntraGroup || r.PrincipalID != groupOne || r.Scope.Type != ScopeGlobal ||
		r.ExpiresAt != nil || r.Eligible || !r.InEffect || !slices.Contains(r.Inherits, "helpdesk") || slices.Contains(r.Inherits, "admin") || !slices.IsSorted(r.Inherits) {
		t.Errorf("admin through the group = %+v", r)
	}
	if r := got[0].Roles[1]; r.AssignmentID != direct || r.RoleName != "helpdesk" || r.PrincipalType != PrincipalUser || r.PrincipalID != carol ||
		r.Scope.Type != ScopeCostCentres || !slices.Equal(r.Scope.Values, []string{"CC-100"}) || r.ExpiresAt == nil || !r.ExpiresAt.Equal(ends) {
		t.Errorf("helpdesk given directly = %+v", r)
	}
	if r := got[1].Roles[0]; len(got[1].Roles) != 1 || r.AssignmentID != onCall || !r.Eligible || r.ActiveUntil != nil {
		t.Errorf("maya's eligible role = %+v", got[1].Roles)
	}

	// Activated, it says until when.
	if _, err := f.Activate(ctx, maya, true, onCall, "On call", 0); err != nil {
		t.Fatal(err)
	}
	if r := list()[1].Roles[0]; r.ActiveUntil == nil || !r.ActiveUntil.Equal(noon.Add(2*time.Hour)) {
		t.Errorf("after activation = %+v", r)
	}

	// Someone suspended, or whose Microsoft account is disabled, cannot use a role and is not listed.
	exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1::uuid", maya)
	if got := list(); len(got) != 1 || got[0].UserID != carol {
		t.Errorf("with maya suspended = %+v", got)
	}

	// The admin account rule switches stored roles off; they are listed as not in effect.
	f.AccountRule = func() (string, error) { return "^adm-", nil }
	for _, r := range list()[0].Roles {
		if r.InEffect {
			t.Errorf("outside the admin account rule, %s is in effect", r.RoleName)
		}
	}
}

func TestTheAdminDirectoryNamesTheEmergencyList(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	f := &authFixture{Service: New(pool, "OID-Dave"), pool: pool} // sign-in names ignore letter case
	f.now = func() time.Time { return noon }
	f.AccountRule = func() (string, error) { return "^adm-", nil }
	dave := f.user(t, "dave")
	f.user(t, "erin")

	got, err := f.Admins(context.Background())
	if err != nil || len(got) != 1 || got[0].UserID != dave || len(got[0].Roles) != 1 {
		t.Fatalf("Admins = %+v, %v; want dave alone", got, err)
	}
	// The rule does not apply to the emergency list (D-043).
	if !slices.Equal(got[0].Providers, []string{"microsoft"}) {
		t.Errorf("providers = %q", got[0].Providers)
	}
	if r := got[0].Roles[0]; r.RoleName != "admin" || r.PrincipalType != PrincipalBootstrap || r.AssignmentID != "" || r.Scope.Type != ScopeGlobal || !r.InEffect {
		t.Errorf("from the emergency list = %+v", r)
	}
}

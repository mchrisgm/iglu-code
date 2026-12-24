package roles

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

const (
	admins   = "aaaaaaaa-0000-4000-8000-0000000000a1"
	helpers  = "aaaaaaaa-0000-4000-8000-0000000000a2"
	auditors = "aaaaaaaa-0000-4000-8000-0000000000a3"
)

func TestParseRoleMap(t *testing.T) {
	got, err := ParseRoleMap(" admin = " + strings.ToUpper(admins) + ", helpdesk=" + helpers + ",admin=" + admins + ",helpdesk=" + admins + ", auditor=oidc:Iglu Auditors,auditor=oidc:" + admins)
	want := []RoleMapEntry{{"admin", PrincipalEntraGroup, admins}, {"helpdesk", PrincipalEntraGroup, helpers}, {"helpdesk", PrincipalEntraGroup, admins},
		{"auditor", PrincipalOIDCGroup, "Iglu Auditors"}, {"auditor", PrincipalOIDCGroup, admins}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseRoleMap = %+v, %v\nwant %+v", got, err, want)
	}
	if got, err := ParseRoleMap("  "); err != nil || len(got) != 0 {
		t.Errorf("an empty value = %+v, %v; want nothing", got, err)
	}
	for value, want := range map[string]string{
		"admin":                           `"admin" is not role=group`,
		"owner=" + admins:                 `"owner" is not a built-in role`,
		"admin=SG-Iglu-Admins":            `"SG-Iglu-Admins" is not an Entra group's object ID`,
		"admin=oidc:":                     `"oidc:" is not an Entra group's object ID`,
		"admin=" + admins + ",=" + admins: `"" is not a built-in role`,
	} {
		if _, err := ParseRoleMap(value); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseRoleMap(%q) = %v, want an error with %s", value, err, want)
		}
	}
}

func importMap(t *testing.T, f *authFixture, value string) (differs bool) {
	t.Helper()
	entries, err := ParseRoleMap(value)
	if err != nil {
		t.Fatal(err)
	}
	differs, err = ImportRoleMap(context.Background(), f.pool, entries)
	if err != nil {
		t.Fatalf("ImportRoleMap: %v", err)
	}
	return differs
}

func (f *authFixture) assignments(t *testing.T) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM role_assignments").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheRoleMapIsImportedAtTheFirstStart(t *testing.T) {
	f := newAuthFixture(t)
	roleMap := "admin=" + admins + ",helpdesk=" + helpers
	if importMap(t, f, roleMap) {
		t.Error("the first import says the map differs from the database")
	}
	carol := f.user(t, "carol", admins)
	d := f.effective(t, carol, true).Authorize("settings.manage", Resource{})
	if want := `Allowed: settings.manage via role "admin", assigned to Entra group ` + admins + `, scope global.`; d.Why != want {
		t.Errorf("a member of the mapped group: %q, want %q", d.Why, want)
	}
	var reason string
	if err := f.pool.QueryRow(context.Background(), "SELECT DISTINCT reason FROM role_assignments").Scan(&reason); err != nil || !strings.Contains(reason, "ROLE_MAP") {
		t.Errorf("the assignments' reason is %q (%v), want it to name ROLE_MAP", reason, err)
	}

	// The next start has the same map and changes nothing.
	if importMap(t, f, roleMap) || f.assignments(t) != 2 {
		t.Errorf("a second start: %d assignments, want the same 2 and no difference", f.assignments(t))
	}
}

func TestTheRoleMapNeverOverwritesLaterChanges(t *testing.T) {
	f := newAuthFixture(t)
	importMap(t, f, "admin="+admins+",helpdesk="+helpers)

	// An admin took the helpdesk group's role away in the dashboard.
	exec(t, f.pool, "DELETE FROM role_assignments WHERE principal_id = $1", helpers)
	if !importMap(t, f, "admin="+admins+",helpdesk="+helpers) {
		t.Error("the map has an assignment the database lacks, but no difference was reported")
	}
	if f.assignments(t) != 1 {
		t.Errorf("%d assignments, want the removed one to stay removed", f.assignments(t))
	}

	// Someone edits .env later.
	if !importMap(t, f, "admin="+admins+",auditor="+auditors) || f.assignments(t) != 1 {
		t.Errorf("a changed map: %d assignments, want 1 and a difference", f.assignments(t))
	}
	if importMap(t, f, "admin="+admins) {
		t.Error("the map matches the database again, but a difference was reported")
	}
	// Assignments ROLE_MAP cannot express are not differences.
	f.assign(t, "finance", "user", f.user(t, "ivan"), everywhere)
	f.assign(t, "helpdesk", "entra_group", helpers, `{"type":"cost_centres","values":["CC-100"]}`)
	if importMap(t, f, "admin="+admins) {
		t.Error("a user assignment and a scoped one count as differences")
	}
	// With the variable removed there is nothing to compare.
	if importMap(t, f, "") {
		t.Error("an empty map differs")
	}
}

func TestAMapSetAfterTheFirstStartIsStillImportedOnce(t *testing.T) {
	f := newAuthFixture(t)
	importMap(t, f, "")
	importMap(t, f, "auditor="+auditors)
	if f.assignments(t) != 1 {
		t.Fatalf("%d assignments, want the map imported at the first start that had one", f.assignments(t))
	}
}

func TestTheServiceSaysWhenTheRoleMapNoLongerMatches(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	entries, err := ParseRoleMap("admin=" + admins + ",helpdesk=" + helpers)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportRoleMap(ctx, f.pool, entries); err != nil {
		t.Fatal(err)
	}
	differs := func() bool {
		t.Helper()
		d, err := f.RoleMapDiffers(ctx)
		if err != nil {
			t.Fatalf("RoleMapDiffers: %v", err)
		}
		return d
	}
	// A server started without ROLE_MAP has nothing to compare.
	exec(t, f.pool, "DELETE FROM role_assignments WHERE principal_id = $1", helpers)
	if differs() {
		t.Error("no ROLE_MAP, but a difference was reported")
	}
	f.RoleMap = entries
	if !differs() {
		t.Error("an assignment from ROLE_MAP was removed, but no difference was reported")
	}
	// Giving it back in the dashboard clears it without a restart.
	f.assign(t, "helpdesk", "entra_group", helpers, everywhere)
	if differs() {
		t.Error("the assignments match ROLE_MAP again, but a difference was reported")
	}
	f.assign(t, "finance", "entra_group", auditors, everywhere)
	if !differs() {
		t.Error("a group holds a role ROLE_MAP does not name, but no difference was reported")
	}
}

func TestGiveEligibleOnceSeedsAnEligibleRoleForAGroupOneTime(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	maya := f.user(t, "maya", groupOne)
	for range 2 { // a second start changes nothing
		if err := GiveEligibleOnce(ctx, f.pool, "demo", "security", groupOne); err != nil {
			t.Fatalf("GiveEligibleOnce: %v", err)
		}
	}
	list, err := f.Eligible(ctx, maya, true)
	if err != nil || len(list) != 1 || list[0].RoleName != "security" || list[0].MaxHours != 4 || list[0].Scope.Type != ScopeGlobal {
		t.Fatalf("Eligible = %+v, %v; want the security role once", list, err)
	}
	if f.effective(t, maya, true).Authorize("users.suspend", Resource{}).Allowed {
		t.Error("the seeded role counts before it is activated")
	}
	// It is not something ROLE_MAP could have said, so the banner stays away.
	if differs := importMap(t, f, "viewer="+groupOne); differs {
		t.Error("an eligible assignment made ROLE_MAP differ")
	}
	// An admin who removed it does not get it back at the next start.
	exec(t, f.pool, "DELETE FROM role_assignments WHERE eligible")
	if err := GiveEligibleOnce(ctx, f.pool, "demo", "security", groupOne); err != nil || f.assignments(t) != 1 {
		t.Errorf("after removal: %v, %d assignments, want only the one from ROLE_MAP", err, f.assignments(t))
	}
	if err := GiveEligibleOnce(ctx, f.pool, "other", "no_such_role", groupOne); err == nil {
		t.Error("an unknown role was accepted")
	}
}

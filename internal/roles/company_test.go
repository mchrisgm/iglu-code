package roles

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// companyIsOIDC makes the firm's OpenID Connect provider the company sign-in.
func (f *authFixture) companyIsOIDC(t *testing.T) {
	t.Helper()
	exec(t, f.pool, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"')`)
}

func TestRolesFollowTheCompanySignIn(t *testing.T) {
	const entra, okta = "aaaaaaaa-0000-4000-8000-000000000001", "Iglu Admins"
	for name, want := range map[string]struct {
		give func(f *authFixture, t *testing.T, person string)
		// Whether the role counts while Microsoft, and OIDC, is the company sign-in.
		microsoft, oidc bool
	}{
		"given to the person": {func(f *authFixture, t *testing.T, p string) { f.assign(t, "helpdesk", "user", p, everywhere) }, true, true},
		"given to an Entra group": {func(f *authFixture, t *testing.T, _ string) {
			f.assign(t, "helpdesk", "entra_group", entra, everywhere)
		}, true, false},
		"given to an OIDC group": {func(f *authFixture, t *testing.T, _ string) { f.assign(t, "helpdesk", "oidc_group", okta, everywhere) }, false, true},
		"given to a group linked to an Entra group": {func(f *authFixture, t *testing.T, _ string) {
			g := f.group(t, "Desk")
			exec(t, f.pool, "INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'microsoft', $2)", g, entra)
			f.assign(t, "helpdesk", "iglu_group", g, everywhere)
		}, true, false},
		"given to a group linked to an OIDC group": {func(f *authFixture, t *testing.T, _ string) {
			g := f.group(t, "Desk")
			exec(t, f.pool, "INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'oidc', $2)", g, okta)
			f.assign(t, "helpdesk", "iglu_group", g, everywhere)
		}, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			ctx := context.Background()
			jane := f.user(t, "jane", entra)
			f.account(t, jane, "oidc", "sub-jane", okta)
			want.give(f, t, jane)
			check := func(company string, want bool) {
				t.Helper()
				if got := f.effective(t, jane, true).Authorize("users.suspend", Resource{}); got.Allowed != want {
					t.Errorf("with %s: allowed = %v, want %v (%s)", company, got.Allowed, want, got.Why)
				}
				admins, err := f.Admins(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if len(admins) == 1 != want {
					t.Errorf("with %s: %d people in the admin directory", company, len(admins))
				}
				if want && admins[0].Login != map[string]string{"microsoft": "oid-jane", "oidc": "sub-jane"}[company] {
					t.Errorf("with %s: the admin directory names %q", company, admins[0].Login)
				}
				holders, err := f.Holders(ctx, "users.suspend")
				if err != nil {
					t.Fatal(err)
				}
				if slices.Contains(holders, jane) != want {
					t.Errorf("with %s: holders = %v", company, holders)
				}
			}
			check("microsoft", want.microsoft)
			f.companyIsOIDC(t)
			check("oidc", want.oidc)
		})
	}
}

// Both kinds can be given a role before the switch and after it, and the
// list says which ones count.
func TestARoleForAnOIDCGroupIsGivenByItsExactName(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	f.account(t, carol, "oidc", "sub-carol", "Desk leads")
	give := func(kind, id string) (Assignment, error) {
		return f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: kind, PrincipalID: id, Scope: Scope{Type: ScopeGlobal}})
	}
	const upper = "AAAAAAAA-0000-4000-8000-000000000001" // an id, in the provider's spelling
	for _, name := range []string{"desk leads", upper, strings.Repeat("é", 256)} {
		if a, err := give(PrincipalOIDCGroup, name); err != nil || a.PrincipalID != name || a.Status != "not_in_use" {
			t.Errorf("to %.20q = %+v, %v; want it kept as written, and not in use yet", name, a, err)
		}
	}
	if a, err := give(PrincipalEntraGroup, upper); err != nil || a.PrincipalID != strings.ToLower(upper) || a.Status != "active" {
		t.Errorf("to an Entra group = %+v, %v", a, err)
	}
	for _, name := range []string{"", strings.Repeat("x", 257), "a\nb"} {
		_, err := give(PrincipalOIDCGroup, name)
		wantProblem(t, "a name no token has", err, "invalid", "256")
	}
	_, err := give(PrincipalOIDCGroup, "Desk leads")
	wantProblem(t, "a group the giver is in", err, "escalation", "themselves")
	f.companyIsOIDC(t)
	all, err := f.Assignments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		want := map[string]string{PrincipalUser: "active", PrincipalOIDCGroup: "active", PrincipalEntraGroup: "not_in_use"}[a.PrincipalType]
		if a.Status != want {
			t.Errorf("with OIDC, %s %.20q is %s, want %s", a.PrincipalType, a.PrincipalID, a.Status, want)
		}
	}
	desk := f.group(t, "Desk")
	f.assign(t, "helpdesk", "iglu_group", desk, everywhere)
	wantProblem(t, "linking a group you hold", f.MayJoin(ctx, carol, held, []string{desk}, Joining{Provider: "oidc", ProviderGroup: "Desk leads"}), "escalation", "themselves")
}

// Someone with a Microsoft account alone, once it is no longer the company
// sign-in, keeps their role on paper and can use it nowhere.
func TestWithoutACompanyAccountNoRoleCounts(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol := f.user(t, "carol")
	f.assign(t, "admin", "user", carol, everywhere)
	f.companyIsOIDC(t)
	if admins, err := f.Admins(ctx); err != nil || len(admins) != 0 {
		t.Errorf("the admin directory = %+v, %v; want nobody", admins, err)
	}
	if ok, err := f.CompanyAccount(ctx, carol); err != nil || ok {
		t.Errorf("CompanyAccount = %v, %v; want false", ok, err)
	}
	if d, err := f.CheckAccess(ctx, carol, "settings.manage", ""); err != nil || d.Allowed {
		t.Errorf("CheckAccess = %+v, %v; want denied", d, err)
	}
	if people, err := f.People(ctx, "carol"); err != nil || len(people) != 0 {
		t.Errorf("People = %+v, %v; want nobody to give a role to", people, err)
	}
}

func TestTheAccountRuleAndTheEmergencyListReadTheCompanySignInName(t *testing.T) {
	pool := newPool(t)
	mustSync(t, pool)
	f := &authFixture{Service: New(pool, " oidc:Sub-Ann", "sub-ben"), pool: pool}
	ann, ben := f.user(t, "ann"), f.user(t, "ben")
	f.account(t, ann, "oidc", "https://sign-in.firm.example Sub-Ann")
	if got := f.effective(t, ann, true); len(got.Grants) != 0 {
		t.Error("an oidc: entry counts while Microsoft is the company sign-in")
	}
	f.companyIsOIDC(t)
	f.account(t, ben, "oidc", "sub-ben")
	if d := f.effective(t, ann, true).Authorize("settings.manage", Resource{}); !d.Allowed {
		t.Errorf("on the emergency list: %s", d.Why)
	}
	if admins, err := f.Admins(t.Context()); err != nil || len(admins) != 1 || admins[0].Name != "ann" {
		t.Errorf("the admin directory = %+v (%v), want Ann", admins, err)
	}
	if got := f.effective(t, ben, true); len(got.Grants) != 0 {
		t.Error("the emergency list matched a sign-in name, which is not what makes an OpenID Connect account")
	}
	f.assign(t, "admin", "user", ben, everywhere)
	f.AccountRule = rule("^" + regexp.QuoteMeta("oid-ben") + "$") // their Microsoft name
	if got := f.effective(t, ben, true); len(got.Grants) != 0 {
		t.Error("the account rule matched the Microsoft sign-in name")
	}
	f.AccountRule = rule("^" + regexp.QuoteMeta("sub-ben") + "$")
	if got := f.effective(t, ben, true); len(got.Grants) == 0 {
		t.Error("the account rule did not match the company sign-in name")
	}
}

package roles

import (
	"context"
	"regexp"
	"slices"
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
	f := &authFixture{Service: New(pool, "sub-ann"), pool: pool}
	f.companyIsOIDC(t)
	ann, ben := f.user(t, "ann"), f.user(t, "ben")
	f.account(t, ann, "oidc", "sub-ann")
	f.account(t, ben, "oidc", "sub-ben")
	if d := f.effective(t, ann, true).Authorize("settings.manage", Resource{}); !d.Allowed {
		t.Errorf("on the emergency list: %s", d.Why)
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

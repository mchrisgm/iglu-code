package roles

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const offRule = "Denied: the roles assigned to this account are inactive: account does not match the admin account rule (ADMIN_UPN_PATTERN)."

func rule(pattern string) func() (string, error) {
	return func() (string, error) { return pattern, nil }
}

func TestTheAdminAccountRuleSwitchesOffRolesOfOtherAccounts(t *testing.T) {
	f := newAuthFixture(t)
	f.AccountRule = rule(`^oid-adm-.*$`)
	carol := f.user(t, "carol", "group-1")
	f.assign(t, "admin", PrincipalUser, carol, `{"type":"global"}`)
	f.assign(t, "auditor", PrincipalEntraGroup, "group-1", `{"type":"global"}`)

	got := f.effective(t, carol, true)
	if len(got.Grants) != 0 {
		t.Errorf("holds %d permissions, want none", len(got.Grants))
	}
	for _, permission := range []Permission{"settings.manage", "audit.read"} {
		if d := got.Authorize(permission, Resource{}); d.Allowed || d.Why != offRule {
			t.Errorf("Authorize(%s) = %v %q\nwant %q", permission, d.Allowed, d.Why, offRule)
		}
	}
}

func TestTheAdminAccountRuleLeavesMatchingAccountsAlone(t *testing.T) {
	for name, pattern := range map[string]string{
		"a match":             `^oid-adm-.*$`,
		"letter case ignored": `^OID-adm-LUCY$`,
		"no rule":             "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.AccountRule = rule(pattern)
			lucy := f.user(t, "ADM-Lucy")
			f.assign(t, "admin", PrincipalUser, lucy, `{"type":"global"}`)
			if d := f.effective(t, lucy, true).Authorize("settings.manage", Resource{}); !d.Allowed {
				t.Errorf("Authorize = %q", d.Why)
			}
		})
	}
}

func TestSomeoneWithNoRolesIsNotToldAboutTheAdminAccountRule(t *testing.T) {
	f := newAuthFixture(t)
	f.AccountRule = rule(`^oid-adm-.*$`)
	dave := f.user(t, "dave")
	d := f.effective(t, dave, true).Authorize("settings.manage", Resource{})
	if want := "Denied: no role assigned to this person gives settings.manage."; d.Why != want {
		t.Errorf("Authorize = %q\nwant %q", d.Why, want)
	}
}

func TestAnAdminAccountRuleThatCannotBeReadMatchesNobody(t *testing.T) {
	for name, read := range map[string]func() (string, error){
		"unreadable": func() (string, error) { return "", errors.New("boom") },
		"not a rule": rule(`(`),
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			f.AccountRule = read
			lucy := f.user(t, "adm-lucy")
			f.assign(t, "admin", PrincipalUser, lucy, `{"type":"global"}`)
			log := logged(t)
			if d := f.effective(t, lucy, true).Authorize("settings.manage", Resource{}); d.Allowed || d.Why != offRule {
				t.Errorf("Authorize = %v %q", d.Allowed, d.Why)
			}
			if !strings.Contains(log.String(), `"level":"ERROR"`) {
				t.Errorf("nothing logged: %s", log)
			}
		})
	}
}

func TestTheEmergencyListWorksWhateverTheAdminAccountRule(t *testing.T) {
	f := newAuthFixture(t)
	f.Service = New(f.pool, "oid-carol")
	f.now = func() time.Time { return noon }
	f.AccountRule = rule(`^oid-adm-.*$`)
	carol := f.user(t, "carol")
	f.assign(t, "auditor", PrincipalUser, carol, `{"type":"global"}`)
	logged(t)

	got := f.effective(t, carol, true)
	if d := got.Authorize("settings.manage", Resource{}); !d.Allowed {
		t.Errorf("the emergency list: %q", d.Why)
	}
	if d := got.Authorize("audit.read", Resource{}); d.Allowed || d.Why != offRule {
		t.Errorf("her stored role: %v %q", d.Allowed, d.Why)
	}
}

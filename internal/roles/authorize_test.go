package roles

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

var noon = time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)

type authFixture struct {
	*Service
	pool *pgxpool.Pool
}

func newAuthFixture(t *testing.T) *authFixture {
	t.Helper()
	pool := newPool(t)
	mustSync(t, pool)
	f := &authFixture{Service: New(pool), pool: pool}
	f.now = func() time.Time { return noon }
	return f
}

// user adds a person with a Microsoft account that holds the given Entra groups.
func (f *authFixture) user(t *testing.T, name string, entraGroups ...string) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), "INSERT INTO users (display_name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.account(t, id, "microsoft", "oid-"+name, entraGroups...)
	return id
}

func (f *authFixture) account(t *testing.T, user, provider, subject string, groups ...string) {
	t.Helper()
	exec(t, f.pool, "INSERT INTO identities (provider, subject, user_id, login) VALUES ($1, $2, $3, $2)", provider, subject, user)
	for _, g := range groups {
		exec(t, f.pool, "INSERT INTO external_groups (provider, subject, group_id, name) VALUES ($1, $2, $3, '')", provider, subject, g)
	}
}

// assign gives a role to a principal; extra is SQL for further columns.
func (f *authFixture) assign(t *testing.T, role, principalType, principal, scope string) string {
	t.Helper()
	var id string
	err := f.pool.QueryRow(context.Background(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT id, $2, $3, $4::jsonb FROM roles WHERE name = $1 RETURNING id::text`, role, principalType, principal, scope).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *authFixture) effective(t *testing.T, user string, microsoft bool) Permissions {
	t.Helper()
	got, err := f.Effective(context.Background(), user, microsoft)
	if err != nil {
		t.Fatalf("Effective: %v", err)
	}
	return got
}

const everywhere = `{"type":"global"}`

func TestADirectAssignmentGivesTheRoleAndWhatItInherits(t *testing.T) {
	f := newAuthFixture(t)
	jane := f.user(t, "jane")
	f.assign(t, "security", "user", jane, everywhere)
	got := f.effective(t, jane, true)

	for permission, want := range map[Permission]string{
		"igloos.quarantine": `Allowed: igloos.quarantine via role "security", assigned directly, scope global.`,
		"users.suspend":     `Allowed: users.suspend via role "security" (inherits "helpdesk"), assigned directly, scope global.`,
		"system.read":       `Allowed: system.read via role "security" (inherits "viewer"), assigned directly, scope global.`,
		"roles.manage":      `Denied: no role assigned to this person gives roles.manage.`,
	} {
		d := got.Authorize(permission, Resource{})
		if d.Why != want || d.Allowed != strings.HasPrefix(want, "Allowed") {
			t.Errorf("Authorize(%s) = %v, %q\nwant %q", permission, d.Allowed, d.Why, want)
		}
	}
	if d := got.Authorize("igloos.everything", Resource{}); d.Allowed {
		t.Errorf("a permission that does not exist was allowed: %q", d.Why)
	}
	if nobody := f.effective(t, f.user(t, "dave"), true); len(nobody.Grants) != 0 {
		t.Errorf("a person with no assignment holds %+v", nobody.Grants)
	}
}

func TestRolesCountOnlyInAMicrosoftSession(t *testing.T) {
	f := newAuthFixture(t)
	carol := f.user(t, "carol")
	f.assign(t, "admin", "user", carol, everywhere)
	got := f.effective(t, carol, false)
	d := got.Authorize("settings.manage", Resource{})
	if d.Allowed || len(got.Grants) != 0 || d.Why != "Denied: admin permissions count only in a session signed in with a company account." {
		t.Errorf("in a GitHub session: %v, %q, %d grants", d.Allowed, d.Why, len(got.Grants))
	}
}

func TestAnEntraGroupAssignmentReachesItsMembers(t *testing.T) {
	f := newAuthFixture(t)
	const group = "aaaaaaaa-0000-4000-8000-000000000001"
	f.assign(t, "helpdesk", "entra_group", group, everywhere)

	member := f.user(t, "jane", group, "aaaaaaaa-0000-4000-8000-000000000002")
	d := f.effective(t, member, true).Authorize("users.suspend", Resource{})
	if want := `Allowed: users.suspend via role "helpdesk", assigned to Entra group ` + group + `, scope global.`; d.Why != want {
		t.Errorf("a member: %q, want %q", d.Why, want)
	}

	outsider := f.user(t, "bob", "aaaaaaaa-0000-4000-8000-000000000002")
	// A GitHub team with the same id as the Entra group gives nothing.
	f.account(t, outsider, "github", "4242", group)
	if got := f.effective(t, outsider, true); len(got.Grants) != 0 {
		t.Errorf("someone outside the Entra group holds %+v", got.Grants)
	}

	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE provider = 'microsoft' AND user_id = $1", member)
	if got := f.effective(t, member, true); len(got.Grants) != 0 {
		t.Errorf("a disabled Microsoft account still gives %+v", got.Grants)
	}
}

func TestAnAssignmentThatDoesNotCountGivesNothing(t *testing.T) {
	for name, change := range map[string]string{
		"expired":               "UPDATE role_assignments SET expires_at = '2026-03-02T12:00:00Z'",
		"eligible, not active":  "UPDATE role_assignments SET eligible = true",
		"the user is suspended": "UPDATE users SET status = 'suspended', suspended_reason = 'manual'",
		// Iglu groups arrive with row 11; until then they reach nobody.
		"an Iglu group": "UPDATE role_assignments SET principal_type = 'iglu_group'",
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			harry := f.user(t, "harry")
			f.assign(t, "security", "user", harry, everywhere)
			exec(t, f.pool, change)
			if got := f.effective(t, harry, true); len(got.Grants) != 0 {
				t.Errorf("still holds %d permissions", len(got.Grants))
			}
		})
	}
	t.Run("not yet expired", func(t *testing.T) {
		f := newAuthFixture(t)
		harry := f.user(t, "harry")
		f.assign(t, "security", "user", harry, everywhere)
		exec(t, f.pool, "UPDATE role_assignments SET expires_at = '2026-03-02T12:00:01Z'")
		if got := f.effective(t, harry, true); len(got.Grants) == 0 {
			t.Error("an assignment that expires in a second gives nothing")
		}
	})
}

func TestAScopedAssignmentAppliesOnlyInsideItsScope(t *testing.T) {
	f := newAuthFixture(t)
	maya := f.user(t, "maya")
	f.assign(t, "security", "user", maya, `{"type":"cost_centres","values":["CC-100","CC-110"]}`)
	got := f.effective(t, maya, true)

	for name, tc := range map[string]struct {
		permission Permission
		on         Resource
		want       string
	}{
		"inside the scope":  {"igloos.quarantine", Resource{CostCentre: "CC-110"}, `Allowed: igloos.quarantine via role "security", assigned directly, scope cost centres CC-100, CC-110.`},
		"outside the scope": {"igloos.quarantine", Resource{CostCentre: "CC-300"}, `Denied: igloos.quarantine is held only for cost centres CC-100, CC-110, and this is outside them.`},
		"something that belongs to nobody's cost centre": {"igloos.quarantine", Resource{}, `Denied: igloos.quarantine is held only for cost centres CC-100, CC-110, and this is outside them.`},
		// ops.freeze cannot be scoped, so a scoped assignment does not give it.
		"a global-only permission": {"ops.freeze", Resource{CostCentre: "CC-100"}, `Denied: no role assigned to this person gives ops.freeze.`},
	} {
		t.Run(name, func(t *testing.T) {
			d := got.Authorize(tc.permission, tc.on)
			if d.Why != tc.want || d.Allowed != strings.HasPrefix(tc.want, "Allowed") {
				t.Errorf("Authorize = %v, %q\nwant %q", d.Allowed, d.Why, tc.want)
			}
		})
	}

	// A wider assignment allows what the narrower one does not.
	f.assign(t, "helpdesk", "user", maya, everywhere)
	got = f.effective(t, maya, true)
	if d := got.Authorize("users.suspend", Resource{CostCentre: "CC-300"}); !d.Allowed || !strings.Contains(d.Why, `via role "helpdesk"`) || !strings.HasSuffix(d.Why, "scope global.") {
		t.Errorf("with a global helpdesk assignment too: %v, %q", d.Allowed, d.Why)
	}
}

func TestGroupScopesMatchTheResourcesGroups(t *testing.T) {
	f := newAuthFixture(t)
	maya := f.user(t, "maya")
	f.assign(t, "helpdesk", "user", maya, `{"type":"groups","group_ids":["g-analysts"],"include_descendants":true}`)
	got := f.effective(t, maya, true)
	if d := got.Authorize("users.suspend", Resource{GroupIDs: []string{"g-all", "g-analysts"}}); !d.Allowed || !strings.HasSuffix(d.Why, "scope 1 group.") {
		t.Errorf("a member of the group: %v, %q", d.Allowed, d.Why)
	}
	if d := got.Authorize("users.suspend", Resource{GroupIDs: []string{"g-all"}}); d.Allowed {
		t.Errorf("someone outside the group: %q", d.Why)
	}
}

func TestAScopeIgluDoesNotUnderstandMatchesNothing(t *testing.T) {
	for _, scope := range []string{`{"type":"everything"}`, `{}`, `{"type":["global"]}`} {
		f := newAuthFixture(t)
		ivan := f.user(t, "ivan")
		f.assign(t, "finance", "user", ivan, scope)
		if d := f.effective(t, ivan, true).Authorize("budgets.manage", Resource{CostCentre: "CC-100", GroupIDs: []string{"g"}}); d.Allowed {
			t.Errorf("scope %s: %q", scope, d.Why)
		}
	}
}

func TestACustomRoleGivesItsOwnAndItsParentsPermissions(t *testing.T) {
	f := newAuthFixture(t)
	exec(t, f.pool, `INSERT INTO roles (name, permissions_json) VALUES ('Team lead', '["groups.members.manage"]')`)
	exec(t, f.pool, `INSERT INTO role_parents (role_id, parent_role_id) SELECT c.id, p.id FROM roles c, roles p WHERE c.name = 'Team lead' AND p.name = 'viewer'`)
	maya := f.user(t, "maya")
	f.assign(t, "Team lead", "user", maya, everywhere)
	got := f.effective(t, maya, true)
	var held []string
	for _, g := range got.Grants {
		held = append(held, string(g.Permission))
	}
	slices.Sort(held)
	want := strings.Fields("groups.members.manage groups.read hosting.read_all igloos.read_all policies.read roles.read system.read users.read")
	if !slices.Equal(held, want) {
		t.Errorf("holds %v, want %v", held, want)
	}
}

func TestMoreThanBeforeCountsTheScopeAndTheAssignment(t *testing.T) {
	everywhere := Scope{Type: ScopeGlobal}
	desk := func(ids ...string) Scope { return Scope{Type: ScopeGroups, GroupIDs: ids} }
	of := func(grants ...Grant) Permissions { return Permissions{Grants: grants} }
	before := of(Grant{Permission: "igloos.read", AssignmentID: "a", Scope: desk("1")}, Grant{Permission: "groups.read", AssignmentID: "b", Scope: everywhere})
	for name, c := range map[string]struct {
		after Permissions
		want  bool
	}{
		"nothing":                         {of(), false},
		"the same":                        {before, false},
		"a wider scope":                   {of(Grant{Permission: "igloos.read", AssignmentID: "a", Scope: desk("1", "2")}), true},
		"a new permission":                {of(Grant{Permission: "roles.manage", AssignmentID: "a", Scope: desk("1")}), true},
		"one held everywhere already":     {of(Grant{Permission: "groups.read", AssignmentID: "a", Scope: desk("1")}), false},
		"the same role by another way in": {of(Grant{Permission: "groups.read", AssignmentID: "c", Scope: everywhere}), true},
	} {
		if got := c.after.Exceeds(before); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

package roles

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// group adds an Iglu group, nested under the given parents.
func (f *authFixture) group(t *testing.T, name string, parents ...string) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), "INSERT INTO groups (name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, p := range parents {
		exec(t, f.pool, "INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)", id, p)
	}
	return id
}

func TestARoleGivenToAnIgluGroupReachesItsMembers(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	tech := f.group(t, "Technology")
	desk := f.group(t, "Desk", tech)
	other := f.group(t, "Other")
	ann, ben, cat, dan, eve, fay := f.user(t, "ann"), f.user(t, "ben", groupOne), f.user(t, "cat"), f.user(t, "dan"), f.user(t, "eve"), f.user(t, "fay", groupOne)
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)", desk, ann, other, eve)
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id, expires_at) VALUES ($1, $2, now() - interval '1 minute')", tech, dan)
	exec(t, f.pool, "INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'microsoft', $2), ($1, 'github', '4242')", tech, groupOne)
	f.account(t, cat, "github", "77", "4242")
	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE user_id = $1", fay)

	got, err := f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: PrincipalIgluGroup,
		PrincipalID: strings.ToUpper(tech), Scope: Scope{Type: ScopeGlobal}})
	if err != nil {
		t.Fatalf("Assign to an Iglu group: %v", err)
	}
	if got.PrincipalType != PrincipalIgluGroup || got.PrincipalID != tech || got.PrincipalName != "Technology" {
		t.Errorf("assignment = %+v", got)
	}
	for who, want := range map[string]bool{
		ann: true,  // in a group below, added by hand
		ben: true,  // through the linked Entra group
		cat: false, // through the linked GitHub team only
		dan: false, // added by hand, but the membership has ended
		eve: false, // in another group
		fay: false, // holds the Entra group by an account that is switched off
	} {
		p := f.effective(t, who, true)
		if d := p.Authorize("users.suspend", Resource{}); d.Allowed != want {
			t.Errorf("%s: allowed = %v, want %v (%s)", who, d.Allowed, want, d.Why)
		}
		if want && (len(p.Grants) == 0 || p.Grants[0].PrincipalType != PrincipalIgluGroup || p.Grants[0].PrincipalID != tech) {
			t.Errorf("%s: grants = %+v", who, p.Grants)
		}
	}
	// A role given to the group below does not reach the group above.
	f.assign(t, "auditor", PrincipalIgluGroup, desk, everywhere)
	if d := f.effective(t, ben, true).Authorize("audit.read", Resource{}); d.Allowed {
		t.Errorf("a member of the parent got the child's role: %s", d.Why)
	}
	if d := f.effective(t, ann, true).Authorize("audit.read", Resource{}); !d.Allowed {
		t.Errorf("a member of the child: %s", d.Why)
	}

	// The lists that show who holds what know about it too.
	admins, err := f.Admins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, a := range admins {
		names = append(names, a.Name)
	}
	if !slices.Equal(names, []string{"ann", "ben", "carol"}) {
		t.Errorf("admins = %v", names)
	}
	// An eligible assignment to a group can be activated by its members.
	exec(t, f.pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json, eligible, max_activation_hours)
		SELECT id, 'iglu_group', $1, '{"type":"global"}', true, 2 FROM roles WHERE name = 'security'`, tech)
	for who, want := range map[string]int{ann: 1, cat: 0} {
		if e, err := f.Eligible(ctx, who, true); err != nil || len(e) != want {
			t.Errorf("%s: eligible = %+v (%v), want %d", who, e, err, want)
		}
	}

	// What is refused.
	var everyone string
	if err := f.pool.QueryRow(ctx, "INSERT INTO groups (name, is_builtin) VALUES ('Everyone', true) RETURNING id::text").Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", desk, carol)
	for why, tc := range map[string]struct{ group, code, says string }{
		"a group that does not exist":   {"00000000-0000-4000-8000-000000000000", "invalid", "no group"},
		"an id that is none":            {"Technology", "invalid", "no group"},
		"a built-in group":              {everyone, "invalid", "every person"},
		"a group the giver belongs to":  {desk, "escalation", "themselves"},
		"a group above the giver's own": {tech, "escalation", "themselves"},
	} {
		_, err := f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "viewer"), PrincipalType: PrincipalIgluGroup, PrincipalID: tc.group, Scope: Scope{Type: ScopeGlobal}})
		p, ok := errors.AsType[*Problem](err)
		if !ok || p.Code != tc.code || !strings.Contains(p.Message, tc.says) {
			t.Errorf("%s: err = %v, want %s saying %q", why, err, tc.code, tc.says)
		}
	}
}

func TestAnAdminThroughAnIgluGroupCountsTowardsTheFewestAdmins(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, _ := f.admin(t, "carol")
	lucy, dave := f.user(t, "lucy"), f.user(t, "dave")
	lucys := f.assign(t, "admin", PrincipalUser, lucy, everywhere)
	admins := f.group(t, "Admins")
	f.assign(t, "admin", PrincipalIgluGroup, admins, everywhere)
	wantProblem(t, "the second of two admins", f.Unassign(ctx, carol, lucys), "min_admins", "at least 2 people")
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", admins, dave)
	if err := f.Unassign(ctx, carol, lucys); err != nil {
		t.Errorf("with a third admin through an Iglu group: %v", err)
	}
}

func TestPuttingPeopleIntoAGroupThatHoldsARoleIsGivingTheRole(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	tech := f.group(t, "Technology")
	desk := f.group(t, "Desk", tech)
	plain, carols := f.group(t, "Plain"), f.group(t, "Carol's")
	ann := f.user(t, "ann")
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", carols, carol)
	lucy := f.user(t, "lucy", groupOne)
	f.assign(t, "admin", PrincipalUser, lucy, everywhere)

	// A group no role reaches is staffed without any of this.
	if err := f.MayJoin(ctx, ann, Permissions{}, []string{plain, "nope"}, Joining{Users: []string{ann}}); err != nil {
		t.Errorf("a group without a role: %v", err)
	}
	f.assign(t, "helpdesk", PrincipalIgluGroup, tech, everywhere)
	exec(t, f.pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id, expires_at)
		SELECT id, 'iglu_group', $1, '2026-01-01' FROM roles WHERE name = 'auditor'`, tech) // ended: no longer counts

	if err := f.MayJoin(ctx, carol, held, []string{desk}, Joining{Users: []string{ann}}); err != nil {
		t.Errorf("an admin adds someone to a group below the one that holds helpdesk: %v", err)
	}
	if err := f.MayJoin(ctx, carol, held, []string{plain}, Joining{Users: []string{carol}}); err != nil {
		t.Errorf("an admin joins a group without a role: %v", err)
	}
	wantProblem(t, "someone without roles.assign", f.MayJoin(ctx, ann, f.holder(t, "policy_admin"), []string{desk}, Joining{Users: []string{carol}}), "escalation", "roles.assign")
	wantProblem(t, "adding yourself", f.MayJoin(ctx, carol, held, []string{tech}, Joining{Users: []string{ann, carol}}), "escalation", "themselves")
	wantProblem(t, "nesting a group you are in", f.MayJoin(ctx, carol, held, []string{plain, tech}, Joining{Group: carols}), "escalation", "themselves")
	if err := f.MayJoin(ctx, carol, held, []string{tech}, Joining{Group: plain}); err != nil {
		t.Errorf("nesting a group the admin is not in: %v", err)
	}
	wantProblem(t, "linking an Entra group you hold", f.MayJoin(ctx, lucy, f.effective(t, lucy, true), []string{desk}, Joining{Provider: "microsoft", ProviderGroup: groupOne}), "escalation", "themselves")
	if err := f.MayJoin(ctx, carol, held, []string{desk}, Joining{Provider: "microsoft", ProviderGroup: groupOne}); err != nil {
		t.Errorf("linking an Entra group the admin does not hold: %v", err)
	}

	// An admin does not hold what the auditor role gives, so cannot hand it
	// out by adding people to a group that holds it either.
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = NULL WHERE principal_id = $1", tech)
	wantProblem(t, "a role with more than the actor holds", f.MayJoin(ctx, carol, held, []string{desk}, Joining{Users: []string{ann}}), "escalation", "audit.read")
}

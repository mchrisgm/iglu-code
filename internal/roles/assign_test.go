package roles

import (
	"context"
	"strings"
	"testing"
	"time"
)

const (
	groupOne = "0f1e2d3c-4b5a-4978-8695-a4b3c2d1e0f1"
	cc100    = `{"type":"cost_centres","values":["CC-100"]}`
)

// admin adds a person who holds the admin role and returns their id and permissions.
func (f *authFixture) admin(t *testing.T, name string, entraGroups ...string) (string, Permissions) {
	t.Helper()
	id := f.user(t, name, entraGroups...)
	f.assign(t, "admin", PrincipalUser, id, everywhere)
	return id, f.effective(t, id, true)
}

func TestAssignGivesARoleToAPersonOrAnEntraGroup(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	jane := f.user(t, "jane")
	maya := f.user(t, "maya", groupOne)
	until := noon.Add(48 * time.Hour)

	got, err := f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: PrincipalUser, PrincipalID: jane,
		Scope: Scope{Type: ScopeGlobal}, ExpiresAt: &until, Reason: " Cover for two days "})
	if err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if got.ID == "" || got.RoleName != "helpdesk" || got.PrincipalType != PrincipalUser || got.PrincipalID != jane || got.PrincipalName != "jane" ||
		got.Scope.Type != ScopeGlobal || got.ExpiresAt == nil || !got.ExpiresAt.Equal(until) || got.Reason != "Cover for two days" ||
		got.CreatedBy != carol || got.Status != "active" {
		t.Errorf("assignment = %+v", got)
	}
	if d := f.effective(t, jane, true).Authorize("users.suspend", Resource{}); !d.Allowed {
		t.Errorf("jane after the assignment: %s", d.Why)
	}

	got, err = f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: PrincipalEntraGroup,
		PrincipalID: strings.ToUpper(groupOne), Scope: Scope{Type: ScopeCostCentres, Values: []string{"CC-100", "CC-100", " CC-200 "}}})
	if err != nil {
		t.Fatalf("Assign to a group: %v", err)
	}
	if got.PrincipalID != groupOne || got.PrincipalName != "" || strings.Join(got.Scope.Values, ",") != "CC-100,CC-200" {
		t.Errorf("group assignment = %+v", got)
	}
	member := f.effective(t, maya, true)
	if d := member.Authorize("users.suspend", Resource{CostCentre: "CC-200"}); !d.Allowed {
		t.Errorf("a member of the group, inside the scope: %s", d.Why)
	}
	if d := member.Authorize("users.suspend", Resource{CostCentre: "CC-300"}); d.Allowed {
		t.Errorf("a member of the group, outside the scope: %s", d.Why)
	}
}

func TestAssignRefusesWhatTheSpecRefuses(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol", groupOne)
	jane := f.user(t, "jane")
	helpdesk, global := f.roleID(t, "helpdesk"), Scope{Type: ScopeGlobal}
	past := noon.Add(-time.Minute)
	for _, tc := range []struct {
		why        string
		n          NewAssignment
		code, says string
	}{
		{"a role that does not exist", NewAssignment{RoleID: "00000000-0000-4000-8000-000000000000", PrincipalType: PrincipalUser, PrincipalID: jane, Scope: global}, "invalid", "role"},
		{"a role id that is not an id", NewAssignment{RoleID: "helpdesk", PrincipalType: PrincipalUser, PrincipalID: jane, Scope: global}, "invalid", "role"},
		{"a person who does not exist", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: "00000000-0000-4000-8000-000000000000", Scope: global}, "invalid", "person"},
		{"an Entra group id that is not an object ID", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalEntraGroup, PrincipalID: "SG-Iglu-Helpdesk", Scope: global}, "invalid", "object ID"},
		{"an Iglu group, before groups exist", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalIgluGroup, PrincipalID: jane, Scope: global}, "invalid", "person or an Entra group"},
		{"an unknown kind of principal", NewAssignment{RoleID: helpdesk, PrincipalType: "robot", PrincipalID: jane, Scope: global}, "invalid", "person or an Entra group"},
		{"no scope", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: jane}, "invalid", "scope"},
		{"a group scope, before groups exist", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: jane, Scope: Scope{Type: ScopeGroups, GroupIDs: []string{"g"}}}, "invalid", "scope"},
		{"a cost-centre scope with no cost centre", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: jane, Scope: Scope{Type: ScopeCostCentres, Values: []string{" "}}}, "invalid", "cost centre"},
		{"admin for part of the organisation", NewAssignment{RoleID: f.roleID(t, "admin"), PrincipalType: PrincipalUser, PrincipalID: jane, Scope: Scope{Type: ScopeCostCentres, Values: []string{"CC-100"}}}, "invalid", "admin"},
		{"an end date in the past", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: jane, Scope: global, ExpiresAt: &past}, "invalid", "future"},
		{"a long reason", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: jane, Scope: global, Reason: strings.Repeat("r", 501)}, "invalid", "500"},
		{"themselves", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalUser, PrincipalID: carol, Scope: global}, "escalation", "themselves"},
		{"a group they belong to", NewAssignment{RoleID: helpdesk, PrincipalType: PrincipalEntraGroup, PrincipalID: groupOne, Scope: global}, "escalation", "themselves"},
		{"a role with more than they hold", NewAssignment{RoleID: f.roleID(t, "command_auditor"), PrincipalType: PrincipalUser, PrincipalID: jane, Scope: global}, "escalation", "command_audit.read"},
	} {
		before := count(t, f.pool, "role_assignments")
		_, err := f.Assign(ctx, carol, held, tc.n)
		wantProblem(t, tc.why, err, tc.code, tc.says)
		if after := count(t, f.pool, "role_assignments"); after != before {
			t.Errorf("%s: %d assignments after a refusal, want %d", tc.why, after, before)
		}
	}
}

func TestNobodyCanAssignBeyondTheirOwnScope(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	lead := f.user(t, "lead")
	f.assign(t, "helpdesk", PrincipalUser, lead, cc100)
	held := f.effective(t, lead, true)
	jane := f.user(t, "jane")
	give := func(scope Scope) error {
		_, err := f.Assign(ctx, lead, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: PrincipalUser, PrincipalID: jane, Scope: scope})
		return err
	}
	if err := give(Scope{Type: ScopeCostCentres, Values: []string{"CC-100"}}); err != nil {
		t.Errorf("the same role for the same cost centre: %v", err)
	}
	wantProblem(t, "a wider scope", give(Scope{Type: ScopeCostCentres, Values: []string{"CC-100", "CC-200"}}), "escalation", "users.suspend")
	wantProblem(t, "the whole organisation", give(Scope{Type: ScopeGlobal}), "escalation", "users.suspend")
}

func TestAssignRefusesAnAccountOffTheAdminAccountRule(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	f.AccountRule = rule(`^oid-adm-`)
	carol, held := f.admin(t, "adm-carol")
	to := func(principalType, id string) error {
		_, err := f.Assign(ctx, carol, held, NewAssignment{RoleID: f.roleID(t, "helpdesk"), PrincipalType: principalType, PrincipalID: id, Scope: Scope{Type: ScopeGlobal}})
		return err
	}
	wantProblem(t, "an everyday account", to(PrincipalUser, f.user(t, "jane")), "invalid", "does not match the admin account rule")
	if err := to(PrincipalUser, f.user(t, "adm-jane")); err != nil {
		t.Errorf("a privileged account: %v", err)
	}
	if err := to(PrincipalEntraGroup, groupOne); err != nil {
		t.Errorf("an Entra group, whose members the rule checks one by one: %v", err)
	}
}

func TestAssignmentsListsEachWithItsStatus(t *testing.T) {
	f := newAuthFixture(t)
	f.AccountRule = rule(`^oid-adm-`)
	lucy, jane := f.user(t, "adm-lucy"), f.user(t, "jane")
	f.assign(t, "admin", PrincipalUser, lucy, everywhere)
	f.assign(t, "helpdesk", PrincipalUser, jane, cc100)
	old := f.assign(t, "auditor", PrincipalEntraGroup, groupOne, everywhere)
	exec(t, f.pool, "UPDATE role_assignments SET expires_at = $1 WHERE id = $2", noon, old)

	got, err := f.Assignments(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, a := range got {
		lines = append(lines, strings.Join([]string{a.RoleName, a.PrincipalType, a.PrincipalName, a.Scope.String(), a.Status}, "|"))
	}
	want := []string{
		"admin|user|adm-lucy|global|active",
		"helpdesk|user|jane|cost centres CC-100|inactive",
		"auditor|entra_group||global|expired",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("assignments:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

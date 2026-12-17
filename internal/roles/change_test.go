package roles

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// wantProblem fails unless err is a Problem with the code whose message mentions says.
func wantProblem(t *testing.T, what string, err error, code, says string) {
	t.Helper()
	var problem *Problem
	if !errors.As(err, &problem) || problem.Code != code || !strings.Contains(problem.Message, says) {
		t.Errorf("%s = %v, want a %q problem that mentions %q", what, err, code, says)
	}
}

func TestChangeReplacesOnlyWhatItNames(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	admin := f.holder(t, "admin")
	made, err := f.Create(ctx, admin, Draft{Name: "team_lead", Description: "Leads a team",
		Permissions: []Permission{"groups.members.manage"}, Parents: []string{f.roleID(t, "viewer")}})
	if err != nil {
		t.Fatal(err)
	}

	got, err := f.Change(ctx, admin, made.ID, Change{Version: 1, Description: new("Leads one team")})
	if err != nil {
		t.Fatalf("Change: %v", err)
	}
	if got.ID != made.ID || got.Role.Name != "team_lead" || got.Role.Description != "Leads one team" || got.Role.Version != 2 ||
		!slices.Equal(got.Role.Permissions, []Permission{"groups.members.manage"}) || len(got.Parents) != 1 || got.Parents[0].Name != "viewer" {
		t.Errorf("after changing the description = %+v", got)
	}

	got, err = f.Change(ctx, admin, made.ID, Change{Version: 2, Name: new("squad_lead"),
		Permissions: &[]Permission{"access_requests.decide"}, Parents: &[]string{}})
	if err != nil {
		t.Fatalf("Change: %v", err)
	}
	if got.Role.Name != "squad_lead" || got.Role.Description != "Leads one team" || got.Role.Version != 3 ||
		!slices.Equal(got.Role.Permissions, []Permission{"access_requests.decide"}) || len(got.Parents) != 0 || len(got.Effective) != 1 {
		t.Errorf("after changing the rest = %+v", got)
	}
}

func TestChangeRefusesWhatTheSpecRefuses(t *testing.T) {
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
		why, id    string
		change     Change
		code, says string
	}{
		{"a version that is no longer current", base.ID, Change{Version: 7, Description: new("x")}, "stale", "changed"},
		{"a built-in role", f.roleID(t, "viewer"), Change{Version: 1, Description: new("x")}, "builtin", "Built-in"},
		{"a role that does not exist", "00000000-0000-4000-8000-000000000000", Change{Version: 1}, "not_found", "no role"},
		{"an id that is not an id", "base", Change{Version: 1}, "not_found", "no role"},
		{"a cycle", base.ID, Change{Version: 1, Parents: &[]string{top.ID}}, "invalid", "cycle: "}, // named below,
		{"itself as its parent", base.ID, Change{Version: 1, Parents: &[]string{base.ID}}, "invalid", "cycle"},
		{"the name of another role", base.ID, Change{Version: 1, Name: new("top")}, "conflict", `"top"`},
		{"a bad name", base.ID, Change{Version: 1, Name: new("Base")}, "invalid", "name"},
		{"an unknown permission", base.ID, Change{Version: 1, Permissions: &[]Permission{"igloos.fly"}}, "invalid", `"igloos.fly"`},
		{"more than the person holds", base.ID, Change{Version: 1, Permissions: &[]Permission{"command_audit.read"}}, "escalation", "command_audit.read"},
	} {
		_, err := f.Change(ctx, admin, tc.id, tc.change)
		wantProblem(t, tc.why, err, tc.code, tc.says)
	}
	// The refusal names the cycle; where it starts depends on the ids.
	_, err = f.Change(ctx, admin, base.ID, Change{Version: 1, Parents: &[]string{top.ID}})
	if msg := err.Error(); !strings.Contains(msg, "base → top → base") && !strings.Contains(msg, "top → base → top") {
		t.Errorf("the cycle is not named: %s", msg)
	}
	listed, err := f.Roles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range listed {
		if l.ID == base.ID && (l.Role.Name != "base" || l.Role.Version != 1 || l.Role.Description != "" || len(l.Role.Permissions) != 0 || len(l.Parents) != 0) {
			t.Errorf("refused changes left base as %+v", l)
		}
	}
}

// Changing a role means standing behind everything it gives, so a person who
// lacks one of its permissions cannot change it at all (spec §4.1).
func TestNobodyCanChangeARoleThatGivesWhatTheyDoNotHold(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	exec(t, f.pool, `INSERT INTO roles (name, permissions_json) VALUES ('watcher', '["command_audit.read"]')`)
	_, err := f.Change(ctx, f.holder(t, "admin"), f.roleID(t, "watcher"), Change{Version: 1, Description: new("mine now")})
	wantProblem(t, "an admin changing a role with command_audit.read", err, "escalation", "command_audit.read")
}

func TestDeleteRemovesACustomRoleNothingUses(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	admin := f.holder(t, "admin")
	base, err := f.Create(ctx, admin, Draft{Name: "base", Parents: []string{f.roleID(t, "viewer")}})
	if err != nil {
		t.Fatal(err)
	}
	top, err := f.Create(ctx, admin, Draft{Name: "top", Parents: []string{base.ID}})
	if err != nil {
		t.Fatal(err)
	}
	assignment := f.assign(t, "top", PrincipalUser, f.user(t, "someone"), everywhere)
	before := count(t, f.pool, "roles")

	wantProblem(t, "a built-in role", f.Delete(ctx, f.roleID(t, "viewer")), "builtin", "Built-in")
	wantProblem(t, "a role that does not exist", f.Delete(ctx, "00000000-0000-4000-8000-000000000000"), "not_found", "no role")
	wantProblem(t, "an id that is not an id", f.Delete(ctx, "base"), "not_found", "no role")
	wantProblem(t, "a role another inherits from", f.Delete(ctx, base.ID), "in_use", "top")
	wantProblem(t, "a role someone holds", f.Delete(ctx, top.ID), "in_use", "1 assignment. Remove it")
	if after := count(t, f.pool, "roles"); after != before {
		t.Fatalf("%d roles after refused deletes, want %d", after, before)
	}

	second := f.assign(t, "top", PrincipalUser, f.user(t, "someone-else"), everywhere)
	wantProblem(t, "a role two people hold", f.Delete(ctx, top.ID), "in_use", "2 assignments. Remove them")
	exec(t, f.pool, "DELETE FROM role_assignments WHERE id = '"+second+"'")
	exec(t, f.pool, "DELETE FROM role_assignments WHERE id = '"+assignment+"'")
	if err := f.Delete(ctx, top.ID); err != nil {
		t.Fatalf("Delete top: %v", err)
	}
	if err := f.Delete(ctx, base.ID); err != nil {
		t.Fatalf("Delete base, which nothing inherits from now: %v", err)
	}
	if after := count(t, f.pool, "roles"); after != before-2 {
		t.Errorf("%d roles after two deletes, want %d", after, before-2)
	}
}

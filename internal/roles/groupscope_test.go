package roles

import (
	"context"
	"slices"
	"testing"
)

func TestAGroupScopeCoversItsMembersAndItsGroups(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	tech := f.group(t, "Technology")
	desk := f.group(t, "Desk", tech)
	night := f.group(t, "Night desk", desk)
	other := f.group(t, "Other")
	ann, ben, cat, dan, eve, fay := f.user(t, "ann"), f.user(t, "ben", groupOne), f.user(t, "cat"), f.user(t, "dan"), f.user(t, "eve"), f.user(t, "fay", groupOne)
	exec(t, f.pool, "UPDATE identities SET status = 'disabled' WHERE user_id = $1", fay)
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4), ($5, $6)", tech, ann, night, cat, other, eve)
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id, expires_at) VALUES ($1, $2, now() - interval '1 minute')", desk, dan)
	exec(t, f.pool, "INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'microsoft', $2)", desk, groupOne)

	resource := func(user string) Resource {
		t.Helper()
		r, err := f.ResourceOf(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	group := func(id string) Resource {
		t.Helper()
		r, err := f.GroupResource(ctx, id, "")
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := resource(cat); !slices.Equal(r.GroupIDs, []string{night}) || !slices.Contains(r.Above, desk) || !slices.Contains(r.Above, tech) || len(r.Above) != 2 {
		t.Errorf("cat's resource = %+v", r)
	}

	only := Scope{Type: ScopeGroups, GroupIDs: []string{desk}}
	below := Scope{Type: ScopeGroups, GroupIDs: []string{desk}, IncludeDescendants: true}
	for what, c := range map[string]struct {
		on          Resource
		only, below bool
	}{
		"a member through the linked Entra group": {resource(ben), true, true},
		"a member of a group below":               {resource(cat), false, true},
		"a member of the group above":             {resource(ann), false, false},
		"a membership that has ended":             {resource(dan), false, false},
		"a member of another group":               {resource(eve), false, false},
		"an Entra member whose account is off":    {resource(fay), false, false},
		"the group itself":                        {group(desk), true, true},
		"a group below it":                        {group(night), false, true},
		"the group above it":                      {group(tech), false, false},
		"no group at all":                         {Resource{}, false, false},
	} {
		if got := only.covers(c.on); got != c.only {
			t.Errorf("the group alone, %s: %v", what, got)
		}
		if got := below.covers(c.on); got != c.below {
			t.Errorf("the group and those below, %s: %v", what, got)
		}
	}
}

func TestAssignChecksAGroupScope(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, held := f.admin(t, "carol")
	tech := f.group(t, "Technology")
	desk := f.group(t, "Desk", tech)
	night := f.group(t, "Night desk", desk)
	ann := f.user(t, "ann")
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", night, ann)
	var everyone string
	if err := f.pool.QueryRow(ctx, "INSERT INTO groups (name, is_builtin) VALUES ('Everyone', true) RETURNING id::text").Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	give := func(by string, actor Permissions, role, to string, scope Scope) (Assignment, error) {
		return f.Assign(ctx, by, actor, NewAssignment{RoleID: f.roleID(t, role), PrincipalType: PrincipalUser, PrincipalID: to, Scope: scope})
	}

	got, err := give(carol, held, "helpdesk", ann, Scope{Type: ScopeGroups, GroupIDs: []string{desk, desk, tech}, IncludeDescendants: true})
	if err != nil {
		t.Fatalf("a group scope: %v", err)
	}
	if got.Scope.Type != ScopeGroups || !got.Scope.IncludeDescendants || len(got.Scope.GroupIDs) != 2 {
		t.Errorf("stored scope = %+v", got.Scope)
	}
	for what, scope := range map[string]Scope{
		"no groups":              {Type: ScopeGroups},
		"a group not there":      {Type: ScopeGroups, GroupIDs: []string{"00000000-0000-4000-8000-000000000000"}},
		"an id that is none":     {Type: ScopeGroups, GroupIDs: []string{"Desk"}},
		"one of two ids is none": {Type: ScopeGroups, GroupIDs: []string{desk, "Desk"}},
	} {
		_, err := give(carol, held, "viewer", ann, scope)
		wantProblem(t, what, err, "invalid", "")
	}
	_, err = give(carol, held, "viewer", ann, Scope{Type: ScopeGroups, GroupIDs: []string{everyone}})
	wantProblem(t, "the built-in group", err, "invalid", "whole organisation")
	wantProblem(t, "the admin role for some groups", func() error {
		_, err := give(carol, held, "admin", ann, Scope{Type: ScopeGroups, GroupIDs: []string{desk}})
		return err
	}(), "invalid", "whole organisation")

	// A giver scoped to some groups gives within them, never wider.
	lead := f.user(t, "lead")
	f.assign(t, "helpdesk", PrincipalUser, lead, `{"type":"groups","group_ids":["`+desk+`"]}`)
	exec(t, f.pool, `INSERT INTO roles (name, permissions_json) VALUES ('assigner', '["roles.assign"]')`)
	f.assign(t, "assigner", PrincipalUser, lead, everywhere)
	leads := f.effective(t, lead, true)
	if _, err := give(lead, leads, "helpdesk", ann, Scope{Type: ScopeGroups, GroupIDs: []string{desk}}); err != nil {
		t.Errorf("within the giver's group: %v", err)
	}
	for what, scope := range map[string]Scope{
		"the group above":           {Type: ScopeGroups, GroupIDs: []string{tech}},
		"a group below":             {Type: ScopeGroups, GroupIDs: []string{night}},
		"the group and those below": {Type: ScopeGroups, GroupIDs: []string{desk}, IncludeDescendants: true},
		"the whole organisation":    {Type: ScopeGlobal},
	} {
		_, err := give(lead, leads, "helpdesk", ann, scope)
		wantProblem(t, what, err, "escalation", "users.suspend")
	}
}

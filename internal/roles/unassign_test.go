package roles

import (
	"context"
	"testing"
)

func TestUnassignRemovesAnAssignment(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, _ := f.admin(t, "carol", groupOne)
	jane := f.user(t, "jane")
	hers := f.assign(t, "helpdesk", PrincipalUser, jane, everywhere)
	own := f.assign(t, "finance", PrincipalUser, carol, everywhere)
	throughGroup := f.assign(t, "auditor", PrincipalEntraGroup, groupOne, everywhere)
	// She counts in Technology through the Service Desk below it.
	tech, desk := f.group(t, "Technology"), f.group(t, "Service Desk")
	exec(t, f.pool, "INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)", desk, tech)
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)", desk, carol)
	throughIglu := f.assign(t, "security", PrincipalIgluGroup, tech, everywhere)
	before := count(t, f.pool, "role_assignments")

	wantProblem(t, "an assignment that does not exist", f.Unassign(ctx, carol, "00000000-0000-4000-8000-000000000000"), "not_found", "no assignment")
	wantProblem(t, "an id that is not an id", f.Unassign(ctx, carol, "hers"), "not_found", "no assignment")
	wantProblem(t, "their own assignment", f.Unassign(ctx, carol, own), "escalation", "your own")
	wantProblem(t, "the assignment of a group they are in", f.Unassign(ctx, carol, throughGroup), "escalation", "your own")
	wantProblem(t, "the assignment of an Iglu group they count in", f.Unassign(ctx, carol, throughIglu), "escalation", "your own")
	if after := count(t, f.pool, "role_assignments"); after != before {
		t.Fatalf("%d assignments after refusals, want %d", after, before)
	}

	// Carol is the only admin, but this takes no admin away.
	if err := f.Unassign(ctx, carol, hers); err != nil {
		t.Fatalf("Unassign: %v", err)
	}
	if d := f.effective(t, jane, true).Authorize("users.suspend", Resource{}); d.Allowed {
		t.Errorf("jane after the removal: %s", d.Why)
	}
}

func TestUnassignKeepsTheMinimumNumberOfAdmins(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	carol, _ := f.admin(t, "carol")
	lucy, dave := f.user(t, "lucy"), f.user(t, "dave", groupOne)
	lucys := f.assign(t, "admin", PrincipalUser, lucy, everywhere)
	daves := f.assign(t, "admin", PrincipalUser, dave, everywhere)
	groups := f.assign(t, "admin", PrincipalEntraGroup, groupOne, everywhere) // Dave again, through his group

	// Dave holds admin twice: taking one away leaves three admins.
	if err := f.Unassign(ctx, carol, daves); err != nil {
		t.Fatalf("one of Dave's two: %v", err)
	}
	// Three admins, two needed.
	if err := f.Unassign(ctx, carol, groups); err != nil {
		t.Fatalf("Dave's last: %v", err)
	}
	wantProblem(t, "the second of two admins", f.Unassign(ctx, carol, lucys), "min_admins", "at least 2 people")

	// Someone who cannot use the role does not count as an admin.
	f.assign(t, "admin", PrincipalUser, dave, everywhere)
	for why, sql := range map[string]string{
		"suspended":                    "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1",
		"with a disabled account":      "UPDATE identities SET status = 'disabled' WHERE user_id = $1",
		"whose assignment has expired": "UPDATE role_assignments SET expires_at = '2026-01-01' WHERE principal_id = $1::text",
		"for one cost centre only":     `UPDATE role_assignments SET scope_json = '{"type":"cost_centres","values":["CC-100"]}' WHERE principal_id = $1::text`,
		"only when activated":          "UPDATE role_assignments SET eligible = true WHERE principal_id = $1::text",
	} {
		exec(t, f.pool, sql, dave)
		wantProblem(t, "with a third admin "+why, f.Unassign(ctx, carol, lucys), "min_admins", "at least 2 people")
		exec(t, f.pool, "UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1", dave)
		exec(t, f.pool, "UPDATE identities SET status = 'active' WHERE user_id = $1", dave)
		exec(t, f.pool, `UPDATE role_assignments SET expires_at = NULL, eligible = false, scope_json = '{"type":"global"}' WHERE principal_id = $1::text`, dave)
	}
	f.AccountRule = rule(`^oid-(carol|lucy)$`)
	wantProblem(t, "with a third admin off the account rule", f.Unassign(ctx, carol, lucys), "min_admins", "at least 2 people")
	f.AccountRule = nil

	// The number is the admins.min_admins setting, and it counts people:
	// Dave holding admin twice is still one admin.
	f.assign(t, "admin", PrincipalEntraGroup, groupOne, everywhere)
	f.MinAdmins = func() int { return 3 }
	wantProblem(t, "the third of three when three are needed", f.Unassign(ctx, carol, lucys), "min_admins", "at least 3 people")
	f.MinAdmins = func() int { return 2 }
	if err := f.Unassign(ctx, carol, lucys); err != nil {
		t.Errorf("the third of three admins: %v", err)
	}
}

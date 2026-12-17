package roles

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// roleID looks a stored role up by name.
func (f *authFixture) roleID(t *testing.T, name string) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), "SELECT id::text FROM roles WHERE name = $1", name).Scan(&id); err != nil {
		t.Fatalf("role %s: %v", name, err)
	}
	return id
}

func count(t *testing.T, pool *pgxpool.Pool, table string) (n int) {
	t.Helper()
	// table is a constant from the test, never input.
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// holder is the permissions of a new person holding the built-in role globally.
func (f *authFixture) holder(t *testing.T, role string) Permissions {
	t.Helper()
	user := f.user(t, "holder-of-"+role)
	f.assign(t, role, PrincipalUser, user, everywhere)
	return f.effective(t, user, true)
}

func TestCreateStoresACustomRoleThatInherits(t *testing.T) {
	f := newAuthFixture(t)
	admin := f.holder(t, "admin")
	got, err := f.Create(context.Background(), admin, Draft{
		Name: " team_lead ", Description: "Leads a team",
		Permissions: []Permission{"groups.members.manage", "access_requests.decide", "groups.members.manage"},
		Parents:     []string{f.roleID(t, "viewer"), f.roleID(t, "viewer")},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got.ID == "" || got.Role.Name != "team_lead" || got.Role.Description != "Leads a team" || got.Role.Builtin || got.Role.Version != 1 ||
		!slices.Equal(got.Role.Permissions, []Permission{"access_requests.decide", "groups.members.manage"}) ||
		len(got.Parents) != 1 || got.Parents[0].Name != "viewer" {
		t.Errorf("created = %+v", got)
	}
	var from []string
	for _, e := range got.Effective {
		if e.Permission == "roles.read" {
			from = e.From
		}
	}
	if !slices.Equal(from, []string{"viewer"}) {
		t.Errorf("roles.read comes from %q, want viewer", from)
	}
	listed, err := f.Roles(context.Background())
	if err != nil || len(listed) != 12 || listed[11].ID != got.ID {
		t.Errorf("after Create the list has %d roles (%v), want the new one last", len(listed), err)
	}
}

func TestCreateRefusesWhatTheSpecRefuses(t *testing.T) {
	long := strings.Repeat("d", 501)
	for name, tc := range map[string]struct {
		draft func(f *authFixture) Draft
		code  string
		says  string
	}{
		"no name":              {func(*authFixture) Draft { return Draft{} }, "invalid", "name"},
		"a name with capitals": {func(*authFixture) Draft { return Draft{Name: "Team Lead"} }, "invalid", "name"},
		"a one-letter name":    {func(*authFixture) Draft { return Draft{Name: "x"} }, "invalid", "name"},
		"a long description":   {func(*authFixture) Draft { return Draft{Name: "ok_name", Description: long} }, "invalid", "500"},
		"an unknown permission": {func(*authFixture) Draft {
			return Draft{Name: "ok_name", Permissions: []Permission{"igloos.fly"}}
		}, "invalid", `"igloos.fly"`},
		"a parent that does not exist": {func(*authFixture) Draft {
			return Draft{Name: "ok_name", Parents: []string{"00000000-0000-4000-8000-000000000000"}}
		}, "invalid", "inherit"},
		"a parent id that is not an id": {func(*authFixture) Draft {
			return Draft{Name: "ok_name", Parents: []string{"viewer"}}
		}, "invalid", "inherit"},
		"the name of a built-in role": {func(*authFixture) Draft { return Draft{Name: "auditor"} }, "conflict", `"auditor"`},
		"the name of a custom role": {func(f *authFixture) Draft {
			exec(t, f.pool, "INSERT INTO roles (name) VALUES ('taken')")
			return Draft{Name: "taken"}
		}, "conflict", `"taken"`},
		"a chain deeper than 6 levels": {func(f *authFixture) Draft {
			// viewer ← helpdesk ← security ← admin is 4 deep; two more make 6.
			exec(t, f.pool, `
				WITH five AS (INSERT INTO roles (name) VALUES ('level_five') RETURNING id),
				     six AS (INSERT INTO roles (name) VALUES ('level_six') RETURNING id),
				     a AS (INSERT INTO role_parents (role_id, parent_role_id) SELECT five.id, r.id FROM five, roles r WHERE r.name = 'admin')
				INSERT INTO role_parents (role_id, parent_role_id) SELECT six.id, five.id FROM six, five`)
			return Draft{Name: "level_seven", Parents: []string{f.roleID(t, "level_six")}}
		}, "invalid", "deeper than 6"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			admin := f.holder(t, "admin")
			draft := tc.draft(f)
			before := count(t, f.pool, "roles")
			_, err := f.Create(context.Background(), admin, draft)
			var problem *Problem
			if !errors.As(err, &problem) || problem.Code != tc.code || !strings.Contains(problem.Message, tc.says) {
				t.Fatalf("Create = %v, want a %q problem that mentions %q", err, tc.code, tc.says)
			}
			if strings.HasPrefix(problem.Message, "roles:") {
				t.Errorf("the message is not for people: %q", problem.Message)
			}
			if after := count(t, f.pool, "roles"); after != before {
				t.Errorf("%d roles after a refused Create, want %d", after, before)
			}
		})
	}
}

func TestNobodyCanCreateARoleThatGivesWhatTheyDoNotHold(t *testing.T) {
	f := newAuthFixture(t)
	policyAdmin := f.holder(t, "policy_admin")
	ctx := context.Background()

	// What they hold, own and inherited, they may put in a role.
	if _, err := f.Create(ctx, policyAdmin, Draft{Name: "group_keeper", Permissions: []Permission{"groups.manage"}, Parents: []string{f.roleID(t, "viewer")}}); err != nil {
		t.Errorf("a role within their own permissions: %v", err)
	}
	for name, draft := range map[string]Draft{
		"a permission of its own": {Name: "sneaky", Permissions: []Permission{"groups.manage", "roles.assign", "audit.read"}},
		"an inherited permission": {Name: "sneaky", Parents: []string{f.roleID(t, "auditor")}},
	} {
		_, err := f.Create(ctx, policyAdmin, draft)
		var problem *Problem
		if !errors.As(err, &problem) || problem.Code != "escalation" || !strings.Contains(problem.Message, "audit.read") || strings.Contains(problem.Message, "groups.manage") {
			t.Errorf("%s: Create = %v, want an escalation problem naming audit.read and not groups.manage", name, err)
		}
	}
	// Holding a permission for part of the organisation is not holding it.
	scoped := f.user(t, "scoped")
	f.assign(t, "helpdesk", PrincipalUser, scoped, `{"type":"cost_centres","values":["CC-100"]}`)
	_, err := f.Create(ctx, f.effective(t, scoped, true), Draft{Name: "suspender", Permissions: []Permission{"users.suspend"}})
	var problem *Problem
	if !errors.As(err, &problem) || problem.Code != "escalation" {
		t.Errorf("a scoped holder: Create = %v, want an escalation problem", err)
	}
	if n := count(t, f.pool, "roles"); n != 12 {
		t.Errorf("%d roles, want the 11 built-in ones and group_keeper", n)
	}
}

func TestCreateStoresARoleThatGivesNothingYet(t *testing.T) {
	f := newAuthFixture(t)
	got, err := f.Create(context.Background(), f.holder(t, "admin"), Draft{Name: "placeholder"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if len(got.Role.Permissions) != 0 || len(got.Parents) != 0 || len(got.Effective) != 0 {
		t.Errorf("an empty role = %+v", got)
	}
}

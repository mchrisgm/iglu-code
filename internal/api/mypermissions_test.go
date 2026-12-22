package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/roles"
)

func TestSomeoneReadsWhatTheyMayDoAndWhy(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/me/permissions"
	read := func(who *http.Cookie) MyPermissions {
		t.Helper()
		rec := call(s, http.MethodGet, path, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		return decode[MyPermissions](t, rec)
	}
	find := func(got MyPermissions, category, permission string) HeldPermission {
		t.Helper()
		for _, c := range got.Categories {
			for _, p := range c.Permissions {
				if p.Name == permission {
					if c.Name != category {
						t.Errorf("%s is under %q, want %q", permission, c.Name, category)
					}
					return p
				}
			}
		}
		t.Fatalf("%s is not listed", permission)
		return HeldPermission{}
	}

	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}

	carol := signIn(t, s, "microsoft", "carol") // admin through an Entra group
	got := read(carol)
	var names []string
	for i, c := range got.Categories {
		if slices.ContainsFunc(got.Categories[:i], func(earlier HeldCategory) bool { return earlier.Name == c.Name }) {
			t.Errorf("category %q is listed twice", c.Name)
		}
		if len(c.Permissions) == 0 {
			t.Errorf("category %q is listed with nothing in it", c.Name)
		}
		for _, p := range c.Permissions {
			names = append(names, c.Name)
			if len(p.Held) == 0 || p.Description == "" {
				t.Errorf("%s: %+v", p.Name, p)
			}
		}
	}
	// Categories come in the catalogue's order, the one Roles & admins uses.
	if order := slices.Compact(names); !slices.IsSortedFunc(order, func(a, b string) int {
		return slices.Index(roles.Categories(), a) - slices.Index(roles.Categories(), b)
	}) || got.Note != nil {
		t.Errorf("categories = %q, note %v", order, got.Note)
	}
	manage := find(got, "Roles", "roles.manage")
	if h := manage.Held[0]; len(manage.Held) != 1 || h.Role != "admin" || h.PrincipalType != "entra_group" || h.PrincipalId == nil ||
		h.Scope.Type != "global" || h.How != `via role "admin", assigned to Entra group `+*h.PrincipalId+`, scope global` {
		t.Errorf("roles.manage = %+v", manage)
	}
	if h := find(got, "Users", "users.suspend").Held[0]; !strings.Contains(h.How, `via role "admin" (inherits "helpdesk")`) || !slices.Equal(h.From, []string{"helpdesk"}) {
		t.Errorf("users.suspend = %+v", h)
	}

	// Alice holds nothing, then helpdesk for one cost centre, given to her directly.
	alice := signIn(t, s, "microsoft", "alice")
	if got := read(alice); got.Categories == nil || len(got.Categories) != 0 || got.Note != nil {
		t.Errorf("with no role = %+v", got)
	}
	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-300"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	got = read(alice)
	suspend := find(got, "Users", "users.suspend")
	if h := suspend.Held[0]; len(suspend.Held) != 1 || h.Role != "helpdesk" || h.PrincipalType != "user" || h.PrincipalId != nil ||
		h.Scope.Type != "cost_centres" || h.Scope.Values == nil || !slices.Equal(*h.Scope.Values, []string{"CC-300"}) ||
		h.How != `via role "helpdesk", assigned directly, scope cost centres CC-300` {
		t.Errorf("users.suspend for Alice = %+v", suspend)
	}

	// Roles never count in a GitHub session.
	if got := read(signIn(t, s, "github", "hugo")); len(got.Categories) != 0 || got.Note != nil {
		t.Errorf("a GitHub session = %+v", got)
	}

	// An account outside the admin account rule is told why it holds nothing.
	s.roles.AccountRule = func() (string, error) { return "^adm-", nil }
	if got := read(carol); len(got.Categories) != 0 || got.Note == nil || !strings.Contains(*got.Note, "admin account rule") {
		t.Errorf("outside the admin account rule = %+v", got)
	}
	if got := read(signIn(t, s, "microsoft", "dave")); got.Note != nil {
		t.Errorf("someone with no roles is told about the rule: %q", *got.Note)
	}

	// The emergency admin list is named as such, not as a group or a gift.
	s.roles = roles.New(pool, "dave@firm.example")
	if h := find(read(signIn(t, s, "microsoft", "dave")), "Roles", "roles.manage").Held[0]; h.Role != "admin" || h.PrincipalType != "emergency_list" || h.PrincipalId != nil {
		t.Errorf("from the emergency list = %+v", h)
	}
}

// Issue #81: a role given through a group names the group, not only its id.
func TestMyPermissionsNameTheGroup(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	aliceID := userID(t, pool, "Alice Adams")
	var group string
	if err := pool.QueryRow(t.Context(), `WITH g AS (INSERT INTO groups (name) VALUES ('Desk') RETURNING id),
		m AS (INSERT INTO group_members (group_id, user_id) SELECT g.id, $1 FROM g),
		a AS (INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
			SELECT r.id, 'iglu_group', g.id::text, '{"type":"global"}' FROM g, roles r WHERE r.name = 'auditor')
		SELECT id::text FROM g`, aliceID).Scan(&group); err != nil {
		t.Fatal(err)
	}
	held := func(who *http.Cookie) HeldWay {
		t.Helper()
		got := decode[MyPermissions](t, call(s, http.MethodGet, "/api/me/permissions", who))
		if len(got.Categories) == 0 {
			t.Fatal("no permissions")
		}
		return got.Categories[0].Permissions[0].Held[0]
	}
	if h := held(alice); h.PrincipalName == nil || *h.PrincipalName != "Desk" || h.PrincipalId == nil || *h.PrincipalId != group {
		t.Errorf("an Iglu group = %+v", h)
	}
	// Entra's name for its group, when it gave one.
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(t.Context(), `UPDATE external_groups SET name = 'Iglu Admins' WHERE provider = 'microsoft'
		AND subject IN (SELECT subject FROM identities WHERE user_id = $1)`, userID(t, pool, "Carol Clark")); err != nil {
		t.Fatal(err)
	}
	if h := held(carol); h.PrincipalType != "entra_group" || h.PrincipalName == nil || *h.PrincipalName != "Iglu Admins" {
		t.Errorf("an Entra group = %+v", h)
	}
}

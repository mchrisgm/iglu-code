package roles

import (
	"slices"
	"testing"
)

func TestReachIsWhereAPermissionIsHeld(t *testing.T) {
	held := Permissions{microsoft: true, Grants: []Grant{
		{Permission: "users.read", Scope: Scope{Type: ScopeCostCentres, Values: []string{"CC-200", "CC-100"}}},
		{Permission: "users.read", Scope: Scope{Type: ScopeCostCentres, Values: []string{"CC-200", "CC-300"}}},
		{Permission: "users.read", Scope: Scope{Type: ScopeGroups, GroupIDs: []string{"g"}}},
		{Permission: "users.suspend", Scope: Scope{Type: ScopeCostCentres, Values: []string{"CC-900"}}},
		{Permission: "users.suspend", Scope: Scope{Type: ScopeGlobal}},
	}}
	for _, c := range []struct {
		permission Permission
		everywhere bool
		centres    []string
		groups     int
	}{
		{"users.read", false, []string{"CC-100", "CC-200", "CC-300"}, 1},
		{"users.suspend", true, nil, 0},
		{"roles.read", false, nil, 0},
	} {
		if everywhere, centres, groups := held.Reach(c.permission); everywhere != c.everywhere || !slices.Equal(centres, c.centres) || len(groups) != c.groups {
			t.Errorf("Reach(%s) = %v %v %v, want %v %v and %d group scopes", c.permission, everywhere, centres, groups, c.everywhere, c.centres, c.groups)
		}
	}
	// Roles count only in a session signed in with Microsoft.
	held.microsoft = false
	if everywhere, centres, groups := held.Reach("users.read"); everywhere || centres != nil || groups != nil {
		t.Errorf("Reach in a GitHub session = %v %v", everywhere, centres)
	}
}

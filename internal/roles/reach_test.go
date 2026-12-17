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
	}{
		{"users.read", false, []string{"CC-100", "CC-200", "CC-300"}},
		{"users.suspend", true, nil},
		{"roles.read", false, nil},
	} {
		if everywhere, centres := held.Reach(c.permission); everywhere != c.everywhere || !slices.Equal(centres, c.centres) {
			t.Errorf("Reach(%s) = %v %v, want %v %v", c.permission, everywhere, centres, c.everywhere, c.centres)
		}
	}
	// Roles count only in a session signed in with Microsoft.
	held.microsoft = false
	if everywhere, centres := held.Reach("users.suspend"); everywhere || centres != nil {
		t.Errorf("Reach in a GitHub session = %v %v", everywhere, centres)
	}
}

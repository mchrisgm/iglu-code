package roles

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// specCatalogue is the list of spec §4.1, word for word.
const specCatalogue = `
system.read                  users.read           users.suspend         users.merge         users.preprovision
groups.read                  groups.manage        groups.members.manage
policies.read                policies.propose     changes.approve
roles.read                   roles.manage         roles.assign
catalog.egress.manage        catalog.data.manage  catalog.registries.manage   catalog.templates.manage
catalog.ai.manage            catalog.secrets.manage  catalog.dlp.manage   catalog.projects.manage
data.grants.approve          data.report.read
igloos.read_all              igloos.control       igloos.delete_any     igloos.support_access
igloos.quarantine            igloos.legal_hold    igloos.transfer_any   igloos.export_any
hosting.read_all             hosting.revoke_any   hosting.names.manage  hosting.inspect
ops.live.view                ops.logs.read        ops.logs.read_workspace
ops.freeze                   ops.emergency_stop   ops.queue.manage
alerts.read                  alerts.manage        forensics.export
usage.read_all               budgets.manage       rates.propose
reviews.manage               downloads.approve_any  access_requests.decide
audit.read                   audit.export         command_audit.read    settings.manage
config.export                config.import
barriers.manage              barriers.cross_approve  barriers.exempt   privacy.manage
cluster.manage               backups.manage       upgrades.manage      integrations.manage
learning.manage              learning.report     status.manage
`

// specGlobalOnly is the spec's list of permissions that cannot be scoped.
var specGlobalOnly = []string{"roles.", "config.import", "barriers.", "privacy.manage", "cluster.manage", "backups.manage",
	"upgrades.manage", "integrations.manage", "settings.manage", "catalog.", "changes.approve", "audit.", "command_audit.read",
	"ops.emergency_stop", "ops.freeze", "rates.propose"}

func TestCatalogueIsTheSpecsList(t *testing.T) {
	want := strings.Fields(specCatalogue)
	var got []string
	for _, p := range Catalogue() {
		got = append(got, string(p.Name))
		if p.Description == "" || strings.HasSuffix(p.Description, ".") {
			t.Errorf("%s: description %q, want a sentence without its full stop", p.Name, p.Description)
		}
		if !slices.Contains(Categories(), p.Category) {
			t.Errorf("%s: category %q is not in Categories()", p.Name, p.Category)
		}
		globalOnly := slices.ContainsFunc(specGlobalOnly, func(rule string) bool {
			return string(p.Name) == rule || strings.HasSuffix(rule, ".") && strings.HasPrefix(string(p.Name), rule)
		})
		if p.Scopeable == globalOnly {
			t.Errorf("%s: scopeable = %v, but the spec lists it as global-only = %v", p.Name, p.Scopeable, globalOnly)
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("catalogue = %v\nwant      = %v", got, want)
	}
	if _, ok := Lookup("igloos.quarantine"); !ok {
		t.Error("Lookup does not find igloos.quarantine")
	}
	if _, ok := Lookup("igloos.everything"); ok {
		t.Error("Lookup finds a permission that does not exist")
	}
}

// names lists what a role holds, sorted.
func names(effective map[Permission][]string) []string {
	var out []string
	for p := range effective {
		out = append(out, string(p))
	}
	slices.Sort(out)
	return out
}

func TestBuiltInRolesFollowTheSpecsTree(t *testing.T) {
	set := BuiltIn()
	if err := set.Validate(); err != nil {
		t.Fatalf("the built-in roles are not valid: %v", err)
	}
	for _, name := range []string{"viewer", "auditor", "command_auditor", "helpdesk", "security", "finance", "policy_admin", "approver", "compliance", "privacy_officer", "admin"} {
		if r, ok := set[name]; !ok || !r.Builtin || r.Name != name || r.Description == "" {
			t.Errorf("built-in role %s = %+v, %v", name, r, ok)
		}
	}
	if len(set) != 11 {
		t.Errorf("%d built-in roles, want 11", len(set))
	}

	viewer := strings.Fields("groups.read hosting.read_all igloos.read_all policies.read roles.read system.read users.read")
	if got := names(set.Effective("viewer")); !slices.Equal(got, viewer) {
		t.Errorf("viewer holds %v, want %v", got, viewer)
	}

	// Every permission says which roles it comes from.
	security := set.Effective("security")
	for p, from := range map[Permission]string{"igloos.quarantine": "security", "users.suspend": "helpdesk", "system.read": "viewer"} {
		if got := security[p]; !slices.Equal(got, []string{from}) {
			t.Errorf("security holds %s from %v, want from %s", p, got, from)
		}
	}
	if _, holds := security["roles.manage"]; holds {
		t.Error("security holds roles.manage")
	}

	policyAdmin := set.Effective("policy_admin")
	for _, p := range Catalogue() {
		if _, holds := policyAdmin[p.Name]; strings.HasPrefix(string(p.Name), "catalog.") && !holds {
			t.Errorf("policy_admin lacks %s", p.Name)
		}
	}

	admin := set.Effective("admin")
	// ops.logs.read is admin's own and security's too.
	if got := admin["ops.logs.read"]; !slices.Equal(got, []string{"admin", "security"}) {
		t.Errorf("admin holds ops.logs.read from %v, want from admin and security", got)
	}
	// The spec: "never command_audit.read, barrier or privacy permissions
	// unless separately assigned". The audit permissions belong to auditor,
	// which admin does not inherit.
	var lacks []string
	for _, p := range Catalogue() {
		if _, holds := admin[p.Name]; !holds {
			lacks = append(lacks, string(p.Name))
		}
	}
	want := strings.Fields("audit.export audit.read barriers.cross_approve barriers.exempt barriers.manage command_audit.read data.report.read privacy.manage")
	slices.Sort(lacks)
	if !slices.Equal(lacks, want) {
		t.Errorf("admin lacks %v, want exactly %v", lacks, want)
	}
}

func chain(n int) Set {
	set := Set{}
	for i := 1; i <= n; i++ {
		r := Role{Name: "level" + string(rune('0'+i))}
		if i > 1 {
			r.Parents = []string{"level" + string(rune('0'+i-1))}
		}
		set[r.Name] = r
	}
	return set
}

func TestValidateRefusesWhatTheSpecRefuses(t *testing.T) {
	custom := func(change func(Set)) Set {
		set := BuiltIn()
		set["team_lead"] = Role{Name: "Team lead", Parents: []string{"viewer"}, Permissions: []Permission{"groups.members.manage", "access_requests.decide"}}
		change(set)
		return set
	}
	if err := custom(func(Set) {}).Validate(); err != nil {
		t.Fatalf("a custom role on a built-in parent: %v", err)
	}
	if err := chain(MaxDepth).Validate(); err != nil {
		t.Errorf("a chain of %d levels: %v", MaxDepth, err)
	}

	for name, tc := range map[string]struct {
		set  Set
		want string // part of the message
	}{
		"a cycle is named": {custom(func(s Set) {
			s["a"] = Role{Name: "Alpha", Parents: []string{"b"}}
			s["b"] = Role{Name: "Beta", Parents: []string{"c"}}
			s["c"] = Role{Name: "Gamma", Parents: []string{"a"}}
		}), "Alpha → Beta → Gamma → Alpha"},
		"a role that is its own parent": {custom(func(s Set) {
			s["a"] = Role{Name: "Alpha", Parents: []string{"a"}}
		}), "Alpha → Alpha"},
		"seven levels":      {chain(MaxDepth + 1), "deeper than 6 levels"},
		"an unknown parent": {custom(func(s Set) { s["a"] = Role{Name: "Alpha", Parents: []string{"gone"}} }), `"Alpha" names a parent that does not exist`},
		"an unknown permission": {custom(func(s Set) {
			s["a"] = Role{Name: "Alpha", Permissions: []Permission{"igloos.everything"}}
		}), `"Alpha" has the unknown permission "igloos.everything"`},
		"a nameless role": {custom(func(s Set) { s["a"] = Role{} }), "has no name"},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.set.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Validate = %v, want a message with %q", err, tc.want)
			}
		})
	}
}

func TestEffectiveUnitesSeveralParents(t *testing.T) {
	set := BuiltIn()
	set["steward"] = Role{Name: "Data steward", Parents: []string{"finance", "approver"}, Permissions: []Permission{"data.report.read"}}
	got := set.Effective("steward")
	for p, from := range map[Permission][]string{
		"data.report.read":    {"Data steward"},
		"budgets.manage":      {"finance"},
		"data.grants.approve": {"approver"},
		"system.read":         {"viewer"}, // reached twice, listed once
	} {
		if !slices.Equal(got[p], from) {
			t.Errorf("%s comes from %v, want %v", p, got[p], from)
		}
	}
	if len(set.Effective("nobody")) != 0 {
		t.Error("a role that does not exist holds permissions")
	}
}

// TestPermissionsReferenceIsCurrent fails when docs/roles-and-permissions.md
// no longer matches the code. `make generate` rewrites it.
func TestPermissionsReferenceIsCurrent(t *testing.T) {
	onDisk, err := os.ReadFile("../../docs/roles-and-permissions.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != Reference() {
		t.Error("docs/roles-and-permissions.md is out of date; run `make generate`")
	}
}

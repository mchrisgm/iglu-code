package registry

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The policy fields of spec §5.2 that take plain values (no nested objects).
var specPolicyFields = strings.Fields(`
	igloos.max_igloos igloos.max_running_igloos igloos.max_pr_igloos igloos.cores igloos.memory_mb
	igloos.disk_gb igloos.max_lifetime_days igloos.idle_stop_minutes igloos.allowed_templates
	network.network_mode network.egress_sets network.extra_domains
	features.terminal features.extensions features.extension_allowlist features.file_upload
	features.file_download features.sudo features.docker features.snapshots features.reset
	features.duplicate features.transfer features.export
	audit.command_audit audit.session_recording
	sharing.share_view sharing.share_scope sharing.share_max_days
	hygiene.secret_scanning
	sync.settings_sync sync.dotfiles sync.local_ide
	budget.hard_budget_stop
	packages.package_profiles packages.package_config_locked packages.allow_public_registries
	source.providers source.git_push source.repo_allow_patterns source.pr_environments source.repo_config
	projects.enabled projects.max_projects projects.create_repos projects.repo_locations projects.repo_templates
	projects.naming_rules projects.allowed_visibility projects.collaborators
	workspace.apps workspace.kinds workspace.windows_templates
	gpu.mode gpu.models gpu.max_per_igloo gpu.max_running_hours
	templates.publish_team templates.max_team_templates
	collab.collaboration collab.audience collab.pair_terminal collab.max_minutes
	saving.autosave_interval_hours saving.save_points_max saving.archive_after_days saving.archive_retention_days saving.vm_ram_snapshots
	jobs.jobs jobs.max_concurrent_jobs jobs.max_job_runtime_hours jobs.max_schedules
	hosting.enabled hosting.site_types hosting.managed_processes hosting.max_exposure hosting.audience hosting.audience_groups
	hosting.max_sites hosting.keep_awake hosting.wake_on_request hosting.naming_rule hosting.local_forward
	ai.ai_providers ai.mcp ai.mcp_logs
	secrets.secret_names secrets.personal secrets.max_personal`)

// specDefaults are the policy fields whose default the spec names, which may
// then grant something.
var specDefaults = map[string]bool{"collab.max_minutes": true, "runtimes.auto_patch": true, "learning.practice_igloos": true, "learning.nudges": true}

func TestTheSpecsPlainPolicyFieldsAreDeclared(t *testing.T) {
	for _, key := range specPolicyFields {
		d, ok := Lookup(key)
		if !ok {
			t.Errorf("%s is not in the registry", key)
			continue
		}
		if !slices.Contains(d.Scopes, ScopePolicy) {
			t.Errorf("%s has no policy scope", key)
		}
	}
}

// Each merge rule works on one kind of value (spec §5.3): a rule on the wrong
// type would merge nonsense.
func TestPolicyMergeRulesFitTheirType(t *testing.T) {
	fits := map[Merge][]Type{
		MergeOr: {TypeBool}, MergeAnd: {TypeBool},
		MergeMax: {TypeInt, TypeNumber, TypeDuration}, MergeMin: {TypeInt, TypeNumber, TypeDuration},
		MergeUnion: {TypeList}, MergeIntersect: {TypeList},
		MergeMostPermissive: {TypeEnum}, MergeLeastPermissive: {TypeEnum},
		MergeStrictest: {TypeEnum, TypeBool},
		MergeFieldwise: {TypeObject}, MergePreference: {TypeEnum, TypeString, TypeObject},
	}
	for _, d := range All() {
		if d.Merge == "" {
			continue
		}
		if !slices.Contains(fits[d.Merge], d.Type) {
			t.Errorf("%s: merge %s does not fit type %s", d.Key, d.Merge, d.Type)
		}
		if d.ZeroIsUnlimited && d.Merge != MergeMax && d.Merge != MergeMin {
			t.Errorf("%s: zero-means-unlimited needs merge max or min, got %s", d.Key, d.Merge)
		}
		if d.EmptyMeansAll && d.Merge != MergeUnion {
			t.Errorf("%s: empty-means-all needs merge union, got %s", d.Key, d.Merge)
		}
	}
}

// Requirements (spec §5.3) merge to the strictest value and are advisory or hard
// like any field; the ones the spec names must say so.
func TestRequirementsMergeToTheStrictest(t *testing.T) {
	for _, key := range []string{"audit.command_audit", "audit.session_recording", "hygiene.secret_scanning", "ai.mcp_logs"} {
		if d, _ := Lookup(key); d.Merge != MergeStrictest {
			t.Errorf("%s: merge = %q, want strictest", key, d.Merge)
		}
	}
}

// A policy field's default is what a person gets from no policy at all, so it
// grants nothing: off, none, zero, empty (spec §5.1: Everyone starts with no access).
func TestPolicyFieldDefaultsGrantNothing(t *testing.T) {
	for _, d := range All() {
		// Requirements (strictest, or min where smaller is stricter) and
		// preferences impose or suggest rather than grant.
		if !slices.Contains(d.Scopes, ScopePolicy) || specDefaults[d.Key] ||
			slices.Contains([]Merge{MergeStrictest, MergeMin, MergePreference}, d.Merge) {
			continue
		}
		var ok bool
		switch v := d.Default.(type) {
		case bool:
			ok = !v
		case int:
			ok = v == 0 && !d.ZeroIsUnlimited || d.ZeroIsUnlimited && v > 0
		case string:
			ok = len(d.Allowed) > 0 && v == d.Allowed[0]
		case map[string]any:
			ok = len(v) == 0
		case []map[string]any:
			ok = len(v) == 0
		case []string:
			// Where empty means "all" (repo patterns), another field grants
			// first (the providers), so empty still opens nothing alone.
			ok = len(v) == 0
		}
		if !ok {
			t.Errorf("%s: default %v grants something", d.Key, d.Default)
		}
	}
}

// The README's hard-versus-advisory table (spec §5.6) is generated from the registry.
func TestReadmeControlTableIsCurrent(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	table := ControlTable()
	for _, key := range specPolicyFields {
		if !strings.Contains(table, "`"+key+"`") {
			t.Errorf("the control table lacks %s", key)
		}
	}
	if !strings.Contains(string(readme), table) {
		t.Error("README.md's control table is out of date; run `make generate`")
	}
}

// The §5.2 policy fields whose values are objects, maps, lists of objects or
// preferences (row 11e3a).
var specObjectFields = strings.Fields(`
	workspace.default_app workspace.vm_sizes hosting.ports hosting.max_days
	runtimes.allowed runtimes.defaults runtimes.auto_patch code_quality.profile code_quality.mode
	backup.schedule backup.retention
	learning.required_tutorials learning.recert_days learning.practice_igloos learning.nudges`)

func TestTheSpecsObjectPolicyFieldsAreDeclared(t *testing.T) {
	for _, key := range specObjectFields {
		if d, ok := Lookup(key); !ok || !slices.Contains(d.Scopes, ScopePolicy) {
			t.Errorf("%s is not a policy field in the registry", key)
		}
	}
}

// An object's parts merge by their own rules (spec §5.3: "nested objects merge
// field by field"), so each part is declared like a field.
func TestObjectPartsAreDeclaredLikeFields(t *testing.T) {
	for _, d := range All() {
		var parts []Definition
		parts = append(parts, d.Fields...)
		if d.Values != nil {
			parts = append(parts, *d.Values)
		}
		if d.Item != nil {
			parts = append(parts, d.Item.Fields...)
		}
		if d.Type == TypeObject && len(d.Fields) == 0 && d.Values == nil {
			t.Errorf("%s: an object needs its fields or its value type", d.Key)
		}
		if d.Type == TypeList && d.Elem == TypeObject && d.Item == nil {
			t.Errorf("%s: a list of objects needs its item", d.Key)
		}
		for _, p := range parts {
			if p.Key == "" || p.Label == "" || p.Type == "" || p.Merge == "" {
				t.Errorf("%s: part %q needs a key, label, type and merge rule", d.Key, p.Key)
			}
		}
	}
}

func TestObjectValuesAreValidated(t *testing.T) {
	retention, _ := Lookup("backup.retention")
	allowed, _ := Lookup("runtimes.allowed")
	tutorials, _ := Lookup("learning.required_tutorials")
	ports, _ := Lookup("hosting.ports")
	for _, c := range []struct {
		d    Definition
		raw  string
		good bool
	}{
		{retention, `{"keep_daily":7,"keep_weekly":4}`, true},
		{retention, `{"keep_daily":-1}`, false},
		{retention, `{"keep_yearly":1}`, false},
		{retention, `[1]`, false},
		{allowed, `{"python":["3.12.*","3.13.*"],"r":["4.4.*"]}`, true},
		{allowed, `{"Python 3":["3.12"]}`, false},
		{allowed, `{"python":"3.12"}`, false},
		{tutorials, `[{"id":"handling-firm-data","due_days":14}]`, true},
		{tutorials, `[{"id":"handling-firm-data","due_days":"soon"}]`, false},
		{tutorials, `[{"due_days":14}]`, false},
		{ports, `["1024-65535","8888"]`, true},
		{ports, `["80-"]`, false},
		{ports, `["70000"]`, false},
	} {
		if err := c.d.Validate(json.RawMessage(c.raw)); (err == nil) != c.good {
			t.Errorf("%s: Validate(%s) = %v, want accepted %v", c.d.Key, c.raw, err, c.good)
		}
	}
}

// The reference names an object's parts, so admins can write its value.
func TestReferenceDescribesObjectParts(t *testing.T) {
	ref := Reference()
	for _, want := range []string{
		"| Type | object: keep_daily (int, min 0, merge max); keep_weekly",
		"| Type | object of language name → list of string (merge union)",
		"| Type | list of object: id (string",
	} {
		if !strings.Contains(ref, want) {
			t.Errorf("reference lacks %q", want)
		}
	}
}

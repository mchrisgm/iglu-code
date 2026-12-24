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
	templates.publish_team templates.max_team_templates templates.naming_rule templates.require_tutorials
	collab.collaboration collab.audience collab.pair_terminal collab.max_minutes collab.require_tutorials
	saving.autosave_interval_hours saving.save_points_max saving.archive_after_days saving.archive_retention_days saving.vm_ram_snapshots
	jobs.jobs jobs.max_concurrent_jobs jobs.max_job_runtime_hours jobs.max_schedules
	hosting.enabled hosting.site_types hosting.managed_processes hosting.max_exposure hosting.audience hosting.audience_groups
	hosting.max_sites hosting.keep_awake hosting.wake_on_request hosting.naming_rule hosting.local_forward
	ai.ai_providers ai.mcp ai.mcp_logs
	secrets.secret_names secrets.personal secrets.max_personal`)

// specDefaults are the policy fields whose default the spec names, which may
// then grant something. defaults.pr_size only makes a suggestion smaller (§11.2),
// and an igloo is a container unless a policy says otherwise (§12.18). A person
// may always undo their own work unless a policy says otherwise (D-949).
var specDefaults = map[string]bool{"workspace.kinds": true, "defaults.pr_size": true, "collab.max_minutes": true, "runtimes.auto_patch": true, "learning.practice_igloos": true, "learning.nudges": true, "learning.samples": true, "features.download_approval": true, "features.snapshots": true, "features.reset": true}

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
		MergeFieldwise: {TypeObject}, MergeRules: {TypeList}, MergePreference: {TypeEnum, TypeString, TypeObject},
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
	for _, key := range []string{"audit.command_audit", "audit.session_recording", "hygiene.secret_scanning"} {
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
			if p.Key == "" || p.Label == "" || p.Type == "" || p.Merge == "" && d.Merge != MergeRules {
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

// Data access rules (§8.3) and download approval (§16.1), row 11e3b.
func TestDataAccessAndDownloadApprovalAreDeclared(t *testing.T) {
	for _, key := range []string{"data.data_access", "data.data_access_restrict", "data.download_from_drives", "features.download_approval"} {
		if d, ok := Lookup(key); !ok || !slices.Contains(d.Scopes, ScopePolicy) {
			t.Errorf("%s is not a policy field in the registry", key)
		}
	}
	// Rules are kept apart per source, not merged into one (§8.3).
	if d, _ := Lookup("data.data_access"); d.Merge != MergeRules {
		t.Errorf("data.data_access: merge = %q, want rules", d.Merge)
	}
	// Restrict entries exist only in restrict policies: no global value, no override.
	if d, _ := Lookup("data.data_access_restrict"); !slices.Equal(d.Scopes, []Scope{ScopePolicy}) {
		t.Errorf("data.data_access_restrict: scopes = %v, want policy only", d.Scopes)
	}
	approval, _ := Lookup("features.download_approval")
	for part, merge := range map[string]Merge{"approvers": MergeUnion, "min_approvals": MergeStrictest, "self_approve_below_kb": MergeMin, "blocked_extensions": MergeStrictest, "dlp_scan": MergeStrictest} {
		i := slices.IndexFunc(approval.Fields, func(f Definition) bool { return f.Key == part })
		if i < 0 || approval.Fields[i].Merge != merge {
			t.Errorf("download_approval.%s: want merge %s", part, merge)
		}
	}
}

func TestDataAccessValuesAreValidated(t *testing.T) {
	grant, _ := Lookup("data.data_access")
	restrict, _ := Lookup("data.data_access_restrict")
	approval, _ := Lookup("features.download_approval")
	for _, c := range []struct {
		d    Definition
		raw  string
		good bool
	}{
		{grant, `[{"source":"slug:trades-uat","mode":"read","auth_mode":"service","requires_approval":"none","max_grant_days":90,"auto_attach":false,"subpaths":["\\Research\\Shared"],
			"conditions":{"templates":["python-data"],"network_modes":["none","allowlist"],"max_file_download":"approval","require_command_audit":false,"hours":"Mon-Fri 07:00-20:00","max_attached_igloos":1,"max_site_exposure":"iglu_users","require_tutorials":["data-handling"]}}]`, true},
		{grant, `[{"source":"env:uat&class:internal","mode":"read_write"}]`, true},
		{grant, `[{"source":"tag:market-data&type:postgres","mode":"read"}]`, true},
		{grant, `[{"mode":"read"}]`, false},                        // no source
		{grant, `[{"source":"trades-uat","mode":"read"}]`, false},  // no selector term
		{grant, `[{"source":"owner:carol","mode":"read"}]`, false}, // unknown term
		{grant, `[{"source":"slug:a&","mode":"read"}]`, false},     // empty term
		{grant, `[{"source":"slug:a","mode":"write"}]`, false},     // unknown mode
		{grant, `[{"source":"slug:a","conditions":{"network_modes":["lan"]}}]`, false},
		{grant, `[{"source":"slug:a","conditions":{"hours":"whenever"}}]`, false},
		{grant, `[{"source":"slug:a","conditions":{"colour":"blue"}}]`, false},
		{restrict, `[{"source":"class:restricted","max_mode":"read","force_approval":"owner_and_manager","conditions":{"network_modes":["none"],"max_file_download":"off"}}]`, true},
		{restrict, `[{"source":"class:restricted","mode":"read"}]`, false}, // grant parts don't belong here
		{approval, `{"approvers":["group_owners","line_manager","role:helpdesk","group:3f1c9a2e-0b7d-4e1a-9c55-8a2b6d4e7f10","user:dave@firm.example"],"min_approvals":2,"self_approve_below_kb":0,"max_file_mb":50,"allowed_extensions":[".csv"],"blocked_extensions":[".pem"],"dlp_scan":"secrets_and_patterns","dlp_patterns":["isin"],"justification_required":true,"link_expiry_hours":24,"link_max_uses":1,"notify_owner_on_download":false}`, true},
		{approval, `{"min_approvals":3}`, false},
		{approval, `{"approvers":["everyone"]}`, false},
		{approval, `{"blocked_extensions":["pem"]}`, false},
		{approval, `{"dlp_scan":"all"}`, false},
	} {
		if err := c.d.Validate(json.RawMessage(c.raw)); (err == nil) != c.good {
			t.Errorf("%s: Validate(%s) = %v, want accepted %v", c.d.Key, c.raw, err, c.good)
		}
	}
	// The spec's own default for download approval passes its validator.
	raw, _ := json.Marshal(approval.Default)
	if err := approval.Validate(raw); err != nil {
		t.Errorf("download_approval default: %v", err)
	}
}

// The defaults block (§5.2) pre-selects values in the new-igloo dialog: one
// part for each field the dialog picks, checked like that field.
func TestDefaultsBlockCoversTheDialogsFields(t *testing.T) {
	d, ok := Lookup("defaults.dialog")
	if !ok || d.Type != TypeObject || d.Merge != MergeFieldwise {
		t.Fatalf("defaults.dialog = %+v", d)
	}
	if size, _ := Lookup("defaults.pr_size"); len(size.Fields) != 3 || size.Fields[0].Merge != MergePreference {
		t.Errorf("defaults.pr_size = %+v, want the three parts of a size", size)
	}
	var want []string
	for _, f := range All() {
		// Data access rules are not values to pre-select; the dialog picks sources.
		if slices.Contains(f.Scopes, ScopeIgloo) && f.Key != d.Key && f.Merge != MergeRules {
			want = append(want, f.Key)
		}
	}
	var got []string
	for _, p := range d.Fields {
		got = append(got, p.Key)
		if p.Merge != MergePreference {
			t.Errorf("defaults part %s: merge %s, want preference", p.Key, p.Merge)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("defaults parts = %v, want the dialog's fields %v", got, want)
	}
	for _, c := range []struct {
		raw  string
		good bool
	}{
		{`{"igloos.cores":2,"network.network_mode":"allowlist","workspace.apps":["vscode"]}`, true},
		{`{}`, true},
		{`{"igloos.cores":-1}`, false},
		{`{"network.network_mode":"wide"}`, false},
		{`{"igloos.max_igloos":3}`, false}, // not chosen in the dialog
	} {
		if err := d.Validate(json.RawMessage(c.raw)); (err == nil) != c.good {
			t.Errorf("Validate(%s) = %v, want accepted %v", c.raw, err, c.good)
		}
	}
}

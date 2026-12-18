package registry

import (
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
var specDefaults = map[string]bool{"collab.max_minutes": true}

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
	}
	for _, d := range All() {
		if d.Merge == "" {
			continue
		}
		if !slices.Contains(fits[d.Merge], d.Type) {
			t.Errorf("%s: merge %s does not fit type %s", d.Key, d.Merge, d.Type)
		}
		if d.ZeroIsUnlimited && d.Merge != MergeMax {
			t.Errorf("%s: zero-means-unlimited needs merge max, got %s", d.Key, d.Merge)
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
		if !slices.Contains(d.Scopes, ScopePolicy) || d.Merge == MergeStrictest || specDefaults[d.Key] {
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

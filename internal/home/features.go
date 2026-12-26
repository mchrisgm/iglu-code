package home

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ErrNoFeature means that a switch was named which does not exist.
var ErrNoFeature = errors.New("home: there is no such feature")

// Feature is a switch in the first start and in Home settings (§46.1). All of
// them are on until the owner switches one off.
type Feature struct {
	ID, Group, Name, Help string
	// on sets the policy fields that the feature needs.
	on func(c catalogues, fields map[string]any)
	// needs says what is missing before the feature works, if anything is.
	needs func(c catalogues) string
}

type catalogues store.HomeCataloguesRow

// Features are the switches, group by group, in the order they are shown.
var Features = []Feature{
	{ID: "jupyterlab", Group: "Apps", Name: "JupyterLab", Help: "Notebooks in the browser.",
		on: func(_ catalogues, f map[string]any) { extend(f, "workspace.apps", "jupyterlab") }},
	{ID: "rstudio", Group: "Apps", Name: "RStudio", Help: "R in the browser.",
		on: func(_ catalogues, f map[string]any) { extend(f, "workspace.apps", "rstudio") },
		needs: func(c catalogues) string {
			if slices.Contains(c.Runtimes, "r") {
				return ""
			}
			return "a version of R"
		}},
	{ID: "local_editor", Group: "Apps", Name: "Your own editor", Help: "VS Code on your laptop works in an igloo over SSH, and an igloo's ports open on your laptop.",
		on: func(_ catalogues, f map[string]any) {
			f["sync.local_ide"], f["hosting.local_forward"] = "ssh_gateway", true
		}},
	{ID: "extensions", Group: "Apps", Name: "Any extension", Help: "Install editor extensions from the marketplace.",
		on: func(_ catalogues, f map[string]any) { f["features.extensions"] = "marketplace" }},

	{ID: "sudo", Group: "Igloos", Name: "Administrator rights", Help: "Use sudo to install and change anything inside an igloo.",
		on: func(_ catalogues, f map[string]any) { f["features.sudo"] = true }},
	{ID: "docker", Group: "Igloos", Name: "Docker", Help: "Run containers inside an igloo.",
		on: func(_ catalogues, f map[string]any) { f["features.docker"] = true }},
	{ID: "vms", Group: "Igloos", Name: "Virtual machines", Help: "Igloos that are whole computers, with Linux or a Windows desktop.",
		on: func(c catalogues, f map[string]any) {
			extend(f, "workspace.kinds", "vm_linux", "vm_windows")
			extend(f, "workspace.apps", "desktop")
			extend(f, "igloos.allowed_templates", c.LinuxVms...)
			extend(f, "workspace.windows_templates", c.WindowsVms...)
			f["saving.vm_ram_snapshots"] = true
		},
		needs: func(c catalogues) string {
			if len(c.LinuxVms)+len(c.WindowsVms) > 0 {
				return ""
			}
			return "a template for a virtual machine"
		}},
	{ID: "gpus", Group: "Igloos", Name: "Graphics cards", Help: "Give an igloo a graphics card of your server.",
		on: func(c catalogues, f map[string]any) {
			f["gpu.mode"], f["gpu.models"], f["gpu.max_per_igloo"] = "dedicated", []string{"*"}, max(1, c.Gpus)
		},
		needs: func(c catalogues) string {
			if c.Gpus > 0 {
				return ""
			}
			return "a graphics card in your server"
		}},
	{ID: "idle_stop", Group: "Igloos", Name: "Stop idle igloos", Help: "An igloo that nobody used for two hours is saved and stopped, which frees its memory.",
		on: func(_ catalogues, f map[string]any) { f["igloos.idle_stop_minutes"] = 120 }},

	{ID: "github", Group: "Work", Name: "GitHub", Help: "Clone, push, review pull requests and make new repositories.",
		on: func(c catalogues, f map[string]any) {
			f["source.providers"], f["source.git_push"], f["source.repo_config"] = []string{"azure_devops", "github"}, true, "trusted_only"
			f["source.pr_environments"], f["igloos.max_pr_igloos"] = true, plenty
			f["projects.enabled"], f["projects.max_projects"], f["projects.create_repos"] = true, plenty, true
			f["projects.repo_locations"], f["projects.repo_templates"] = c.RepoLocations, c.RepoTemplates
			f["projects.allowed_visibility"], f["projects.collaborators"] = "internal", true
		}},
	{ID: "websites", Group: "Work", Name: "Websites", Help: "Open a site or an app that runs in an igloo at an address of its own.",
		on: func(_ catalogues, f map[string]any) {
			f["hosting.enabled"], f["hosting.max_sites"] = true, plenty
			f["hosting.site_types"] = []string{"live_port", "static_live", "static_snapshot"}
			f["hosting.ports"], f["hosting.managed_processes"] = []string{"1024-65535"}, true
			f["hosting.keep_awake"], f["hosting.wake_on_request"] = "always_on", true
		}},
	{ID: "jobs", Group: "Work", Name: "Jobs", Help: "Run a command in an igloo now or on a schedule.",
		on: func(_ catalogues, f map[string]any) {
			f["jobs.jobs"], f["jobs.max_concurrent_jobs"], f["jobs.max_schedules"] = "scheduled", 10, plenty
			f["jobs.max_job_runtime_hours"] = 7 * 24
		}},
	{ID: "ai", Group: "Work", Name: "AI assistants", Help: "Assistants inside igloos, and Iglu for the assistants on your laptop, which work in it as you once you connect them.",
		on: func(c catalogues, f map[string]any) {
			f["ai.ai_providers"], f["ai.mcp"], f["ai.mcp_logs"] = c.AiProviders, "full", true
		}},
	{ID: "data", Group: "Work", Name: "Network drives and databases", Help: "Attach a NAS, a database or an online service to an igloo.",
		on: func(c catalogues, f map[string]any) {
			rules := []map[string]any{}
			for _, source := range c.DataSources {
				slug, signIn, _ := strings.Cut(source, ":")
				for _, mode := range []string{"read_write", "read"} {
					rules = append(rules, map[string]any{"source": "slug:" + slug, "mode": mode, "auth_mode": signIn})
				}
			}
			f["data.data_access"], f["data.download_from_drives"] = rules, true
		}},

	{ID: "internet", Group: "Safety", Name: "Internet access", Help: "Igloos may open any address. Without it they reach only GitHub, package registries and what you attach.",
		on: func(_ catalogues, f map[string]any) { f["network.network_mode"] = "open" }},
	{ID: "saving", Group: "Safety", Name: "Autosave and save points", Help: "Igloos are saved every four hours, and you can go back to an earlier state.",
		on: func(_ catalogues, f map[string]any) {
			f["features.snapshots"], f["saving.autosave_interval_hours"], f["saving.save_points_max"] = true, 4, 20
		}},
	{ID: "backups", Group: "Safety", Name: "Igloo backups", Help: "Every night Proxmox backs your igloos up to its backup storage.",
		on: func(_ catalogues, f map[string]any) {
			f["backup.schedule"], f["backup.retention"] = "daily", map[string]any{"keep_daily": 7, "keep_weekly": 4, "keep_monthly": 3}
		},
		needs: func(c catalogues) string {
			if c.BackupStorage {
				return ""
			}
			return "a backup storage"
		}},
	{ID: "secret_check", Group: "Safety", Name: "Secret check", Help: "A warning when a commit holds a password or a key.",
		on: func(_ catalogues, f map[string]any) { f["hygiene.secret_scanning"] = "warn" }},

	{ID: "tips", Group: "Help", Name: "Tutorials and tips", Help: "Short lessons, practice igloos and a tip when you meet something new.",
		on: func(_ catalogues, f map[string]any) {
			f["learning.practice_igloos"], f["learning.nudges"], f["learning.samples"] = true, true, true
		}},
}

// plenty is a limit that one person does not reach. The server's own size is
// what limits them.
const plenty = 100

// publicRegistries are the domains that packages come from. An igloo without
// Internet access still reaches them.
func publicRegistries() []string {
	def, _ := registry.Lookup("network.public_registry_domains")
	domains, _ := def.Default.([]string)
	return domains
}

// extend adds values to a field that lists what is allowed.
func extend(fields map[string]any, key string, values ...string) {
	now, _ := fields[key].([]string)
	fields[key] = append(slices.Clone(now), values...)
}

// homeFields are the fields of the "Home" policy: all that the owner may do,
// without the features that are off.
func homeFields(c catalogues, off []string) map[string]any {
	size := func(largest int64, unknown int64) int64 {
		if largest > 0 {
			return largest
		}
		return unknown // until the server was looked at for the first time
	}
	cores, memory, disk := size(int64(c.Cores), 4), size(c.MemoryMb, 8192), size(c.StorageGb, 100)
	runtimes := map[string]any{}
	for _, lang := range c.Runtimes {
		runtimes[lang] = []string{"*"}
	}
	fields := map[string]any{
		"igloos.max_igloos": plenty, "igloos.max_running_igloos": plenty, "igloos.max_pr_igloos": 0,
		"igloos.cores": cores, "igloos.memory_mb": memory, "igloos.disk_gb": disk,
		"workspace.vm_sizes":          map[string]any{"cores": cores, "memory_mb": memory, "disk_gb": disk},
		"igloos.max_lifetime_days":    0,
		"igloos.idle_stop_minutes":    0,
		"igloos.allowed_templates":    slices.Clone(c.Containers),
		"workspace.kinds":             []string{"lxc"},
		"workspace.apps":              []string{"vscode", "terminal"},
		"workspace.default_app":       "vscode",
		"defaults.dialog":             map[string]any{"igloos.cores": min(cores, 2), "igloos.memory_mb": min(memory, 4096), "igloos.disk_gb": min(disk, 30)},
		"workspace.windows_templates": []string{},

		"features.terminal": true, "features.reset": true, "features.file_upload": "on", "features.file_download": "on",
		"features.duplicate": "admin_only", "features.export": "admin_only",
		"sync.settings_sync": true, "sync.dotfiles": true,
		"saving.archive_after_days": 0, "saving.archive_retention_days": 0,
		"network.egress_sets": c.EgressSets, "packages.package_profiles": c.PackageProfiles, "packages.allow_public_registries": true,
		"runtimes.allowed": runtimes, "runtimes.auto_patch": true,
		"secrets.secret_names": []string{"*"}, "secrets.personal": true, "secrets.max_personal": plenty,

		// What the features switch, as it is while they are off.
		"sync.local_ide": "off", "hosting.local_forward": false, "features.extensions": "none",
		"features.sudo": false, "features.docker": false, "saving.vm_ram_snapshots": false,
		"gpu.mode": "none", "gpu.models": []string{}, "gpu.max_per_igloo": 0,
		"source.providers": []string{}, "source.git_push": false, "source.repo_config": "off", "source.pr_environments": false,
		"projects.enabled": false, "projects.max_projects": 0, "projects.create_repos": false, "projects.repo_locations": []string{},
		"projects.repo_templates": []string{}, "projects.allowed_visibility": "private", "projects.collaborators": false,
		"hosting.enabled": false, "hosting.max_sites": 0, "hosting.site_types": []string{}, "hosting.ports": []string{},
		"hosting.managed_processes": false, "hosting.keep_awake": "off", "hosting.wake_on_request": false,
		"jobs.jobs": "off", "jobs.max_concurrent_jobs": 0, "jobs.max_schedules": 0, "jobs.max_job_runtime_hours": 0,
		"ai.ai_providers": []string{}, "ai.mcp": "off", "ai.mcp_logs": false,
		"data.data_access": []map[string]any{}, "data.download_from_drives": false,
		"network.network_mode": "allowlist", "network.extra_domains": publicRegistries(),
		"features.snapshots": false, "saving.autosave_interval_hours": 0, "saving.save_points_max": 0,
		"backup.schedule": "off", "backup.retention": map[string]any{},
		"hygiene.secret_scanning":  "off",
		"learning.practice_igloos": false, "learning.nudges": false, "learning.samples": false,
	}
	for _, feature := range Features {
		if !slices.Contains(off, feature.ID) {
			feature.on(c, fields)
		}
	}
	return fields
}

// leftAtDefault are the policy fields that the "Home" policy does not set, and
// why: a rule of a firm, or something for more than one person.
var leftAtDefault = map[string]string{
	"learning.required_tutorials":  "nobody is told what to learn at home",
	"learning.recert_days":         "nobody is told what to learn at home",
	"igloos.naming_rule":           "any name",
	"hosting.naming_rule":          "any name",
	"templates.naming_rule":        "any name",
	"projects.naming_rules":        "any name",
	"features.extension_allowlist": "any extension or none",
	"source.repo_allow_patterns":   "empty is every repository",

	"features.transfer": "other people", "sharing.share_view": "other people", "sharing.share_scope": "other people",
	"sharing.share_max_days": "other people", "collab.collaboration": "other people", "collab.audience": "other people",
	"collab.pair_terminal": "other people", "collab.max_minutes": "other people", "collab.require_tutorials": "other people",
	"templates.publish_team": "other people", "templates.max_team_templates": "other people", "templates.require_tutorials": "other people",
	"hosting.max_exposure": "other people", "hosting.audience": "other people", "hosting.audience_groups": "other people",
	"hosting.max_days": "no end", "hosting.require_tutorials": "other people",

	"features.download_approval":     "downloads need no approval",
	"data.data_access_restrict":      "only in a policy that restricts",
	"audit.command_audit":            "nobody watches at home",
	"audit.session_recording":        "nobody watches at home",
	"budget.hard_budget_stop":        "no budgets",
	"packages.package_config_locked": "the owner may change it",
	"gpu.max_running_hours":          "0 is no limit",
	"runtimes.defaults":              "the newest",
	"upgrades.release_channel":       "features that are ready",
	"code_quality.profile":           "a firm's own rules",
	"code_quality.mode":              "a firm's own rules",
	"defaults.pr_size":               "as other igloos",
}

// CheckFeatures refuses the names of switches that do not exist.
func CheckFeatures(off []string) error {
	for _, id := range off {
		if !slices.ContainsFunc(Features, func(f Feature) bool { return f.ID == id }) {
			return fmt.Errorf("%w: %q", ErrNoFeature, id)
		}
	}
	return nil
}

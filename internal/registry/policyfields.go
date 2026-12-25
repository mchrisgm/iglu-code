package registry

import "slices"

// Policy fields (spec §5.2): what groups' policies grant or restrict. Each also
// has a global value, the firm-wide starting point before any policy, and a
// per-person override; the ones chosen in the new-igloo dialog have igloo scope
// too. Defaults grant nothing, since a person with no policy has no access
// (spec §5.1). Fields whose values are nested objects (data access rules,
// download approval, runtimes and the like) are declared with the object
// validator they need.

// policy declares a policy field with the scopes every policy field shares.
func policy(d Definition) Definition {
	d.Scopes = append([]Scope{ScopeGlobal, ScopePolicy, ScopeUserOverride}, d.Scopes...)
	if d.Restart == "" {
		d.Restart = RestartNone
	}
	d.Since = "0.1.0"
	return d
}

var igloo = []Scope{ScopeIgloo}

var policyFields = []Definition{
	// Igloos: counts, size, lifetime and templates.
	policy(Definition{Key: "igloos.max_igloos", Label: "Igloos per person", Help: "How many igloos a person may have, running and saved together.",
		Type: TypeInt, Default: 0, Min: zero, Category: "igloos_resources", Subcategory: "Counts", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "igloos.max_running_igloos", Label: "Running igloos per person", Help: "How many of a person's igloos may run at the same time.",
		Type: TypeInt, Default: 0, Min: zero, Category: "igloos_resources", Subcategory: "Counts", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "igloos.max_pr_igloos", Label: "Pull request igloos per person", Help: "How many igloos a person may have for reviewing pull requests, on top of their other igloos.",
		Type: TypeInt, Default: 0, Min: zero, Category: "igloos_resources", Subcategory: "Counts", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "igloos.cores", Label: "Cores per igloo", Help: "The most CPU cores one igloo may have.",
		Type: TypeInt, Default: 0, Min: zero, Category: "igloos_resources", Subcategory: "Size", Merge: MergeMax, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "igloos.memory_mb", Label: "Memory per igloo", Help: "The most memory one igloo may have.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "MB", Category: "igloos_resources", Subcategory: "Size", Merge: MergeMax, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "igloos.disk_gb", Label: "Disk per igloo", Help: "The largest disk one igloo may have.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "GB", Category: "igloos_resources", Subcategory: "Size", Merge: MergeMax, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "igloos.max_lifetime_days", Label: "Igloo lifetime", Help: "How long an igloo may run after it is made. A day before the end its owner is warned; at the end Iglu saves it and stops it, and it cannot start again. 0 means no limit.",
		Type: TypeInt, Default: 30, Min: zero, Unit: "days", ZeroIsUnlimited: true, Category: "igloos_resources", Subcategory: "Lifetime", Merge: MergeMax, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "igloos.idle_stop_minutes", Label: "Stop when idle after", Help: "How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle.",
		Type: TypeInt, Default: 60, Min: zero, Unit: "minutes", ZeroIsUnlimited: true, Category: "igloos_resources", Subcategory: "Lifetime", Merge: MergeMax, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "igloos.naming_rule", Label: "Igloo naming rules", Help: "The naming rules new igloo names follow, by rule ID. A name must follow one of them; the first names new igloos. None means any valid name.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "igloos_resources", Subcategory: "Templates", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "igloos.allowed_templates", Label: "Templates", Help: "The templates igloos may be made from, by template ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "igloos_resources", Subcategory: "Templates", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),

	// Network.
	policy(Definition{Key: "network.network_mode", Label: "Network access", Help: "What an igloo may reach outside Iglu: nothing, only the allowed egress sets and domains, or the open internet.",
		Type: TypeEnum, Allowed: []string{"none", "allowlist", "open"}, Default: "none", Category: "network_egress", Subcategory: "Egress", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "network.egress_sets", Label: "Egress sets", Help: "The named sets of destinations an igloo may reach in allowlist mode, by egress set ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "network_egress", Subcategory: "Egress", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "network.extra_domains", Label: "Extra domains", Help: "Further domains an igloo may reach in allowlist mode.",
		Type: TypeList, Elem: TypeDomain, Default: []string{}, Category: "network_egress", Subcategory: "Egress", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),

	// Features of the workspace.
	policy(Definition{Key: "features.terminal", Label: "Terminal", Help: "Whether the terminal is shown in the editor.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlAdvisory, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.extensions", Label: "Editor extensions", Help: "Which editor extensions may be installed: none, those on the allowlist, or any from the marketplace.",
		Type: TypeEnum, Allowed: []string{"none", "allowlist", "marketplace"}, Default: "none", Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeMostPermissive, Control: ControlAdvisory, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.extension_allowlist", Label: "Extension allowlist", Help: "The extensions that may be installed in allowlist mode, by extension ID such as ms-python.python.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeUnion, Control: ControlAdvisory, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.sudo", Label: "Administrator rights in the igloo", Help: "Whether the person may run commands as root (sudo) inside their igloo. In a Windows igloo it rules out data sources that sign in with a shared account, for good.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.docker", Label: "Docker", Help: "Whether containers may run inside the igloo (nesting on the hypervisor).",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.snapshots", Label: "Save points", Help: "Whether the person may take save points of their igloo and go back to them. How many they may keep is a setting of its own.",
		Type: TypeBool, Default: true, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.reset", Label: "Reset", Help: "Whether the person may reset their igloo to its template.",
		Type: TypeBool, Default: true, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.file_upload", Label: "File upload", Help: "Whether files may be uploaded into an igloo from the browser.",
		Type: TypeEnum, Allowed: []string{"off", "on"}, Default: "off", Category: "files_downloads", Subcategory: "Transfers", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.file_download", Label: "File download", Help: "Whether files may be downloaded from an igloo: never, after approval, or freely.",
		Type: TypeEnum, Allowed: []string{"off", "approval", "on"}, Default: "off", Category: "files_downloads", Subcategory: "Transfers", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.duplicate", Label: "Duplicate igloos", Help: "Whether an igloo may be copied: never, by admins only, or by its owner after approval.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "features.transfer", Label: "Transfer igloos", Help: "Whether an igloo's owner may hand it to another person: never, by asking an admin, or by themselves. The other person always has to accept, and admins can always transfer.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "features.export", Label: "Export igloos", Help: "Whether an igloo may be exported as an archive: never, by admins only, or by its owner after approval.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),

	// Requirements: they are imposed, so the strictest value wins.
	policy(Definition{Key: "audit.command_audit", Label: "Command audit", Help: "Whether the commands typed in an igloo's terminals are recorded, and what a Windows igloo's desktop shows. A requirement: the strictest value among a person's policies applies.",
		Type: TypeEnum, Allowed: []string{"off", "commands"}, Default: "off", Category: "security_monitoring", Subcategory: "Command audit", Merge: MergeStrictest, Control: ControlAdvisory, Scopes: igloo}),
	policy(Definition{Key: "audit.session_recording", Label: "Desktop session recording", Help: "Whether Windows desktop sessions, and the commands typed in Windows igloos, are recorded. A requirement: the strictest value among a person's policies applies.",
		Type: TypeEnum, Allowed: []string{"off", "on"}, Default: "off", Category: "security_monitoring", Subcategory: "Windows desktops", Merge: MergeStrictest, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hygiene.secret_scanning", Label: "Secret scanning", Help: "Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies.",
		Type: TypeEnum, Allowed: []string{"off", "warn", "block"}, Default: "off", Category: "security_monitoring", Subcategory: "Secret scanning", Merge: MergeStrictest, Control: ControlAdvisory, Scopes: igloo}),

	// Sharing, sync and budgets.
	policy(Definition{Key: "sharing.share_view", Label: "Share files read only", Help: "Whether a person may let others see the files in their igloo's work folder, without changing or downloading them.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sharing.share_scope", Label: "Share with", Help: "Who an igloo's files may be shared with: people in a group the person is in (Everyone does not count), or anyone who uses Iglu.",
		Type: TypeEnum, Allowed: []string{"same_group", "any_user"}, Default: "same_group", Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "sharing.share_max_days", Label: "Longest share", Help: "The most days a share of an igloo's files may last. 0 leaves it at the usual 7 days.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "days", Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "sync.settings_sync", Label: "Settings sync", Help: "Whether editor settings follow the person from igloo to igloo.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sync.dotfiles", Label: "Dotfiles", Help: "Whether the person's dotfiles repository is applied to new igloos.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sync.local_ide", Label: "Local editor", Help: "Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them.",
		Type: TypeEnum, Allowed: []string{"off", "ssh_gateway"}, Default: "off", OptIn: true, Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "budget.hard_budget_stop", Label: "Stop at the budget", Help: "Whether going over a group's budget blocks new igloo starts for its members.",
		Type: TypeBool, Default: false, Category: "usage_billing", Subcategory: "Budgets", Merge: MergeOr, Control: ControlHard}),

	// Packages.
	policy(Definition{Key: "packages.package_profiles", Label: "Package profiles", Help: "The registry profiles an igloo may use for its package managers, by profile ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "packages", Subcategory: "Profiles", Merge: MergeUnion, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "packages.package_config_locked", Label: "Lock package settings", Help: "Whether the package manager settings Iglu writes are locked against change by the person.",
		Type: TypeBool, Default: false, Category: "packages", Subcategory: "Profiles", Merge: MergeOr, Control: ControlAdvisory, Restart: RestartIgloo}),
	policy(Definition{Key: "packages.allow_public_registries", Label: "Public registries", Help: "Whether public package registries such as PyPI and npm may be reached directly, in open network mode too.",
		Type: TypeBool, Default: false, Category: "packages", Subcategory: "Profiles", Merge: MergeOr, Control: ControlHard}),

	// Source control.
	policy(Definition{Key: "source.providers", Label: "Source providers", Help: "The source control providers a person may connect igloos to.",
		Type: TypeList, Elem: TypeEnum, Allowed: []string{"azure_devops", "github"}, Default: []string{}, Category: "source_control", Subcategory: "Repositories", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "source.git_push", Label: "Push to repositories", Help: "Whether igloos get credentials that can push, rather than only read.",
		Type: TypeBool, Default: false, Category: "source_control", Subcategory: "Repositories", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "source.repo_allow_patterns", Label: "Repositories", Help: "Which repositories may be cloned, as globs over org/project/repo. Empty means every repository the person can already see at the provider.",
		Type: TypeList, Elem: TypeString, Default: []string{}, EmptyMeansAll: true, Category: "source_control", Subcategory: "Repositories", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "source.pr_environments", Label: "Pull request igloos", Help: "Whether igloos may be made for reviewing pull requests.",
		Type: TypeBool, Default: false, Category: "source_control", Subcategory: "Pull request igloos", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "source.repo_config", Label: "Repository settings files", Help: "Whether a repository's .iglu.yml may shape its igloos: never, or only for trusted repositories.",
		Type: TypeEnum, Allowed: []string{"off", "trusted_only"}, Default: "off", Category: "source_control", Subcategory: "Repository settings files", Merge: MergeMostPermissive, Control: ControlHard}),

	// Projects.
	policy(Definition{Key: "projects.enabled", Label: "Projects", Help: "Whether a person may make projects.",
		Type: TypeBool, Default: false, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "projects.max_projects", Label: "Projects per person", Help: "How many projects a person may own.",
		Type: TypeInt, Default: 0, Min: zero, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "projects.create_repos", Label: "Create repositories", Help: "Whether a person may create repositories from a project.",
		Type: TypeBool, Default: false, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "projects.repo_locations", Label: "Repository locations", Help: "Where new repositories may be created, by location ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "projects.repo_templates", Label: "Repository templates", Help: "The templates new repositories may start from, by template ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "projects.naming_rules", Label: "Naming rules", Help: "The naming rules new repositories follow, by rule ID. The first is the default, and the person may choose among the rest.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "projects.allowed_visibility", Label: "Repository visibility", Help: "The widest visibility a new repository may have: private, or internal to the organisation.",
		Type: TypeEnum, Allowed: []string{"private", "internal"}, Default: "private", Category: "projects_repositories", Subcategory: "Projects", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "projects.collaborators", Label: "Project collaborators", Help: "Whether a person may add collaborators to their projects.",
		Type: TypeBool, Default: false, Category: "projects_repositories", Subcategory: "Projects", Merge: MergeOr, Control: ControlHard}),

	// Workspace apps and kinds.
	policy(Definition{Key: "workspace.apps", Label: "Workspace apps", Help: "The apps an igloo may run.",
		Type: TypeList, Elem: TypeEnum, Allowed: []string{"vscode", "jupyterlab", "rstudio", "terminal", "desktop"}, Default: []string{}, Category: "igloos_resources", Subcategory: "Workspace apps", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "workspace.kinds", Label: "Igloo kinds", Help: "What an igloo may be: a Linux container, a Linux virtual machine or a Windows virtual machine.",
		Type: TypeList, Elem: TypeEnum, Allowed: []string{"lxc", "vm_linux", "vm_windows"}, Default: []string{"lxc"}, Category: "igloos_resources", Subcategory: "Workspace apps", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "workspace.windows_templates", Label: "Windows templates", Help: "The Windows templates igloos may be made from, by template ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "igloos_resources", Subcategory: "Workspace apps", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),

	// GPUs.
	policy(Definition{Key: "gpu.mode", Label: "GPU", Help: "How an igloo may use a GPU: not at all, a shared GPU, a MIG slice of one, or a whole GPU.",
		Type: TypeEnum, Allowed: []string{"none", "shared", "mig", "dedicated"}, Default: "none", OptIn: true, Category: "igloos_resources", Subcategory: "GPUs", Merge: MergeMostPermissive, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "gpu.models", Label: "GPU models", Help: "The GPU models an igloo may have, as Admin → Cluster names them; * stands for any text. A slice has its card's name and its size, such as A100-PCIE-40GB 3g.20gb, so A100* allows both.",
		Type: TypeList, Elem: TypeString, Default: []string{}, PickFromGlobs: true, Category: "igloos_resources", Subcategory: "GPUs", Merge: MergeUnion, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "gpu.max_per_igloo", Label: "GPUs per igloo", Help: "How many GPUs, or slices of one, an igloo may have.",
		Type: TypeInt, Default: 0, Min: zero, OptIn: true, Category: "igloos_resources", Subcategory: "GPUs", Merge: MergeMax, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "gpu.max_running_hours", Label: "GPU hours per run", Help: "How long an igloo with a GPU may run before Iglu saves and stops it, so GPUs are not held idle.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "hours", Category: "igloos_resources", Subcategory: "GPUs", Merge: MergeMax, Control: ControlHard}),

	// Team templates.
	policy(Definition{Key: "templates.publish_team", Label: "Publish team templates", Help: "Whether a person may publish an igloo as a template for their team: never, with an owner's approval, or straight away.",
		Type: TypeEnum, Allowed: []string{"off", "owner_approval", "auto"}, Default: "off", Category: "templates", Subcategory: "Team templates", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "templates.max_team_templates", Label: "Team templates", Help: "How many team templates a person may publish.",
		Type: TypeInt, Default: 0, Min: zero, Category: "templates", Subcategory: "Team templates", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "templates.naming_rule", Label: "Team template naming rules", Help: "The naming rules team template names follow, by rule ID. A name must follow one of them. None means any valid name.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "templates", Subcategory: "Team templates", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "templates.require_tutorials", Label: "Tutorials before publishing", Help: "Tutorial IDs a person must have passed before they may publish a team template. Every group's list adds up.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "templates", Subcategory: "Team templates", Merge: MergeUnion, Control: ControlHard}),

	// Collaboration.
	policy(Definition{Key: "collab.collaboration", Label: "Live collaboration", Help: "Whether others may join an igloo live: not at all, to watch, or to edit alongside the owner.",
		Type: TypeEnum, Allowed: []string{"off", "watch", "pair"}, Default: "off", Category: "igloos_resources", Subcategory: "Collaboration", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "collab.audience", Label: "Collaborate with", Help: "Who may be invited: people in a group the owner is in, or anyone who uses Iglu.",
		Type: TypeEnum, Allowed: []string{"same_group", "any_user"}, Default: "same_group", Category: "igloos_resources", Subcategory: "Collaboration", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "collab.pair_terminal", Label: "Guest terminals", Help: "Whether people pairing in an igloo may open terminals there. Their commands are recorded under their own names.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Collaboration", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "collab.max_minutes", Label: "Longest session", Help: "How long one collaboration session may last.",
		Type: TypeInt, Default: 240, Min: zero, Unit: "minutes", Category: "igloos_resources", Subcategory: "Collaboration", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "collab.require_tutorials", Label: "Tutorials before collaborating", Help: "Tutorial IDs a person must have passed before they may invite others into an igloo. Every group's list adds up.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "igloos_resources", Subcategory: "Collaboration", Merge: MergeUnion, Control: ControlHard}),

	// Saving and archive.
	policy(Definition{Key: "saving.autosave_interval_hours", Label: "Autosave every", Help: "How often a running igloo is saved automatically. 0 turns it off.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "hours", Category: "saving_archive", Subcategory: "Autosave and archive", Merge: MergeMax, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "saving.save_points_max", Label: "Named save points", Help: "How many named save points an igloo may keep, besides the rolling autosaves.",
		Type: TypeInt, Default: 0, Min: zero, Category: "saving_archive", Subcategory: "Autosave and archive", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "saving.archive_after_days", Label: "Archive after", Help: "How long a saved igloo waits before it is moved to cold storage. 0 means it never is.",
		Type: TypeInt, Default: 14, Min: zero, Unit: "days", ZeroIsUnlimited: true, Category: "saving_archive", Subcategory: "Autosave and archive", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "saving.archive_retention_days", Label: "Keep archives for", Help: "How long an archived igloo is kept before it is deleted. 0 means it is kept for ever.",
		Type: TypeInt, Default: 90, Min: zero, Unit: "days", ZeroIsUnlimited: true, Category: "saving_archive", Subcategory: "Autosave and archive", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "saving.vm_ram_snapshots", Label: "Save running programs", Help: "Whether saving a virtual machine igloo keeps its memory, so programs are still running when it resumes.",
		Type: TypeBool, Default: false, Category: "saving_archive", Subcategory: "Autosave and archive", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),

	// Jobs.
	policy(Definition{Key: "jobs.jobs", Label: "Jobs", Help: "Whether a person may run jobs from their igloos: never, on demand, or on demand and on a schedule.",
		Type: TypeEnum, Allowed: []string{"off", "run_now", "scheduled"}, Default: "off", Category: "jobs", Subcategory: "Limits", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "jobs.max_concurrent_jobs", Label: "Jobs at once", Help: "How many jobs a person may have running at the same time. More wait their turn. 0 means none.",
		Type: TypeInt, Default: 0, Min: zero, Category: "jobs", Subcategory: "Limits", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "jobs.max_job_runtime_hours", Label: "Longest job", Help: "How long one job may run, at most. 0 means none may.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "hours", Category: "jobs", Subcategory: "Limits", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "jobs.max_schedules", Label: "Schedules", Help: "How many job schedules a person may keep switched on.",
		Type: TypeInt, Default: 0, Min: zero, Category: "jobs", Subcategory: "Limits", Merge: MergeMax, Control: ControlHard}),

	// Hosting.
	policy(Definition{Key: "hosting.enabled", Label: "Hosting", Help: "Whether a person may host sites from their igloos.",
		Type: TypeBool, Default: false, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "hosting.site_types", Label: "Site types", Help: "What may be hosted: a live port, a live folder, or a snapshot of a folder.",
		Type: TypeList, Elem: TypeEnum, Allowed: []string{"live_port", "static_live", "static_snapshot"}, Default: []string{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "hosting.managed_processes", Label: "Managed site processes", Help: "Whether Iglu may keep a site's server process running for the person.",
		Type: TypeBool, Default: false, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "hosting.max_exposure", Label: "Widest audience", Help: "Who a site may be shown to at most: only its owner, people who use Iglu, or the whole firm.",
		Type: TypeEnum, Allowed: []string{"private", "iglu_users", "firm"}, Default: "private", Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hosting.audience", Label: "Audience picker", Help: "Who the owner may pick as a site's audience: people in their groups, named groups, or anyone who uses Iglu.",
		Type: TypeEnum, Allowed: []string{"same_group", "groups", "any_user"}, Default: "same_group", Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hosting.audience_groups", Label: "Audience groups", Help: "The groups that may be picked as an audience when the picker allows named groups, by group ID.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "hosting.max_sites", Label: "Sites per person", Help: "How many sites a person may have.",
		Type: TypeInt, Default: 0, Min: zero, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "hosting.keep_awake", Label: "Keep awake", Help: "Whether an igloo with a site may skip its idle stop: never, while the site is shared, or always (which needs a budget).",
		Type: TypeEnum, Allowed: []string{"off", "while_shared", "always_on"}, Default: "off", Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hosting.wake_on_request", Label: "Wake on request", Help: "Whether a visit to a sleeping live site starts its igloo, if capacity and budget allow.",
		Type: TypeBool, Default: false, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hosting.naming_rule", Label: "Site naming rules", Help: "The naming rules site names follow, by rule ID. A name must follow one of them. None means any free name.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "hosting.local_forward", Label: "Local forwarding", Help: "Whether the iglu command-line tool may forward an igloo's ports to the person's computer. It needs file download on, since it would bypass it.",
		Type: TypeBool, Default: false, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeOr, Control: ControlHard}),

	// AI assistants.
	policy(Definition{Key: "ai.ai_providers", Label: "AI providers", Help: "The AI assistants an igloo may reach, by provider ID from the catalogue. Empty means none.",
		Type: TypeList, Elem: TypeString, Default: []string{}, PickFromGlobs: true, Category: "ai_assistants", Subcategory: "Providers", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "ai.mcp", Label: "Iglu for AI assistants", Help: "What a person's own AI assistant may do in Iglu when they connect it: nothing (off), read names and statuses (read), also start and finish igloos and run saved jobs (actions), or all that the person may do (full), which includes making igloos, reading and changing their files and running commands in them. What it reads goes to the AI service the person uses.",
		Type: TypeEnum, Allowed: []string{"off", "read", "actions", "full"}, Default: "off", Category: "ai_assistants", Subcategory: "Iglu for assistants", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "ai.mcp_logs", Label: "Job logs for AI assistants", Help: "Whether a person's AI assistant may read the last 200 lines of their jobs' logs, with secrets masked. With ai.mcp at full it always may. What it reads goes to the AI service the person uses.",
		Type: TypeBool, Default: false, Category: "ai_assistants", Subcategory: "Iglu for assistants", Merge: MergeOr, Control: ControlHard}),

	// Secrets.
	policy(Definition{Key: "secrets.secret_names", Label: "Secrets", Help: "The secrets from the firm's secrets store that an igloo may receive, by name or glob.",
		Type: TypeList, Elem: TypeString, Default: []string{}, PickFromGlobs: true, Category: "security_monitoring", Subcategory: "Secrets", Merge: MergeUnion, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "secrets.personal", Label: "Personal secrets", Help: "Whether a person may keep secrets of their own for their igloos.",
		Type: TypeBool, Default: false, Category: "security_monitoring", Subcategory: "Secrets", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "secrets.max_personal", Label: "Personal secrets per person", Help: "How many personal secrets a person may keep. 0 with personal secrets on means the usual 10.",
		Type: TypeInt, Default: 0, Min: zero, Category: "security_monitoring", Subcategory: "Secrets", Merge: MergeMax, Control: ControlHard}),
	// Objects and preferences (spec §5.2). Object parts merge by their own
	// rules (§5.3); preferences suggest rather than grant (D-086).
	policy(Definition{Key: "workspace.default_app", Label: "Default app", Help: "The app an igloo opens first, when it is one of the allowed apps. A suggestion: the person's own choice wins.",
		Type: TypeEnum, Allowed: []string{"vscode", "jupyterlab", "rstudio", "terminal", "desktop"}, Default: "vscode", Category: "igloos_resources", Subcategory: "Workspace apps", Merge: MergePreference, Control: ControlAdvisory, Scopes: igloo}),
	policy(Definition{Key: "workspace.vm_sizes", Label: "Virtual machine sizes", Help: "The largest virtual machine an igloo may be, apart from the container limits, since virtual machines need more memory. A part left out keeps the container's limit.",
		Type: TypeObject, Fields: []Definition{
			{Key: "cores", Label: "Cores per virtual machine", Type: TypeInt, Min: zero, Merge: MergeMax},
			{Key: "memory_mb", Label: "Memory per virtual machine", Type: TypeInt, Min: zero, Unit: "MB", Merge: MergeMax},
			{Key: "disk_gb", Label: "Disk per virtual machine", Type: TypeInt, Min: zero, Unit: "GB", Merge: MergeMax},
		}, Default: map[string]any{}, Category: "igloos_resources", Subcategory: "Size", Merge: MergeFieldwise, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "hosting.ports", Label: "Site ports", Help: "The ports a live site may use, as single ports or ranges such as 1024-65535. Iglu's own ports are always excluded.",
		Type: TypeList, Elem: TypeString, Pattern: "^" + port + "(-" + port + ")?$", Default: []string{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "hosting.max_days", Label: "Longest share", Help: "How long a site may stay shared with each audience before it must be renewed. 0, or an audience left out, means no end.",
		Type: TypeObject, Fields: []Definition{
			{Key: "private", Label: "Only the owner", Type: TypeInt, Min: zero, Unit: "days", ZeroIsUnlimited: true, Merge: MergeMax},
			{Key: "iglu_users", Label: "People who use Iglu", Type: TypeInt, Min: zero, Unit: "days", ZeroIsUnlimited: true, Merge: MergeMax},
			{Key: "firm", Label: "The whole firm", Type: TypeInt, Min: zero, Unit: "days", ZeroIsUnlimited: true, Merge: MergeMax},
		}, Default: map[string]any{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeFieldwise, Control: ControlHard}),

	policy(Definition{Key: "hosting.require_tutorials", Label: "Tutorials before firm-wide sharing", Help: "Tutorial IDs a person must have passed before their sites may be shown to the whole firm. Every group's list adds up.",
		Type: TypeList, Elem: TypeString, Default: []string{}, Category: "hosting_web_names", Subcategory: "Sites", Merge: MergeUnion, Control: ControlHard}),

	// Languages and code quality.
	policy(Definition{Key: "runtimes.allowed", Label: "Language versions", Help: "The versions of each language an igloo may use, as versions or patterns such as 3.12.*.",
		Type: TypeObject, KeyPattern: langKey, KeyLabel: "language name", Values: &Definition{Key: "versions", Label: "Versions", Type: TypeList, Elem: TypeString, Merge: MergeUnion},
		Default: map[string]any{}, Category: "languages_tools_quality", Subcategory: "Runtimes", Merge: MergeFieldwise, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "runtimes.defaults", Label: "Default language versions", Help: "The version of each language picked first in the new-igloo dialog. A suggestion, within the allowed versions.",
		Type: TypeObject, KeyPattern: langKey, KeyLabel: "language name", Values: &Definition{Key: "version", Label: "Version", Type: TypeString, Merge: MergePreference},
		Default: map[string]any{}, Category: "languages_tools_quality", Subcategory: "Runtimes", Merge: MergePreference, Control: ControlAdvisory}),
	policy(Definition{Key: "runtimes.auto_patch", Label: "Patch versions automatically", Help: "Whether igloos move to a language's newest patch release on their own.",
		Type: TypeBool, Default: true, Category: "languages_tools_quality", Subcategory: "Runtimes", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "code_quality.profile", Label: "Code-quality profile", Help: "The firm's lint and format profile that igloos use, by profile ID. Empty means the firm default.",
		Type: TypeString, Default: "", Category: "languages_tools_quality", Subcategory: "Code quality", Merge: MergePreference, Control: ControlHard}),
	policy(Definition{Key: "code_quality.mode", Label: "Code-quality checks", Help: "What the firm's checks do on commit: nothing, warn, or block. A requirement: the strictest value applies.",
		Type: TypeEnum, Allowed: []string{"off", "warn", "enforce"}, Default: "off", Category: "languages_tools_quality", Subcategory: "Code quality", Merge: MergeStrictest, Control: ControlAdvisory}),

	// Release channels.
	policy(Definition{Key: "upgrades.release_channel", Label: "Release channel", Help: "Whether a person gets new features first (preview) or once they have proved themselves (stable). Admin → Upgrades says which features are on for each channel.",
		Type: TypeEnum, Allowed: []string{"stable", "preview"}, Default: "stable", Category: "cluster_backup_dr", Subcategory: "Upgrades", Merge: MergeMostPermissive, Control: ControlHard}),

	// Backups.
	policy(Definition{Key: "backup.schedule", Label: "Igloo backups", Help: "How often a person's igloos are backed up: never, weekly or daily.",
		Type: TypeEnum, Allowed: []string{"off", "weekly", "daily"}, Default: "off", Category: "cluster_backup_dr", Subcategory: "Igloo backups", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "backup.retention", Label: "Backups kept", Help: "How many daily, weekly and monthly backups of an igloo are kept.",
		Type: TypeObject, Fields: []Definition{
			{Key: "keep_daily", Label: "Daily backups", Type: TypeInt, Min: zero, Merge: MergeMax},
			{Key: "keep_weekly", Label: "Weekly backups", Type: TypeInt, Min: zero, Merge: MergeMax},
			{Key: "keep_monthly", Label: "Monthly backups", Type: TypeInt, Min: zero, Merge: MergeMax},
		}, Default: map[string]any{}, Category: "cluster_backup_dr", Subcategory: "Igloo backups", Merge: MergeFieldwise, Control: ControlHard}),

	// Learning.
	policy(Definition{Key: "learning.required_tutorials", Label: "Required tutorials", Help: "Tutorials a person must finish, each due a number of days after their first sign-in. Every group's list adds up; for a tutorial named twice, the earliest due date applies.",
		Type: TypeList, Elem: TypeObject, Item: &Definition{Key: "tutorial", Label: "Tutorial", Type: TypeObject, Fields: []Definition{
			{Key: "id", Label: "Tutorial", Type: TypeString, Pattern: "^[a-z0-9][a-z0-9-]{0,79}$", Required: true, Merge: MergeUnion},
			{Key: "due_days", Label: "Due after", Type: TypeInt, Min: zero, Unit: "days", Merge: MergeMin},
		}}, Default: []map[string]any{}, Category: "general", Subcategory: "Learning", Merge: MergeUnion, Control: ControlHard}),
	policy(Definition{Key: "learning.recert_days", Label: "Retake tutorials every", Help: "How often required tutorials must be taken again. 0 means never; otherwise the shortest period applies.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "days", ZeroIsUnlimited: true, Category: "general", Subcategory: "Learning", Merge: MergeMin, Control: ControlHard}),
	policy(Definition{Key: "learning.practice_igloos", Label: "Practice igloos", Help: "Whether tutorials may start a short-lived practice igloo that does not count against the person's quota.",
		Type: TypeBool, Default: true, Category: "general", Subcategory: "Learning", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "learning.nudges", Label: "Learning nudges", Help: "Whether Iglu suggests a short tutorial when a person first meets a feature.",
		Type: TypeBool, Default: true, Category: "general", Subcategory: "Learning", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "learning.samples", Label: "Guided samples", Help: "Whether the guided analyst and developer samples are offered as repository templates and on the getting-started checklist.",
		Type: TypeBool, Default: true, Category: "general", Subcategory: "Learning", Merge: MergeOr, Control: ControlHard}),
	// Data access (§8.3) and download approval (§16.1).
	policy(Definition{Key: "data.data_access", Label: "Data access rules", Help: "Which data sources a person may attach, how, and under what conditions. Each rule names its sources with a selector such as slug:trades-uat or env:uat&class:internal; a restricted source is matched only by its slug. Rules are kept apart: any rule whose conditions an igloo meets may be used. Read access is enforced for drives, storage and service accounts; for a person's own or Entra sign-in to a database it is advisory, since the database's permissions decide.",
		Type: TypeList, Elem: TypeObject, Item: &Definition{Key: "rule", Label: "Rule", Type: TypeObject, Fields: []Definition{
			dataSource,
			{Key: "mode", Label: "Mode", Type: TypeEnum, Allowed: dataModes},
			{Key: "auth_mode", Label: "Sign-in", Type: TypeEnum, Allowed: []string{"service", "user_password", "entra_token", "anonymous"}},
			{Key: "requires_approval", Label: "Approval", Type: TypeEnum, Allowed: dataApprovals},
			{Key: "max_grant_days", Label: "Approval lasts", Type: TypeInt, Min: one, Unit: "days"},
			{Key: "auto_attach", Label: "Attach to every new igloo", Type: TypeBool},
			{Key: "subpaths", Label: "Narrower paths", Type: TypeList, Elem: TypeString},
			dataConditions,
		}}, Default: []map[string]any{}, Category: "data_access", Subcategory: "Rules", Merge: MergeRules, Control: ControlHard, Scopes: igloo}),
	{Key: "data.data_access_restrict", Label: "Data access limits", Help: "Ceilings for every grant rule whose sources match, set only in restrict policies: the widest mode, a stricter approval, and conditions added to each rule.",
		Type: TypeList, Elem: TypeObject, Item: &Definition{Key: "limit", Label: "Limit", Type: TypeObject, Fields: []Definition{
			dataSource,
			{Key: "max_mode", Label: "Widest mode", Type: TypeEnum, Allowed: dataModes},
			{Key: "force_approval", Label: "Approval at least", Type: TypeEnum, Allowed: dataApprovals},
			dataConditions,
		}}, Default: []map[string]any{}, Category: "data_access", Subcategory: "Rules", Merge: MergeRules, Control: ControlHard,
		Scopes: []Scope{ScopePolicy}, Restart: RestartNone, Since: "0.1.0"},
	policy(Definition{Key: "data.download_from_drives", Label: "Download from drives", Help: "Whether files on attached network drives may be downloaded, under the same download rules as the igloo.",
		Type: TypeBool, Default: false, Category: "data_access", Subcategory: "Drives", Merge: MergeOr, Control: ControlHard}),
	// Its strictest parts are requirements: a restrict policy adds to them.
	policy(Definition{Key: "features.download_approval", PersonalData: "approvers named as user:<sign-in name>", Label: "Download approval", Help: "How downloads are approved when file download needs approval: who approves, how many, which files, and the scanning applied.",
		Type: TypeObject, Fields: []Definition{
			{Key: "approvers", Label: "Approvers", Type: TypeList, Elem: TypeString, Pattern: `^(group_owners|line_manager|role:[a-z][a-z0-9_]*|group:[0-9a-f-]{36}|user:\S+)$`, Merge: MergeUnion},
			{Key: "min_approvals", Label: "Approvals needed", Type: TypeInt, Min: one, Max: new(2.0), Merge: MergeStrictest},
			{Key: "self_approve_below_kb", Label: "Self-approve below", Type: TypeInt, Min: zero, Unit: "KB", Merge: MergeMin},
			{Key: "max_file_mb", Label: "Largest file", Type: TypeInt, Min: one, Unit: "MB", Merge: MergeMax},
			{Key: "allowed_extensions", Label: "Allowed file types", Type: TypeList, Elem: TypeString, Pattern: extension, EmptyMeansAll: true, Merge: MergeUnion},
			{Key: "blocked_extensions", Label: "Blocked file types", Type: TypeList, Elem: TypeString, Pattern: extension, Merge: MergeStrictest},
			{Key: "dlp_scan", Label: "Scan", Type: TypeEnum, Allowed: []string{"off", "secrets", "secrets_and_patterns"}, Merge: MergeStrictest},
			{Key: "dlp_patterns", Label: "Scan patterns", Type: TypeList, Elem: TypeString, Merge: MergeStrictest},
			{Key: "justification_required", Label: "Reason required", Type: TypeBool, Merge: MergeStrictest},
			{Key: "link_expiry_hours", Label: "Link lasts", Type: TypeInt, Min: one, Unit: "hours", Merge: MergeMax},
			{Key: "link_max_uses", Label: "Link uses", Type: TypeInt, Min: one, Merge: MergeMax},
			{Key: "notify_owner_on_download", Label: "Tell the owner", Type: TypeBool, Merge: MergeStrictest},
		}, Default: map[string]any{
			"approvers": []string{"group_owners"}, "min_approvals": 1, "self_approve_below_kb": 0, "max_file_mb": 50,
			"allowed_extensions": []string{".csv", ".xlsx", ".png", ".pdf", ".txt", ".md", ".py", ".ipynb"},
			"blocked_extensions": []string{".pem", ".key", ".pfx", ".env", ".kdbx", ".sqlite", ".db"},
			"dlp_scan":           "secrets", "dlp_patterns": []string{}, "justification_required": true,
			"link_expiry_hours": 24, "link_max_uses": 1, "notify_owner_on_download": false,
		}, Category: "files_downloads", Subcategory: "Download approval", Merge: MergeFieldwise, Control: ControlHard}),
}

// port matches 1 to 65535; langKey a language name such as python or dotnet.
const (
	port    = `([1-9][0-9]{0,3}|[1-5][0-9]{4}|6[0-4][0-9]{3}|65[0-4][0-9]{2}|655[0-2][0-9]|6553[0-5])`
	langKey = `^[a-z][a-z0-9_]{0,19}$`
)

// The parts that data access rules and limits share (spec §8.3).
var (
	dataModes     = []string{"read", "read_write"}
	dataApprovals = []string{"none", "owner", "owner_and_manager"}
	dataSource    = Definition{Key: "source", Label: "Sources", Type: TypeString, Required: true,
		Pattern: "^" + selectorTerm + "(&" + selectorTerm + ")*$"}
	dataConditions = Definition{Key: "conditions", Label: "Conditions", Type: TypeObject, Fields: []Definition{
		{Key: "templates", Label: "Only from templates", Type: TypeList, Elem: TypeString},
		{Key: "network_modes", Label: "Only with network access", Type: TypeList, Elem: TypeEnum, Allowed: []string{"none", "allowlist", "open"}},
		{Key: "max_file_download", Label: "File download at most", Type: TypeEnum, Allowed: []string{"off", "approval", "on"}},
		{Key: "require_command_audit", Label: "Only with command audit", Type: TypeBool},
		{Key: "hours", Label: "Only during", Type: TypeString, Pattern: "^" + day + "(-" + day + ")? " + clock + "-" + clock + "$"},
		{Key: "max_attached_igloos", Label: "Igloos at once", Type: TypeInt, Min: one},
		{Key: "max_site_exposure", Label: "Widest site audience", Type: TypeEnum, Allowed: []string{"private", "iglu_users", "firm"}},
		{Key: "require_tutorials", Label: "Only after tutorials", Type: TypeList, Elem: TypeString},
	}}
	one = new(1.0)
)

const (
	selectorTerm = `(slug|tag|env|class|type):[a-z0-9][a-z0-9._-]*`
	day          = `(Mon|Tue|Wed|Thu|Fri|Sat|Sun)`
	clock        = `([01][0-9]|2[0-3]):[0-5][0-9]`
	extension    = `^\.[a-z0-9]{1,10}$`
)

// dialogDefaults declares the defaults block (spec §5.2): values pre-selected
// in the new-igloo dialog, one part for each field the dialog picks, checked
// like that field. They suggest rather than grant (D-088); whether they lie
// within the person's entitlement is checked with the dialog (§5.4).
func dialogDefaults(fields []Definition) Definition {
	var parts []Definition
	for _, f := range fields {
		if slices.Contains(f.Scopes, ScopeIgloo) && f.Merge != MergeRules {
			f.Merge = MergePreference
			parts = append(parts, f)
		}
	}
	return policy(Definition{Key: "defaults.dialog", Label: "Pre-selected dialog values", Help: "Values the new-igloo dialog starts with, such as the size or the apps. A suggestion: the person can change them, and a value beyond what they are allowed is not offered.",
		Type: TypeObject, Fields: parts, Default: map[string]any{}, Category: "igloos_resources", Subcategory: "Dialog defaults", Merge: MergeFieldwise, Control: ControlAdvisory})
}

// prSize declares the other half of the defaults block: the smaller size a
// pull request igloo starts with (spec §11.2).
func prSize(fields []Definition) Definition {
	var parts []Definition
	for _, f := range fields {
		if slices.Contains([]string{"igloos.cores", "igloos.memory_mb", "igloos.disk_gb"}, f.Key) {
			f.Merge = MergePreference
			parts = append(parts, f)
		}
	}
	return policy(Definition{Key: "defaults.pr_size", Label: "Size of pull request igloos", Help: "The size the dialog starts with for an igloo that reviews a pull request, where it is smaller than the person's usual size. A part left out is as usual. A suggestion: the person can change it within what they are allowed.",
		Type: TypeObject, Fields: parts, Default: map[string]any{"igloos.cores": 2, "igloos.memory_mb": 4096}, Category: "igloos_resources", Subcategory: "Dialog defaults", Merge: MergeFieldwise, Control: ControlAdvisory})
}

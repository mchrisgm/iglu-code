package registry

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
	policy(Definition{Key: "igloos.max_lifetime_days", Label: "Igloo lifetime", Help: "How long an igloo may exist before it is removed. 0 means it may live for ever.",
		Type: TypeInt, Default: 30, Min: zero, Unit: "days", ZeroIsUnlimited: true, Category: "igloos_resources", Subcategory: "Lifetime", Merge: MergeMax, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "igloos.idle_stop_minutes", Label: "Stop when idle after", Help: "How long an igloo may sit unused before Iglu stops it. 0 means it is never stopped for being idle.",
		Type: TypeInt, Default: 60, Min: zero, Unit: "minutes", ZeroIsUnlimited: true, Category: "igloos_resources", Subcategory: "Lifetime", Merge: MergeMax, Control: ControlHard, Scopes: igloo}),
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
	policy(Definition{Key: "features.sudo", Label: "Administrator rights in the igloo", Help: "Whether the person may run commands as root (sudo) inside their igloo.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.docker", Label: "Docker", Help: "Whether containers may run inside the igloo (nesting on the hypervisor).",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "features.snapshots", Label: "Save points", Help: "Whether the person may take and restore save points of their igloo.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.reset", Label: "Reset", Help: "Whether the person may reset their igloo to its template.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Workspace features", Merge: MergeOr, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.file_upload", Label: "File upload", Help: "Whether files may be uploaded into an igloo from the browser.",
		Type: TypeEnum, Allowed: []string{"off", "on"}, Default: "off", Category: "files_downloads", Subcategory: "Transfers", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.file_download", Label: "File download", Help: "Whether files may be downloaded from an igloo: never, after approval, or freely.",
		Type: TypeEnum, Allowed: []string{"off", "approval", "on"}, Default: "off", Category: "files_downloads", Subcategory: "Transfers", Merge: MergeMostPermissive, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "features.duplicate", Label: "Duplicate igloos", Help: "Whether an igloo may be copied: never, by admins only, or by its owner after approval.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "features.transfer", Label: "Transfer igloos", Help: "Whether an igloo may be handed to another person: never, by admins only, or by its owner after approval.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "features.export", Label: "Export igloos", Help: "Whether an igloo may be exported as an archive: never, by admins only, or by its owner after approval.",
		Type: TypeEnum, Allowed: []string{"off", "admin_only", "approval"}, Default: "off", Category: "saving_archive", Subcategory: "Duplicate, transfer and export", Merge: MergeMostPermissive, Control: ControlHard}),

	// Requirements: they are imposed, so the strictest value wins.
	policy(Definition{Key: "audit.command_audit", Label: "Command audit", Help: "Whether the commands typed in an igloo's terminals are recorded. A requirement: the strictest value among a person's policies applies.",
		Type: TypeEnum, Allowed: []string{"off", "commands"}, Default: "off", Category: "security_monitoring", Subcategory: "Command audit", Merge: MergeStrictest, Control: ControlAdvisory, Restart: RestartIgloo, Scopes: igloo}),
	policy(Definition{Key: "audit.session_recording", Label: "Desktop session recording", Help: "Whether Windows desktop sessions are recorded. A requirement: the strictest value among a person's policies applies.",
		Type: TypeEnum, Allowed: []string{"off", "on"}, Default: "off", Category: "security_monitoring", Subcategory: "Windows desktops", Merge: MergeStrictest, Control: ControlHard, Scopes: igloo}),
	policy(Definition{Key: "hygiene.secret_scanning", Label: "Secret scanning", Help: "Whether commits are checked for secrets before they leave the igloo: not at all, with a warning, or blocked. A requirement: the strictest value applies.",
		Type: TypeEnum, Allowed: []string{"off", "warn", "block"}, Default: "off", Category: "security_monitoring", Subcategory: "Secret scanning", Merge: MergeStrictest, Control: ControlAdvisory, Scopes: igloo}),

	// Sharing, sync and budgets.
	policy(Definition{Key: "sharing.share_view", Label: "Share a view", Help: "Whether a person may let others watch their igloo.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sharing.share_scope", Label: "Share with", Help: "Who a view may be shared with: people in a group the person is in, or anyone who uses Iglu.",
		Type: TypeEnum, Allowed: []string{"same_group", "any_user"}, Default: "same_group", Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "sharing.share_max_days", Label: "Longest share", Help: "How many days a shared view may last.",
		Type: TypeInt, Default: 0, Min: zero, Unit: "days", Category: "igloos_resources", Subcategory: "Sharing", Merge: MergeMax, Control: ControlHard}),
	policy(Definition{Key: "sync.settings_sync", Label: "Settings sync", Help: "Whether editor settings follow the person from igloo to igloo.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sync.dotfiles", Label: "Dotfiles", Help: "Whether the person's dotfiles repository is applied to new igloos.",
		Type: TypeBool, Default: false, Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeOr, Control: ControlHard}),
	policy(Definition{Key: "sync.local_ide", Label: "Local editor", Help: "Whether a desktop editor may connect to the igloo through Iglu's SSH gateway. It needs file upload and download on, since it would bypass them.",
		Type: TypeEnum, Allowed: []string{"off", "ssh_gateway"}, Default: "off", Category: "igloos_resources", Subcategory: "Sync and local IDE", Merge: MergeMostPermissive, Control: ControlHard}),
	policy(Definition{Key: "budget.hard_budget_stop", Label: "Stop at the budget", Help: "Whether going over a group's budget blocks new igloo starts for its members.",
		Type: TypeBool, Default: false, Category: "usage_billing", Subcategory: "Budgets", Merge: MergeOr, Control: ControlHard}),
}

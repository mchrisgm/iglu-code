// Package roles holds what administering Iglu is built on: the fixed
// catalogue of permissions, the built-in roles, and the rules of role
// inheritance (spec §4.1). Permissions exist only in this file; roles and
// assignments are stored.
package roles

//go:generate go run ./gen ../../docs/roles-and-permissions.md

// Permission is one thing a role can allow, such as "igloos.quarantine".
type Permission string

// Info describes a permission to the people who build roles.
type Info struct {
	Name Permission
	// Description completes "Allows the holder to …", without a full stop.
	Description string
	Category    string
	// Scopeable says whether an assignment can limit the permission to part
	// of the organisation. A permission that is not scopeable counts only in
	// a global assignment.
	Scopeable bool
}

// Categories lists the permission categories in the order the role editor
// shows them.
func Categories() []string {
	return []string{"System", "Users", "Groups", "Policies and changes", "Roles", "Catalogues", "Data",
		"Igloos", "Hosting", "Operations", "Security", "Finance", "Reviews and requests", "Audit",
		"Configuration", "Compliance", "Platform", "Learning and status"}
}

// Catalogue returns every permission, by category.
func Catalogue() []Info { return catalogue }

// Lookup finds a permission by name.
func Lookup(name Permission) (Info, bool) {
	for _, p := range catalogue {
		if p.Name == name {
			return p, true
		}
	}
	return Info{}, false
}

const (
	scoped = true
	global = false
)

// catalogue is the list of spec §4.1. The spec names the global-only ones:
// roles.*, config.import, barriers.*, privacy.manage, cluster.manage,
// backups.manage, upgrades.manage, integrations.manage, settings.manage,
// catalog.*, changes.approve, audit.*, command_audit.read,
// ops.emergency_stop, ops.freeze and rates.propose.
var catalogue = []Info{
	{"system.read", "open the admin dashboard and see the platform's state", "System", scoped},

	{"users.read", "see users, their accounts and their sessions", "Users", scoped},
	{"users.suspend", "suspend and reinstate users, and sign them out everywhere", "Users", scoped},
	{"users.merge", "merge two users into one", "Users", scoped},
	{"users.preprovision", "set people up before their first sign-in", "Users", scoped},

	{"groups.read", "see groups, their members and what they are linked to", "Groups", scoped},
	{"groups.manage", "create, change and delete groups", "Groups", scoped},
	{"groups.members.manage", "add and remove group members", "Groups", scoped},

	{"policies.read", "see policies and what they give each person", "Policies and changes", scoped},
	{"policies.propose", "propose changes to policies", "Policies and changes", scoped},
	{"changes.approve", "approve changes that need a second person", "Policies and changes", global},

	{"roles.read", "see roles, who holds them and why", "Roles", global},
	{"roles.manage", "create and change roles", "Roles", global},
	{"roles.assign", "assign roles to users and groups", "Roles", global},

	{"catalog.egress.manage", "manage the catalogue of network destinations", "Catalogues", global},
	{"catalog.data.manage", "manage the catalogue of data sources", "Catalogues", global},
	{"catalog.registries.manage", "manage package registries and registry profiles", "Catalogues", global},
	{"catalog.templates.manage", "manage igloo templates", "Catalogues", global},
	{"catalog.ai.manage", "manage the AI assistants igloos may use", "Catalogues", global},
	{"catalog.secrets.manage", "manage the secrets Iglu hands to igloos", "Catalogues", global},
	{"catalog.dlp.manage", "manage the rules that scan downloads", "Catalogues", global},
	{"catalog.projects.manage", "manage projects and their repositories", "Catalogues", global},

	{"data.grants.approve", "approve requests for access to data", "Data", scoped},
	{"data.report.read", "read the report of who can reach which data", "Data", scoped},

	{"igloos.read_all", "see every igloo, not only their own", "Igloos", scoped},
	{"igloos.control", "start, stop and restart other people's igloos", "Igloos", scoped},
	{"igloos.delete_any", "delete other people's igloos", "Igloos", scoped},
	{"igloos.support_access", "open someone's igloo to help them, with a reason", "Igloos", scoped},
	{"igloos.quarantine", "cut an igloo off from the network", "Igloos", scoped},
	{"igloos.legal_hold", "put an igloo on legal hold so it cannot be deleted", "Igloos", scoped},
	{"igloos.transfer_any", "move an igloo to another owner", "Igloos", scoped},
	{"igloos.export_any", "export the contents of other people's igloos", "Igloos", scoped},

	{"hosting.read_all", "see every hosted site", "Hosting", scoped},
	{"hosting.revoke_any", "take any hosted site offline", "Hosting", scoped},
	{"hosting.names.manage", "manage the names hosted sites may use", "Hosting", scoped},
	{"hosting.inspect", "open a hosted site as an admin, with a reason", "Hosting", scoped},

	{"ops.live.view", "watch the live view of igloos and sites", "Operations", scoped},
	{"ops.logs.read", "read the platform's logs", "Operations", scoped},
	{"ops.logs.read_workspace", "read logs and processes inside an igloo, with a reason", "Operations", scoped},
	{"ops.freeze", "freeze changes across the platform", "Operations", global},
	{"ops.emergency_stop", "stop every igloo in an emergency", "Operations", global},
	{"ops.queue.manage", "manage the queue of igloos waiting for capacity", "Operations", scoped},

	{"alerts.read", "see security alerts", "Security", scoped},
	{"alerts.manage", "handle security alerts and their rules", "Security", scoped},
	{"forensics.export", "export an igloo for a security investigation", "Security", scoped},

	{"usage.read_all", "see everyone's usage and costs", "Finance", scoped},
	{"budgets.manage", "set budgets", "Finance", scoped},
	{"rates.propose", "propose changes to the rates usage is charged at", "Finance", global},

	{"reviews.manage", "run access reviews", "Reviews and requests", scoped},
	{"downloads.approve_any", "approve any download request", "Reviews and requests", scoped},
	{"access_requests.decide", "decide requests for locked features", "Reviews and requests", scoped},

	{"audit.read", "read the audit log", "Audit", global},
	{"audit.export", "export the audit log", "Audit", global},
	{"command_audit.read", "read the commands people ran in their igloos", "Audit", global},

	{"settings.manage", "change Iglu's settings", "Configuration", global},
	{"config.export", "export Iglu's configuration", "Configuration", scoped},
	{"config.import", "import a configuration into Iglu", "Configuration", global},

	{"barriers.manage", "define information barriers", "Compliance", global},
	{"barriers.cross_approve", "approve a crossing of an information barrier", "Compliance", global},
	{"barriers.exempt", "work across information barriers without a crossing; it does not open data sources that have a barrier side", "Compliance", global},
	{"privacy.manage", "export and erase a person's data", "Compliance", global},

	{"cluster.manage", "manage the Proxmox cluster Iglu runs igloos on", "Platform", global},
	{"backups.manage", "manage backups and restores", "Platform", global},
	{"upgrades.manage", "upgrade Iglu", "Platform", global},
	{"integrations.manage", "manage Iglu's connections to other systems", "Platform", global},

	{"learning.manage", "manage tutorials and who must take them", "Learning and status", scoped},
	{"learning.report", "see who has completed which tutorial", "Learning and status", scoped},
	{"status.manage", "set the status shown on the status page", "Learning and status", scoped},
}

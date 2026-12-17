package roles

import "strings"

// BuiltIn returns the roles Iglu ships with, as the inheritance tree of spec
// §4.1, keyed by name. The caller owns the returned set.
func BuiltIn() Set {
	set := Set{}
	for _, r := range []Role{
		{Name: "viewer", Description: "Sees the admin dashboard without changing anything",
			Permissions: perms("system.read users.read groups.read policies.read roles.read igloos.read_all hosting.read_all")},
		{Name: "auditor", Description: "Reads and exports the audit log and the data access report", Parents: []string{"viewer"},
			Permissions: perms("audit.read audit.export data.report.read config.export")},
		{Name: "command_auditor", Description: "An auditor who may also read the commands people ran", Parents: []string{"auditor"},
			Permissions: perms("command_audit.read")},
		{Name: "helpdesk", Description: "Supports users day to day: suspends accounts, controls igloos, decides requests", Parents: []string{"viewer"},
			Permissions: perms("users.suspend users.preprovision status.manage igloos.control igloos.support_access access_requests.decide downloads.approve_any ops.live.view ops.queue.manage")},
		{Name: "security", Description: "Helpdesk, plus responding to incidents: alerts, quarantine, legal hold, freeze and emergency stop", Parents: []string{"helpdesk"},
			Permissions: perms("alerts.read alerts.manage igloos.quarantine igloos.legal_hold forensics.export ops.freeze ops.emergency_stop ops.logs.read ops.logs.read_workspace hosting.revoke_any hosting.names.manage")},
		{Name: "finance", Description: "Sees all usage, sets budgets and proposes rates", Parents: []string{"viewer"},
			Permissions: perms("usage.read_all budgets.manage rates.propose")},
		{Name: "policy_admin", Description: "Manages groups, the catalogues, reviews and learning, and proposes policy changes", Parents: []string{"viewer"},
			Permissions: perms("policies.propose groups.manage groups.members.manage catalog.* reviews.manage learning.manage learning.report")},
		{Name: "approver", Description: "Approves changes that need a second person, and requests for data", Parents: []string{"viewer"},
			Permissions: perms("changes.approve data.grants.approve")},
		{Name: "compliance", Description: "Manages information barriers and approves crossings", Parents: []string{"viewer"},
			Permissions: perms("barriers.manage barriers.cross_approve barriers.exempt audit.read data.report.read")},
		{Name: "privacy_officer", Description: "Exports and erases a person's data on request", Parents: []string{"viewer"},
			Permissions: perms("privacy.manage audit.read")},
		// Never command_audit.read, barrier or privacy permissions: those
		// are assigned separately (spec §4.1).
		{Name: "admin", Description: "Runs Iglu: everything helpdesk, security, finance, policy admins and approvers can do, plus roles, settings and the platform",
			Parents:     []string{"helpdesk", "security", "finance", "policy_admin", "approver"},
			Permissions: perms("roles.manage roles.assign settings.manage config.export config.import cluster.manage backups.manage upgrades.manage integrations.manage users.merge igloos.delete_any igloos.transfer_any igloos.export_any hosting.inspect ops.logs.read")},
	} {
		r.Builtin = true
		set[r.Name] = r
	}
	return set
}

// perms reads a space-separated list. "catalog.*" stands for every
// permission with that prefix.
func perms(list string) []Permission {
	var out []Permission
	for _, name := range strings.Fields(list) {
		prefix, wildcard := strings.CutSuffix(name, "*")
		if !wildcard {
			out = append(out, Permission(name))
			continue
		}
		for _, p := range catalogue {
			if strings.HasPrefix(string(p.Name), prefix) {
				out = append(out, p.Name)
			}
		}
	}
	return out
}

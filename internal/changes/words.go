package changes

import "net/http"

// kindNames are the kinds of governed object in words, for notices.
var kindNames = map[string]string{ //nolint:gosec // G101: names of kinds of objects, not credentials
	"policy": "a policy", "group_policies": "a group's policies", "override": "a person's override",
	"group_value": "a setting's value for a group", "settings": "settings", "role": "a role",
	"role_assignment": "a role assignment", "group": "a group", "group_members": "a group's members", "group_quota": "a group's quotas", "usage_rates": "usage rates", "budget": "a group's budget",
	"egress_set": "an egress set", "naming_rule": "a naming rule", "branch_protection_profile": "a branch protection profile", "repo_location": "a repository location", "repo_template": "a repository template", "package_registry": "a package registry", "package_profile": "a package profile", "ca_bundle": "a CA bundle", "pending_user": "an invitation", "ai_provider": "an AI provider", "ticket_integration": "a ticketing connection", "ticket_mapping": "a ticket mapping", "secret": "a secrets catalogue entry", "data_source": "a data source", "template_version": "a template version",
	"runtime_version": "a runtime version", "status_component": "a component's state on the status page", "barrier": "an information barrier", "code_quality_profile": "a code-quality profile", "dlp_pattern": "a DLP pattern", "anomaly_rule": "an anomaly rule", "tutorial": "a tutorial", "legal_hold": "a legal hold", "support_access": "support access to someone's workspace",
	"config_import": "a configuration import",
}

// InWords says what a change does to which kind of object: "change", "a policy".
func InWords(kind, method, target string) (verb, object string) {
	object, ok := kindNames[kind]
	if !ok {
		object = kind
	}
	switch {
	case method == http.MethodDelete:
		return "remove", object
	case target == "" && kind != "settings":
		return "add", object
	}
	return "change", object
}

package roles

import (
	"fmt"
	"strings"
)

// builtinOrder is the order of the spec's tree.
var builtinOrder = []string{"viewer", "auditor", "command_auditor", "helpdesk", "security", "finance",
	"policy_admin", "approver", "compliance", "privacy_officer", "admin"}

// Reference renders docs/roles-and-permissions.md: every permission by
// category, then the built-in roles.
func Reference() string {
	var b strings.Builder
	b.WriteString("# Permissions and built-in roles\n\n")
	b.WriteString("<!-- Generated from internal/roles by `make generate`. Do not edit. -->\n\n")
	b.WriteString("Administering Iglu is built on permissions, grouped into roles. The permissions are\n")
	b.WriteString("fixed; roles are yours to build from them. A permission that cannot be scoped counts\n")
	b.WriteString("only when its role is assigned for the whole organisation.\n\n")
	b.WriteString("## Permissions\n")
	for _, category := range Categories() {
		fmt.Fprintf(&b, "\n### %s\n\n| Permission | Allows the holder to | Can be scoped |\n|---|---|---|\n", category)
		for _, p := range catalogue {
			if p.Category == category {
				fmt.Fprintf(&b, "| `%s` | %s | %s |\n", p.Name, p.Description, map[bool]string{true: "yes", false: "no"}[p.Scopeable])
			}
		}
	}
	b.WriteString("\n## Built-in roles\n\n")
	b.WriteString("A role holds its own permissions and everything its parents hold. Built-in roles\n")
	b.WriteString("cannot be changed or deleted, but your own roles can inherit from them.\n")
	set := BuiltIn()
	for _, name := range builtinOrder {
		r := set[name]
		fmt.Fprintf(&b, "\n### `%s`\n\n%s.\n\n", r.Name, r.Description)
		if len(r.Parents) > 0 {
			fmt.Fprintf(&b, "Inherits from: `%s`.\n\n", strings.Join(r.Parents, "`, `"))
		}
		own := make([]string, len(r.Permissions))
		for i, p := range r.Permissions {
			own[i] = "`" + string(p) + "`"
		}
		fmt.Fprintf(&b, "Own permissions: %s.\n\nHolds %d of the %d permissions in all.\n", strings.Join(own, ", "), len(set.Effective(name)), len(catalogue))
	}
	return b.String()
}

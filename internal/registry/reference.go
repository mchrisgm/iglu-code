package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Reference renders docs/settings-reference.md: every setting, by category in
// dashboard order (spec §32). Categories with no settings yet are left out.
func Reference() string {
	var b strings.Builder
	b.WriteString("# Settings reference\n\n")
	b.WriteString("<!-- Generated from internal/registry by `make generate`. Do not edit. -->\n\n")
	b.WriteString("Every setting in Iglu's registry, by category in the order of Admin → Settings.\n")
	b.WriteString("Values set in the environment before Iglu can read its database (bootstrap values)\n")
	b.WriteString("are listed in the README instead.\n\n")
	b.WriteString("Some settings name an environment variable under \"First-start value from\". It\n")
	b.WriteString("sets the value only when nothing is stored yet; after that the stored value wins.\n")

	for _, c := range Categories() {
		var inCategory []Definition
		for _, d := range definitions {
			if d.Category == c.ID {
				inCategory = append(inCategory, d)
			}
		}
		if len(inCategory) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n", c.Name)
		for _, d := range inCategory {
			def, _ := json.Marshal(d.Default) // defaults are checked by the registry tests
			fmt.Fprintf(&b, "\n### `%s`\n\n%s. %s\n\n", d.Key, d.Label, d.Help)
			b.WriteString("| | |\n|---|---|\n")
			fmt.Fprintf(&b, "| Type | %s |\n", typeText(d))
			fmt.Fprintf(&b, "| Default | `%s` |\n", def)
			fmt.Fprintf(&b, "| Subcategory | %s |\n", d.Subcategory)
			fmt.Fprintf(&b, "| Scopes | %s |\n", joinScopes(d.Scopes))
			if d.Merge != "" {
				fmt.Fprintf(&b, "| Policy merge | %s |\n", d.Merge)
			}
			fmt.Fprintf(&b, "| Control | %s |\n", d.Control)
			fmt.Fprintf(&b, "| Restart needed | %s |\n", d.Restart)
			fmt.Fprintf(&b, "| Needs a second approver | %s |\n", yesNo(d.RequiresFourEyes()))
			fmt.Fprintf(&b, "| Sensitive | %s |\n", yesNo(d.Sensitive))
			fmt.Fprintf(&b, "| Since | %s |\n", d.Since)
			if d.EnvSeed != "" {
				fmt.Fprintf(&b, "| First-start value from | the `%s` environment variable |\n", d.EnvSeed)
			}
		}
	}
	return b.String()
}

// ControlTable renders the README's table of which policy fields are enforced
// outside the user's reach and which are advisory (spec §5.6).
func ControlTable() string {
	var b strings.Builder
	b.WriteString("<!-- control-table:start (generated from internal/registry by `make generate`) -->\n")
	b.WriteString("| Policy field | What it controls | Control |\n|---|---|---|\n")
	for _, d := range definitions {
		if !slices.Contains(d.Scopes, ScopePolicy) {
			continue
		}
		control := "hard"
		if d.Control == ControlAdvisory {
			control = "advisory"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", d.Key, d.Label, control)
	}
	b.WriteString("<!-- control-table:end -->")
	return b.String()
}

// WithControlTable replaces the control table in a README with the current one.
func WithControlTable(readme string) (string, error) {
	const start, end = "<!-- control-table:start", "<!-- control-table:end -->"
	i, j := strings.Index(readme, start), strings.Index(readme, end)
	if i < 0 || j < i {
		return "", errors.New("README has no control-table markers")
	}
	return readme[:i] + ControlTable() + readme[j+len(end):], nil
}

func typeText(d Definition) string {
	text := string(d.Type)
	if d.Type == TypeList {
		text += " of " + string(d.Elem)
	}
	if d.Item != nil {
		text += ": " + partsText(d.Item.Fields)
	}
	if len(d.Fields) > 0 {
		text += ": " + partsText(d.Fields)
	}
	if d.Values != nil {
		text += fmt.Sprintf(" of %s → %s (merge %s)", d.KeyLabel, typeText(*d.Values), d.Values.Merge)
	}
	if len(d.Allowed) > 0 {
		text += " (" + strings.Join(d.Allowed, ", ") + ")"
	}
	if d.Min != nil {
		text += fmt.Sprintf(", min %v", *d.Min)
	}
	if d.Max != nil {
		text += fmt.Sprintf(", max %v", *d.Max)
	}
	if d.Unit != "" {
		text += ", in " + d.Unit
	}
	if d.ZeroIsUnlimited {
		text += ", 0 means no limit"
	}
	if d.EmptyMeansAll {
		text += ", empty means all"
	}
	return text
}

func joinScopes(scopes []Scope) string {
	parts := make([]string, len(scopes))
	for i, s := range scopes {
		parts[i] = string(s)
	}
	return strings.Join(parts, ", ")
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func partsText(parts []Definition) string {
	texts := make([]string, len(parts))
	for i, p := range parts {
		required := ""
		if p.Required {
			required = ", required"
		}
		merge := ""
		if p.Merge != "" {
			merge = ", merge " + string(p.Merge)
		}
		texts[i] = fmt.Sprintf("%s (%s%s%s)", p.Key, typeText(p), required, merge)
	}
	return strings.Join(texts, "; ")
}

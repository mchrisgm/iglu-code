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

// SeedTable renders the README's table of the environment variables that give
// a setting its first value (spec §32 item 2).
func SeedTable() string {
	var b strings.Builder
	b.WriteString("<!-- seed-table:start (generated from internal/registry by `make generate`) -->\n")
	b.WriteString("| Variable | Default | Gives the first value of |\n|---|---|---|\n")
	for _, d := range definitions {
		if d.EnvSeed == "" {
			continue
		}
		def, _ := json.Marshal(d.Default) // defaults are checked by the registry tests
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s`: %s |\n", d.EnvSeed, def, d.Key, cell(d.Help))
	}
	b.WriteString("<!-- seed-table:end -->")
	return b.String()
}

// WithTables replaces the generated tables in a README with the current ones.
func WithTables(readme string) (string, error) {
	for name, table := range map[string]string{"control-table": ControlTable(), "seed-table": SeedTable()} {
		start, end := "<!-- "+name+":start", "<!-- "+name+":end -->"
		i, j := strings.Index(readme, start), strings.Index(readme, end)
		if i < 0 || j < i {
			return "", errors.New("README has no " + name + " markers")
		}
		readme = readme[:i] + table + readme[j+len(end):]
	}
	return readme, nil
}

// mergeText says what each merge rule makes of several grant policies, and of
// a restrict policy on top (spec §5.3 steps 2 and 4).
var mergeText = map[Merge][2]string{
	MergeOr:              {"on when any grant turns it on", "off turns it off"},
	MergeAnd:             {"on only when every grant turns it on", "off turns it off"},
	MergeMax:             {"the highest", "lowers it to the restrict's value"},
	MergeMin:             {"the lowest", "lowers it to the restrict's value"},
	MergeUnion:           {"everything any grant lists", "keeps only what the restrict lists"},
	MergeIntersect:       {"only what every grant lists", "keeps only what the restrict lists"},
	MergeMostPermissive:  {"the most permissive", "lowers it to the restrict's level"},
	MergeLeastPermissive: {"the least permissive", "lowers it to the restrict's level"},
	MergeStrictest:       {"the strictest; lists add up", "makes it stricter, never looser"},
	MergeFieldwise:       {"part by part, each by its own rule", "part by part, each by its own rule"},
	MergePreference:      {"the nearest group's", "no effect: it is a suggestion"},
	MergeRules:           {"every grant's rules, kept apart", "its rules are ceilings on the grants' rules they match"},
}

// PolicyReference renders docs/policy-reference.md: the fields a policy can
// set, by category, with how policies combine (spec §32 item 3).
func PolicyReference() string {
	var b strings.Builder
	b.WriteString("# Policy reference\n\n")
	b.WriteString("<!-- Generated from internal/registry by `make generate`. Do not edit. -->\n\n")
	b.WriteString("Every field a policy can set, by category. A person's value starts from the default,\n")
	b.WriteString("then the global setting; the **grant** policies of all their groups replace it, combined\n")
	b.WriteString("as \"Several grants\" says. Each **restrict** policy then acts as a ceiling, as \"A restrict\"\n")
	b.WriteString("says. A user override and temporary grants come after, and the global ceiling last.\n\n")
	b.WriteString("Hard fields are enforced outside the igloo; a person can get around advisory ones.\n")
	b.WriteString("Ranges, units and more are in the [settings reference](settings-reference.md), and how to\n")
	b.WriteString("write policies in [Policies](admin/policies.md).\n")
	for _, c := range Categories() {
		header := "\n## " + c.Name + "\n\n| Field | What it does | Type | Default | Several grants | A restrict | Control |\n|---|---|---|---|---|---|---|\n"
		for _, d := range definitions {
			if d.Category != c.ID || !slices.Contains(d.Scopes, ScopePolicy) {
				continue
			}
			b.WriteString(header)
			header = ""
			policyRow(&b, d.Key, d)
			for _, p := range d.Fields {
				if p.Merge != "" {
					p.Control = d.Control
					policyRow(&b, d.Key+"."+p.Key, p)
				}
			}
		}
	}
	return b.String()
}

func policyRow(b *strings.Builder, key string, d Definition) {
	def := ""
	if d.Default != nil { // a part of an object has its default in the object's
		raw, _ := json.Marshal(d.Default) // defaults are checked by the registry tests
		def = "`" + cell(string(raw)) + "`"
	}
	kind := string(d.Type)
	if len(d.Allowed) > 0 {
		kind += ": " + strings.Join(d.Allowed, ", ")
	}
	help := strings.TrimSuffix(d.Label, ".") + "."
	if d.Help != "" {
		help += " " + d.Help
	}
	m := mergeText[d.Merge]
	fmt.Fprintf(b, "| `%s` | %s | %s | %s | %s | %s | %s |\n", key, cell(help), kind, def, m[0], m[1], d.Control)
}

func cell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func typeText(d Definition) string {
	text := string(d.Type)
	if d.Type == TypeList {
		text += " of " + string(d.Elem)
	}
	if d.Item != nil && d.Item.Fields != nil {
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

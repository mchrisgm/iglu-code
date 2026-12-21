package codequality

import (
	"encoding/json"
	"strings"
)

// SecretRule is one of the firm's own secret-scanning rules, from the
// global setting hygiene.secret_rules (spec §12.12).
type SecretRule struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Regex       string   `json:"regex"`
	Keywords    []string `json:"keywords,omitempty"`
}

// SecretRulesTOML is the gitleaks config igloos scan with: gitleaks' own
// rules plus the firm's (D-449). Strings are written as JSON strings, whose
// escapes are all valid TOML basic-string escapes.
func SecretRulesTOML(rules []SecretRule) string {
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) } // a string always marshals
	var b strings.Builder
	b.WriteString("# The firm's secret-scanning rules (Iglu, spec §12.12). Iglu writes this file.\n[extend]\nuseDefault = true\n")
	for _, r := range rules {
		b.WriteString("\n[[rules]]\nid = " + q(r.ID) + "\ndescription = " + q(r.Description) + "\nregex = " + q(r.Regex) + "\n")
		if len(r.Keywords) > 0 {
			kw := make([]string, len(r.Keywords))
			for i, k := range r.Keywords {
				kw[i] = q(strings.ToLower(k))
			}
			b.WriteString("keywords = [" + strings.Join(kw, ", ") + "]\n")
		}
	}
	return b.String()
}

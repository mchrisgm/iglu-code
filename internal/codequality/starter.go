package codequality

import (
	"bytes"
	"encoding/json"
	"strings"
)

// StarterFiles are the firm's files a new repository starts with (spec
// §12.21): what the CI templates read under .iglu/code-quality, and root
// files so the same checks apply to anyone working on the repository. They
// are written to pass the checks themselves, as the first commit runs them.
func StarterFiles(p Profile, rules []SecretRule) map[string]string {
	ruff, prettier := tidy(p.RuffTOML), tidy(p.Prettierrc)
	var indented bytes.Buffer
	if json.Indent(&indented, []byte(strings.TrimSpace(p.Prettierrc)), "", "  ") == nil {
		prettier = tidy(indented.String())
	}
	config := PreCommitConfig(p)
	// The root config reads the root files, so it works outside an igloo.
	local := strings.NewReplacer(ruffConfig, "ruff.toml", prettierConfig, ".prettierrc", " --config "+gitleaksConfig, "").Replace(config)
	const dir = ".iglu/code-quality/"
	return map[string]string{
		dir + "pre-commit-config.yaml": config,
		dir + "ruff.toml":              ruff,
		dir + "prettierrc.json":        prettier,
		dir + "gitleaks.toml":          SecretRulesTOML(rules),
		".pre-commit-config.yaml":      local,
		"ruff.toml":                    ruff,
		".prettierrc":                  prettier,
	}
}

// tidy drops trailing spaces and blank lines at the end, as the whitespace
// checks want.
func tidy(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

// Package codequality keeps the firm's code-quality profiles (spec §12.21)
// and turns one into the files an igloo's commit hook reads.
package codequality

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// hook is one check a profile may name. Every check runs a tool the
// template preinstalls, as a pre-commit local hook with language system, so
// pre-commit never downloads hook code (spec §12.21).
type hook struct {
	ID, Name string
	// Entry is the command; MaxKB and the config paths are filled in.
	Entry string
	// TypesOr are pre-commit's file types; empty means every file.
	TypesOr []string
	// NoFiles runs the check once rather than on the staged files.
	NoFiles bool
	// Fix is the command that fixes what the check found, for the message.
	Fix string
}

var (
	ruffConfig     = path.Join(agentapi.CodeQualityDir, "ruff.toml")
	prettierConfig = path.Join(agentapi.CodeQualityDir, "prettierrc.json")
	gitleaksConfig = path.Join(agentapi.CodeQualityDir, "gitleaks.toml")
)

// Hooks is the catalogue, in the order a profile's checks run.
var Hooks = []hook{
	{ID: "ruff-check", Name: "ruff check", Entry: "ruff check --force-exclude --config " + ruffConfig, TypesOr: []string{"python", "pyi", "jupyter"}, Fix: "ruff check --fix ."},
	{ID: "ruff-format", Name: "ruff format", Entry: "ruff format --check --force-exclude --config " + ruffConfig, TypesOr: []string{"python", "pyi", "jupyter"}, Fix: "ruff format ."},
	// pre-commit counts a notebook as JSON, which prettier has no parser for.
	{ID: "prettier", Name: "prettier", Entry: "prettier --check --ignore-unknown --config " + prettierConfig, TypesOr: []string{"javascript", "jsx", "ts", "tsx", "json", "yaml", "markdown", "css", "scss"}, Fix: "prettier --write ."},
	{ID: "nbstripout", Name: "notebook outputs (nbstripout)", Entry: "nbstripout", TypesOr: []string{"jupyter"}, Fix: "git add the notebooks again: nbstripout removed their outputs"},
	{ID: "gitleaks", Name: "secrets (gitleaks)", Entry: "gitleaks git --pre-commit --staged --redact --no-banner --config " + gitleaksConfig, NoFiles: true, Fix: "remove the secret from the staged files"},
	{ID: "end-of-file-fixer", Name: "end of file", Entry: "end-of-file-fixer", TypesOr: []string{"text"}, Fix: "git add the files again: the check fixed them"},
	{ID: "trailing-whitespace", Name: "trailing whitespace", Entry: "trailing-whitespace-fixer", TypesOr: []string{"text"}, Fix: "git add the files again: the check fixed them"},
	{ID: "check-yaml", Name: "YAML syntax", Entry: "check-yaml", TypesOr: []string{"yaml"}, Fix: "correct the YAML it names"},
	{ID: "check-json", Name: "JSON syntax", Entry: "check-json", TypesOr: []string{"json"}, Fix: "correct the JSON it names"},
	{ID: "check-toml", Name: "TOML syntax", Entry: "check-toml", TypesOr: []string{"toml"}, Fix: "correct the TOML it names"},
	{ID: "check-merge-conflict", Name: "merge-conflict markers", Entry: "check-merge-conflict", TypesOr: []string{"text"}, Fix: "finish the merge in the files it names"},
	{ID: "check-added-large-files", Name: "large files", Entry: "check-added-large-files --maxkb=%d", Fix: "keep large files out of git (a data source or a drive)"},
}

// HookIDs are the ids a profile may name.
func HookIDs() []string {
	ids := make([]string, len(Hooks))
	for i, h := range Hooks {
		ids[i] = h.ID
	}
	return ids
}

type localHook struct {
	ID            string   `yaml:"id"`
	Name          string   `yaml:"name"`
	Entry         string   `yaml:"entry"`
	Language      string   `yaml:"language"`
	TypesOr       []string `yaml:"types_or,omitempty"`
	PassFilenames *bool    `yaml:"pass_filenames,omitempty"`
	AlwaysRun     bool     `yaml:"always_run,omitempty"`
}

// PreCommitConfig is the firm's .pre-commit-config.yaml for p: its checks,
// in catalogue order, as local system hooks.
func PreCommitConfig(p Profile) string {
	var hooks []localHook
	for _, h := range Hooks {
		if !slices.Contains(p.Hooks, h.ID) {
			continue
		}
		lh := localHook{ID: h.ID, Name: h.Name, Entry: h.Entry, Language: "system", TypesOr: h.TypesOr}
		if h.ID == "check-added-large-files" {
			lh.Entry = fmt.Sprintf(h.Entry, p.MaxFileKB)
		}
		if h.NoFiles {
			no := false
			lh.PassFilenames, lh.AlwaysRun = &no, true
		}
		hooks = append(hooks, lh)
	}
	doc := map[string]any{"repos": []any{map[string]any{"repo": "local", "hooks": hooks}}}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)    // as prettier formats YAML, which checks a starter's copy
	_ = enc.Encode(doc) // plain strings and lists always marshal
	_ = enc.Close()
	return "# The firm's code-quality checks (Iglu, spec §12.21). Iglu writes this file.\n" + out.String()
}

// Fixes is what the commit hook prints when p's checks fail: each check's
// name and what fixes it, one a line.
func Fixes(p Profile) string {
	var b strings.Builder
	for _, h := range Hooks {
		if slices.Contains(p.Hooks, h.ID) {
			b.WriteString(h.Name + ": " + h.Fix + "\n")
		}
	}
	return b.String()
}

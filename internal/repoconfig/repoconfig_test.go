package repoconfig

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"
)

// example is the one in spec §11.1.
const example = `version: 1
template: python-data            # flavour name; resolved to the current version
size: { cores: 2, memory_mb: 4096, disk_gb: 20 }
network: { egress_sets: [python-docs] }
data: [{ source: market-data-uat, mode: read }]
packages: { profiles: [firm-default] }
runtimes: { python: "3.12", node: "22" }
extensions: [ms-python.python, ms-toolsai.jupyter]
ai_providers: [firm-ai-gateway]
secrets: [MARKETDATA_UAT_TOKEN]
env: { APP_ENV: dev }
setup:
  - name: Install dependencies
    run: ["uv", "sync"]
    timeout_minutes: 15
sites:
  - { label: Dashboard, port: 8501, start: ["streamlit", "run", "app.py", "--server.port", "8501"] }
jobs:
  - name: Nightly refresh
    run: ["python", "scripts/refresh.py"]
`

func TestTheExampleOfTheSpecIsRead(t *testing.T) {
	got := Parse(File, []byte(example))
	want := Config{Template: "python-data", Size: Size{2, 4096, 20}, EgressSets: []string{"python-docs"}, Data: []Data{{"market-data-uat", "read"}},
		Profiles: []string{"firm-default"}, Runtimes: map[string]string{"python": "3.12", "node": "22"}, Extensions: []string{"ms-python.python", "ms-toolsai.jupyter"},
		Providers: []string{"firm-ai-gateway"}, Secrets: []string{"MARKETDATA_UAT_TOKEN"}, Env: map[string]string{"APP_ENV": "dev"},
		Setup: []Step{{"Install dependencies", []string{"uv", "sync"}, 15}},
		Sites: []Site{{"Dashboard", 8501, []string{"streamlit", "run", "app.py", "--server.port", "8501"}}},
		Jobs:  []Job{{"Nightly refresh", []string{"python", "scripts/refresh.py"}}}}
	if len(got.Errors)+len(got.Warnings) != 0 || !reflect.DeepEqual(got.Config, want) {
		t.Fatalf("read %+v\nerrors %v, warnings %v", got.Config, got.Errors, got.Warnings)
	}
}

// Each file has one thing wrong with it, and the JSON Schema that editors
// use agrees wherever a schema can say it.
func TestAFileWithAnErrorSaysWhereAndAsksForNothing(t *testing.T) {
	schema := igluSchema(t)
	for _, c := range []struct {
		name, body, path, message string
		schemaCannot              bool
	}{
		{"no version", "template: base", "version", "missing", false},
		{"another version", "version: 2", "version", "version 1", false},
		{"a version as text", `version: "1"`, "version", "whole number", false},
		{"not a mapping", "- version: 1", "", "keys and values", false},
		{"a shell line", "version: 1\nsetup:\n  - { name: a, run: uv sync }", "setup[0].run", "as a list", false},
		{"no program", "version: 1\nsetup:\n  - { name: a, run: [] }", "setup[0].run", "program", false},
		{"a program that is an option", `{version: 1, setup: [{name: a, run: ["-x"]}]}`, "setup[0].run", "not a program", true},
		{"a step without a name", `{version: 1, setup: [{run: ["a"]}]}`, "setup[0]", "needs a name", false},
		{"two hours", `{version: 1, setup: [{name: a, run: ["a"], timeout_minutes: 120}]}`, "setup[0].timeout_minutes", "at most 60", false},
		{"no time", `{version: 1, setup: [{name: a, run: ["a"], timeout_minutes: 0}]}`, "setup[0].timeout_minutes", "1 or more", false},
		{"a size as text", `{version: 1, size: {cores: "2"}}`, "size.cores", "whole number", false},
		{"no cores", `{version: 1, size: {cores: 0}}`, "size.cores", "1 or more", false},
		{"an upper-case id", `{version: 1, network: {egress_sets: [Docs]}}`, "network.egress_sets[0]", "an id", false},
		{"a mode", `{version: 1, data: [{source: a, mode: write}]}`, "data[0].mode", "read or read_write", false},
		{"no source", `{version: 1, data: [{mode: read}]}`, "data[0]", "source", false},
		{"an extension", `{version: 1, extensions: [python]}`, "extensions[0]", "extension's id", false},
		{"a lower-case variable", `{version: 1, env: {path: x}}`, "env.path", "upper-case", false},
		{"PATH", `{version: 1, env: {PATH: /tmp}}`, "env.PATH", "may not set", true},
		{"a shell without history, which command audit reads", `{version: 1, env: {HISTSIZE: "0"}}`, "env.HISTSIZE", "may not set", true},
		{"a preloaded library", `{version: 1, env: {LD_PRELOAD: x.so}}`, "env.LD_PRELOAD", "may not set", true},
		{"a proxy", `{version: 1, env: {HTTPS_PROXY: "http://x"}}`, "env.HTTPS_PROXY", "may not set", true},
		{"a long value", `{version: 1, env: {A: "` + strings.Repeat("x", 1025) + `"}}`, "env.A", "1 KB", false},
		{"a port", `{version: 1, sites: [{label: a, port: 70000}]}`, "sites[0].port", "65535", false},
		{"a site without a port", `{version: 1, sites: [{label: a}]}`, "sites[0]", "a label and a port", true},
		{"a key twice", "version: 1\ntemplate: a\ntemplate: b", "template", "twice", true},
		{"two documents", "version: 1\n---\nversion: 1", "", "one YAML document", true},
		{"not YAML", "version: [", "", "not YAML", true},
		{"nothing", "", "", "empty", true},
		{"too big", "version: 1\n# " + strings.Repeat("x", MaxBytes), "", "64 KB", true},
		{"too many steps", "version: 1\nsetup:\n" + strings.Repeat("  - { name: a, run: [a] }\n", 21), "setup", "at most 20", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Parse(File, []byte(c.body))
			if !slices.ContainsFunc(got.Errors, func(p Problem) bool { return p.Path == c.path && strings.Contains(p.Message, c.message) }) {
				t.Fatalf("errors %+v, want %q at %q", got.Errors, c.message, c.path)
			}
			if !reflect.DeepEqual(got.Config, Config{}) {
				t.Fatalf("it still asks for %+v", got.Config)
			}
			if c.schemaCannot {
				return
			}
			if err := check(t, schema, c.body); err == nil {
				t.Fatal("the JSON Schema allows it")
			}
		})
	}
}

func TestUnknownKeysAreWarnings(t *testing.T) {
	got := Parse(File, []byte("version: 1\ntempalte: base\nsize: { cores: 1, gpus: 2 }\n"))
	if len(got.Errors) != 0 || got.Config.Size.Cores != 1 || len(got.Warnings) != 2 ||
		got.Warnings[0] != (Problem{"tempalte", 2, "Iglu does not know this key and ignores it"}) || got.Warnings[1].Path != "size.gpus" {
		t.Fatalf("%+v", got)
	}
}

// A version YAML reads as a number stays as it was written.
func TestAnUnquotedVersionKeepsItsZero(t *testing.T) {
	if got := Parse(File, []byte("version: 1\nruntimes: { python: 3.10 }")); got.Config.Runtimes["python"] != "3.10" {
		t.Fatalf("%+v", got)
	}
}

// An igloo exported from Iglu works as a starting .iglu.yml (spec §13.4).
func TestAnExportedIglooWorksAsAFile(t *testing.T) {
	got := Parse(File, []byte(`version: 1
template: python-data
size: { cores: 2 }
sites:
  - { name: board, type: live_port, port: 8501, exposure: private }
  - { name: docs, type: static_live, folder: docs, exposure: private }
jobs:
  - { name: nightly, run: [python, a.py], cron: "0 7 * * *", notify_on: [failure] }
  - { name: report, notebook: a.ipynb, notify_on: null }
name: quant-lab
owner: olga@firm.example
settings: { igloos.cores: 2 }
`))
	if len(got.Errors) != 0 || !reflect.DeepEqual(got.Config.Sites, []Site{{Label: "board", Port: 8501}}) ||
		!reflect.DeepEqual(got.Config.Jobs, []Job{{"nightly", []string{"python", "a.py"}}}) {
		t.Fatalf("%+v", got)
	}
}

func TestDevcontainer(t *testing.T) {
	got := Parse(Devcontainer, []byte(`{
	// A comment, with "quotes" and a }
	"name": "Python", /* another
	one */
	"image": "mcr.microsoft.com/devcontainers/python:3.12",
	"customizations": {
		"vscode": { "extensions": ["ms-python.python", "-dbaeumer.vscode-eslint", ], "settings": { "a": "// not a comment" } },
		"codespaces": {},
	},
	"postCreateCommand": "pip install -r requirements.txt && echo \"done\" // really",
	"forwardPorts": [8000, "db:5432"],
}`))
	want := Config{Extensions: []string{"ms-python.python"}, Sites: []Site{{Label: "Port 8000", Port: 8000}},
		Setup: []Step{{"postCreateCommand", []string{"/bin/sh", "-c", `pip install -r requirements.txt && echo "done" // really`}, 60}}}
	if len(got.Errors) != 0 || !reflect.DeepEqual(got.Config, want) || len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0].Message, "db:5432") ||
		!slices.Equal(got.Ignored, []string{"customizations.codespaces", "customizations.vscode.settings", "image"}) {
		t.Fatalf("%+v", got)
	}

	steps := Parse(Devcontainer, []byte(`{"postCreateCommand": {"b": ["npm", "ci"], "a": "make"}}`)).Config.Setup
	if len(steps) != 2 || steps[0].Name != "a" || !slices.Equal(steps[0].Run, []string{"/bin/sh", "-c", "make"}) || !slices.Equal(steps[1].Run, []string{"npm", "ci"}) {
		t.Fatalf("%+v", steps)
	}

	for body, message := range map[string]string{
		`{"postCreateCommand": 5}`:                                 "a command",
		`{"postCreateCommand": [""]}`:                              "name the program",
		`{"forwardPorts": [0]}`:                                    "not a port",
		`{"customizations": {"vscode": {"extensions": ["nope"]}}}`: "extension's id",
		`{"customizations": []}`:                                   "an object",
		`{"a": "`:                                                  "does not end",
		`{ /* `:                                                    "does not end",
		`[]`:                                                       "not JSON",
		`{} {}`:                                                    "follows its end",
	} {
		got := Parse(Devcontainer, []byte(body))
		if len(got.Errors) == 0 || !strings.Contains(got.Errors[0].Message, message) || !reflect.DeepEqual(got.Config, Config{}) {
			t.Errorf("%s: %+v", body, got)
		}
	}
}

// Every starter Iglu ships has a file both readers take, without a warning.
func TestTheStartersFilesAreRead(t *testing.T) {
	schema := igluSchema(t)
	files, err := filepath.Glob("../projects/starters/*/.iglu.yml")
	if err != nil || len(files) < 5 {
		t.Fatalf("%d files (%v)", len(files), err)
	}
	for _, f := range files {
		body, err := os.ReadFile(f) //nolint:gosec // G304: the repository's own files
		if err != nil {
			t.Fatal(err)
		}
		body = []byte(strings.ReplaceAll(string(body), "{{project}}", "demo"))
		if got := Parse(File, body); len(got.Errors)+len(got.Warnings) != 0 {
			t.Errorf("%s: %+v", f, got)
		}
		if err := check(t, schema, string(body)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	if err := check(t, schema, example); err != nil {
		t.Error(err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(example)
	f.Add("a: &a [*a]")
	f.Add("&a {version: 1, size: *a}")
	f.Add(`{"postCreateCommand": "x", // c
}`)
	f.Fuzz(func(_ *testing.T, body string) {
		Parse(File, []byte(body))
		Parse(Devcontainer, []byte(body))
	})
}

func igluSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()
	raw, err := os.ReadFile("../../schemas/iglu-yml.json")
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	r, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func check(t *testing.T, s *jsonschema.Resolved, body string) error {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return s.Validate(v)
}

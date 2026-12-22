package agent

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestExtensionsKeepsThePersonsSettingsAndTheTemplatesOwn(t *testing.T) {
	f, _ := testFiles(t)
	path := filepath.Join(f.Root, devHome, machineSettings)
	read := func() (allowed map[string]bool, other string) {
		t.Helper()
		raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			Allowed map[string]bool `json:"extensions.allowed"`
			Other   string          `json:"python.path"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatalf("%v in %s", err, raw)
		}
		return s.Allowed, s.Other
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: nil}); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(); got != nil {
		t.Errorf("no limit = %v", got)
	}

	own := filepath.Join(f.Root, agentapi.TemplateExtensions)
	if err := os.MkdirAll(filepath.Dir(own), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("iglu.iglu\nMS-python.python\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: map[string]bool{}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(); !maps.Equal(got, map[string]bool{"iglu.iglu": true, "ms-python.python": true}) {
		t.Errorf("none = %v", got)
	}

	if err := os.WriteFile(path, []byte(`{"python.path": "/opt/py", "extensions.allowed": {"*": true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: map[string]bool{"*": true, "github.copilot": false}}); err != nil {
		t.Fatal(err)
	}
	if got, other := read(); other != "/opt/py" || got["github.copilot"] || !got["*"] || !got["iglu.iglu"] {
		t.Errorf("merged = %v, python.path %q", got, other)
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: nil}); err != nil {
		t.Fatal(err)
	}
	if got, other := read(); got != nil || other != "/opt/py" {
		t.Errorf("lifted = %v, python.path %q", got, other)
	}

	// A file with comments is put aside, not lost.
	if err := os.WriteFile(path, []byte("// mine\n{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: map[string]bool{}}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(path + ".before-iglu"); err != nil || string(raw) != "// mine\n{}" { //nolint:gosec // G304: the test's own file
		t.Errorf("the person's file = %q, %v", raw, err)
	}
}

func TestExtensionsFollowsNoLinkOutOfTheHome(t *testing.T) {
	f, _ := testFiles(t)
	out := t.TempDir()
	if err := os.Symlink(out, filepath.Join(f.Root, devHome, ".local")); err != nil {
		t.Fatal(err)
	}
	if err := f.machine(agentapi.Config{ExtensionsAllowed: map[string]bool{}}); err == nil {
		t.Error("wrote through a link")
	}
	if left, _ := os.ReadDir(out); len(left) != 0 {
		t.Errorf("wrote %v outside the home", left)
	}
	// It is advisory: the igloo still gets the rest of its configuration.
	if _, err := f.apply(agentapi.Config{ExtensionsAllowed: map[string]bool{}}); err != nil {
		t.Errorf("apply = %v", err)
	}
}

func TestTheIgloosOwnEditorSettingsWinOverThePersons(t *testing.T) {
	f, _ := testFiles(t)
	path := filepath.Join(f.Root, devHome, machineSettings)
	read := func() map[string]any {
		t.Helper()
		raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err := f.machine(agentapi.Config{Proxy: "http://10.77.0.1:3128"}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got["telemetry.telemetryLevel"] != "off" || got["http.proxy"] != "http://10.77.0.1:3128" {
		t.Errorf("machine settings = %v", got)
	}
	if err := os.WriteFile(path, []byte(`{"telemetry.telemetryLevel": "all", "http.proxy": "http://elsewhere:1", "editor.tabSize": 2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.machine(agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got["telemetry.telemetryLevel"] != "off" || got["http.proxy"] != nil || got["editor.tabSize"] != 2.0 {
		t.Errorf("after a change by hand = %v", got)
	}
}

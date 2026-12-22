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
	if err := f.extensions(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("no limit still wrote the file: %v", err)
	}

	own := filepath.Join(f.Root, agentapi.TemplateExtensions)
	if err := os.MkdirAll(filepath.Dir(own), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, []byte("iglu.iglu\nMS-python.python\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.extensions(map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := read(); !maps.Equal(got, map[string]bool{"iglu.iglu": true, "ms-python.python": true}) {
		t.Errorf("none = %v", got)
	}

	if err := os.WriteFile(path, []byte(`{"python.path": "/opt/py", "extensions.allowed": {"*": true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.extensions(map[string]bool{"*": true, "github.copilot": false}); err != nil {
		t.Fatal(err)
	}
	if got, other := read(); other != "/opt/py" || got["github.copilot"] || !got["*"] || !got["iglu.iglu"] {
		t.Errorf("merged = %v, python.path %q", got, other)
	}
	if err := f.extensions(nil); err != nil {
		t.Fatal(err)
	}
	if got, other := read(); got != nil || other != "/opt/py" {
		t.Errorf("lifted = %v, python.path %q", got, other)
	}

	// A file with comments is put aside, not lost.
	if err := os.WriteFile(path, []byte("// mine\n{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.extensions(map[string]bool{}); err != nil {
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
	if err := f.extensions(map[string]bool{}); err == nil {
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

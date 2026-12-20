package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestReadPinsFromTheFilesReposUse(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"mise.toml":       "[env]\nX = \"1\"\n[tools]\npython = \"3.13\" # newest\nnode = [\"22.12.0\", \"20\"]\nruff = { version = \"0.8\" }\n",
		".tool-versions":  "# asdf\nnodejs 20.18.1\ngolang 1.23.4\njava temurin-21\n",
		".python-version": "3.11\n",
		".nvmrc":          "lts/*\n",
		"go.mod":          "module x\n\ngo 1.24\n\ntoolchain go1.24.3\n",
		"global.json":     `{"sdk": {"version": "10.0.405", "rollForward": "latestFeature"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]string{"python": "3.13", "node": "22.12.0", "go": "1.23.4", "java": "temurin-21", "dotnet": "10.0.405"}
	if got := readPins(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("pins = %v, want %v", got, want)
	}
}

func TestReadPinsFollowsNoLinkAndSkipsAliases(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("3.12\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, ".python-version")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".nvmrc"), []byte("lts/iron\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "go.mod"), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := readPins(dir); len(got) != 0 {
		t.Errorf("pins = %v, want none", got)
	}
}

func TestOverridesPointARepositoryAtTheAllowedVersion(t *testing.T) {
	work := t.TempDir()
	for _, d := range []string{"app/.git", "mine"} {
		if err := os.MkdirAll(filepath.Join(work, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(work, "mine", ".mise.local.toml"), []byte("[tools]\npython = \"3.13\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := Git{WorkDir: work, Run: func(ctx context.Context, argv, env []string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // the override script in a test folder
		cmd.Env = env
		return cmd.CombinedOutput()
	}}
	list := []agentapi.Override{{Dir: "app", Lang: "python", Version: "3.12.8", Pinned: "3.9"}, {Dir: "app", Lang: "node", Version: "22.12.0", Pinned: "18"},
		{Dir: "mine", Lang: "python", Version: "3.12.8", Pinned: "3.9"}}
	for range 2 { // writing again changes nothing
		if done := g.overrides(context.Background(), list); !reflect.DeepEqual(done, []string{"app/python", "app/node"}) {
			t.Errorf("done %v", done)
		}
	}
	toml, _ := os.ReadFile(filepath.Join(work, "app", ".mise.local.toml")) //nolint:gosec // a test folder
	if !strings.Contains(string(toml), "# python 3.9 is pinned; 3.12.8 is used.\n") || !strings.HasSuffix(string(toml), "[tools]\n\"python\" = \"3.12.8\"\n\"node\" = \"22.12.0\"\n") {
		t.Errorf("app's override:\n%s", toml)
	}
	if exclude, _ := os.ReadFile(filepath.Join(work, "app", ".git", "info", "exclude")); string(exclude) != "/.mise.local.toml\n" { //nolint:gosec // a test folder
		t.Errorf("exclude %q", exclude)
	}
	if mine, _ := os.ReadFile(filepath.Join(work, "mine", ".mise.local.toml")); string(mine) != "[tools]\npython = \"3.13\"\n" { //nolint:gosec // a test folder
		t.Errorf("the person's own file was changed: %s", mine)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
	if got := readPins(rootAt(t, dir)); !reflect.DeepEqual(got, want) {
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
	if got := readPins(rootAt(t, dir)); len(got) != 0 {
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
	g := Git{WorkDir: work, Run: func(ctx context.Context, argv, env []string, _ io.Writer) ([]byte, error) {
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

func TestPinsAreReadAgainForEveryRepositoryInTheWorkFolder(t *testing.T) {
	work := t.TempDir()
	for _, dir := range []string{"app/.git", "notes", ".hidden/.git"} {
		if err := os.MkdirAll(filepath.Join(work, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{"app/.python-version", "notes/.python-version", ".hidden/.python-version"} {
		if err := os.WriteFile(filepath.Join(work, file), []byte("3.13\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(work, "app"), filepath.Join(work, "link")); err != nil {
		t.Fatal(err)
	}
	s := &Server{Git: Git{WorkDir: work}}
	rec := httptest.NewRecorder()
	s.pins(rec, httptest.NewRequest(http.MethodGet, "/pins", nil))
	var got agentapi.Pins
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if want := map[string]map[string]string{"app": {"python": "3.13"}}; !reflect.DeepEqual(got.Repos, want) {
		t.Errorf("pins %v, want %v (only real repositories, no links)", got.Repos, want)
	}
}

func TestTheTerminalWarnsOnceInARepositoryWithAFallback(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	work := t.TempDir()
	repo, own := filepath.Join(work, "app"), filepath.Join(work, "mine")
	for _, dir := range []string{filepath.Join(repo, "src"), own} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(repo, ".mise.local.toml"): "# Written by Iglu (spec §12.22): this repository pins versions your firm's policy\n# does not allow, so the nearest allowed ones are used instead.\n# node 18 is pinned; 22.12.0 is used.\n[tools]\n\"node\" = \"22.12.0\"\n",
		filepath.Join(own, ".mise.local.toml"):  "# node 18 is pinned; 22.12.0 is used.\n[tools]\nnode = \"18\"\n",
		filepath.Join(work, "profile"):          pinWarning,
	}
	for name, text := range files {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := `. ./profile; cd mine; eval "$PROMPT_COMMAND"; cd ../app; eval "$PROMPT_COMMAND"; cd src; eval "$PROMPT_COMMAND"; echo told`
	cmd := exec.Command(bash, "--norc", "--noprofile", "-i", "-c", script) //nolint:gosec // a fixed test script
	cmd.Dir = work
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	text := string(out)
	if strings.Count(text, "Iglu: node 18 is pinned; 22.12.0 is used.") != 1 || strings.Count(text, "request access to Language versions") != 1 || !strings.Contains(text, "told") {
		t.Errorf("the terminal said:\n%s", text)
	}
}

func rootAt(t *testing.T, dir string) *os.Root {
	t.Helper()
	r, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

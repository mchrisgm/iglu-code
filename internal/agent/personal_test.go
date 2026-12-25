package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// personal is a server on a scratch home whose dev user is the test's own.
type personal struct {
	*Server
	home string
	// ran is what code-server was asked; list and fail are its answers.
	ran        []string
	list, fail string
}

func newPersonal(t *testing.T) *personal {
	t.Helper()
	f, _ := testFiles(t)
	p := &personal{Server: &Server{Files: f}, home: filepath.Join(f.Root, devHome)}
	p.Dev = func(ctx context.Context, dir string, argv []string) ([]byte, error) {
		if len(argv) > 3 && argv[3] == "code-server" {
			p.ran = append(p.ran, strings.Join(argv[4:], " "))
			if p.fail != "" {
				return []byte(p.fail), errors.New("exit status 1")
			}
			return []byte(p.list), nil
		}
		return runGroup(ctx, dir, argv, nil)
	}
	// Real git, reading the "remote" from a folder on disk.
	p.Git.Run = func(ctx context.Context, argv, env []string, _ io.Writer) ([]byte, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // G204: the agent's own git commands
		cmd.Env = append(slices.Clone(env), "GIT_CONFIG_NOSYSTEM=1")
		return cmd.CombinedOutput()
	}
	return p
}

func (p *personal) write(t *testing.T, rel, text string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(p.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func (p *personal) read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(p.home, rel)) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ship sets what the template brings.
func (p *personal) ship(t *testing.T, ids string) {
	t.Helper()
	path := filepath.Join(p.Files.Root, agentapi.TemplateExtensions)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(ids), 0o600); err != nil {
		t.Fatal(err)
	}
}

// post calls h with body and decodes a 200's answer into out.
func post(t *testing.T, h func(w *httptest.ResponseRecorder), out any) (int, string) {
	t.Helper()
	w := httptest.NewRecorder()
	h(w)
	if w.Code == 200 && out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, w.Body.String()
}

func (p *personal) export(t *testing.T) (agentapi.EditorSettings, int, string) {
	t.Helper()
	var got agentapi.EditorSettings
	code, body := post(t, func(w *httptest.ResponseRecorder) {
		p.exportSettings(w, httptest.NewRequest("POST", "/settings-sync/export", nil))
	}, &got)
	return got, code, body
}

func TestExportReadsThePersonsOwnSettingsAndExtensions(t *testing.T) {
	p := newPersonal(t)
	if got, code, body := p.export(t); code != 200 || len(got.Files) != 0 || len(got.Extensions) != 0 {
		t.Fatalf("a new igloo exports %+v (%d %s)", got, code, body)
	}

	p.write(t, editorUser+"/keybindings.json", "[]", 0o600)
	p.write(t, editorUser+"/snippets/python.json", `{"a": 1}`, 0o600)
	p.write(t, editorUser+"/snippets/notes.txt", "not a snippet", 0o600)
	p.write(t, editorUser+"/globalStorage/state.vscdb", "not a setting", 0o600)
	// Settings kept in ~/.dotfiles, linked by their full path in the igloo.
	p.write(t, ".dotfiles/vscode.json", `{"editor.tabSize": 2}`, 0o600)
	if err := os.Symlink("/home/dev/.dotfiles/vscode.json", filepath.Join(p.home, editorUser, "settings.json")); err != nil {
		t.Fatal(err)
	}
	p.ship(t, "iglu.iglu\nMS-python.python\n")
	p.list = "Extensions installed on this igloo:\niglu.iglu\nms-python.python\nVscodeVim.vim\nredhat.vscode-yaml\n"
	got, code, body := p.export(t)
	if code != 200 || len(got.Files) != 3 || got.Files["settings.json"] != `{"editor.tabSize": 2}` || got.Files["snippets/python.json"] != `{"a": 1}` {
		t.Errorf("files = %v (%d %s)", got.Files, code, body)
	}
	if !slices.Equal(got.Extensions, []string{"redhat.vscode-yaml", "vscodevim.vim"}) {
		t.Errorf("extensions = %v", got.Extensions)
	}
}

func TestExportRefusesRatherThanLeavesOut(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "shadow")
	if err := os.WriteFile(outside, []byte("root:x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		make func(p *personal, path string) error
		want string
	}{
		"a link out of the home": {func(_ *personal, path string) error { return os.Symlink(outside, path) }, "settings.json"},
		"a folder":               {func(_ *personal, path string) error { return os.Mkdir(path, 0o750) }, "not a regular file"},
		"too large": {func(_ *personal, path string) error {
			return os.WriteFile(path, bytes.Repeat([]byte("a"), 2<<20), 0o600)
		}, "larger than 1 MB"},
		"too much together": {func(p *personal, _ string) error {
			for i := range 4 {
				p.write(t, fmt.Sprintf("%s/snippets/%d.json", editorUser, i), strings.Repeat("a", 400<<10), 0o600)
			}
			return nil
		}, "larger than 1 MB"},
		"no folder of snippets": {func(p *personal, _ string) error {
			return syscall.Mkfifo(filepath.Join(p.home, editorUser, "snippets"), 0o600)
		}, "snippets folder"},
		"not text":           {func(_ *personal, path string) error { return os.WriteFile(path, []byte("\xff\x00"), 0o600) }, "not a text file"},
		"code-server broken": {func(p *personal, _ string) error { p.fail = "boom"; return nil }, "cannot be listed"},
	} {
		p := newPersonal(t)
		p.write(t, editorUser+"/keybindings.json", "[]", 0o600)
		if err := tc.make(p, filepath.Join(p.home, editorUser, "settings.json")); err != nil {
			t.Fatal(err)
		}
		if _, code, body := p.export(t); code != 422 || !strings.Contains(body, tc.want) || strings.Contains(body, "root:x") {
			t.Errorf("%s = %d %q, want %q", name, code, body, tc.want)
		}
	}
}

func TestImportWritesOnlyEditorSettings(t *testing.T) {
	p := newPersonal(t)
	send := func(files map[string]string) int {
		body, err := json.Marshal(agentapi.EditorSettings{Files: files})
		if err != nil {
			t.Fatal(err)
		}
		code, _ := post(t, func(w *httptest.ResponseRecorder) {
			p.importSettings(w, httptest.NewRequest("POST", "/settings-sync/import", bytes.NewReader(body)))
		}, nil)
		return code
	}
	if code := send(map[string]string{"settings.json": `{"a": 1}`, "snippets/go.json": "{}"}); code != 204 {
		t.Fatalf("import = %d", code)
	}
	if got := p.read(t, editorUser+"/settings.json"); got != `{"a": 1}` {
		t.Errorf("settings.json = %q", got)
	}
	if info, err := os.Stat(filepath.Join(p.home, editorUser, "settings.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("settings.json is %v, %v; people keep tokens in it", info.Mode(), err)
	}
	if code := send(map[string]string{"../../../../.bashrc": "x"}); code != 400 {
		t.Errorf("a path out of the folder = %d", code)
	}

	// A folder dev turned into a link out of the home is refused.
	out := t.TempDir()
	if err := os.RemoveAll(filepath.Join(p.home, ".local")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(p.home, ".local")); err != nil {
		t.Fatal(err)
	}
	if code := send(map[string]string{"settings.json": "{}"}); code != 500 {
		t.Errorf("through a link = %d", code)
	}
	if left, _ := os.ReadDir(out); len(left) != 0 {
		t.Errorf("wrote %v outside the home", left)
	}
}

func TestInstallExtensionNamesOneExtension(t *testing.T) {
	p := newPersonal(t)
	install := func(id string) (int, string) {
		return post(t, func(w *httptest.ResponseRecorder) {
			p.installExtension(w, httptest.NewRequest("POST", "/settings-sync/extension", strings.NewReader(`{"id":"`+id+`"}`)))
		}, nil)
	}
	p.ship(t, "MS-python.python\n")
	if code, body := install("ms-python.python"); code != 200 || !strings.Contains(body, `"shipped":true`) || len(p.ran) != 0 {
		t.Errorf("one the template brings = %d %s, ran %v", code, body, p.ran)
	}
	if code, body := install("vscodevim.vim"); code != 200 || !strings.Contains(body, `"shipped":false`) || !slices.Equal(p.ran, []string{"--install-extension vscodevim.vim"}) {
		t.Errorf("install = %d %s, ran %v", code, body, p.ran)
	}
	for _, id := range []string{"--uninstall-extension", "/tmp/a.vsix", "a.b c", ""} {
		if code, _ := install(id); code != 400 {
			t.Errorf("%q = %d", id, code)
		}
	}
	p.fail = "Installing extensions...\nExtension 'a.b' not found.\n"
	if code, body := install("a.b"); code != 422 || !strings.Contains(body, "Extension 'a.b' not found.") {
		t.Errorf("a missing extension = %d %q", code, body)
	}
}

// dotfilesRepo makes a repository to clone, by path.
func dotfilesRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		mode := os.FileMode(0o600)
		if strings.HasPrefix(text, "#!") {
			mode = 0o700
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own commands
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

func (p *personal) apply(t *testing.T, ctx context.Context, url, script string) agentapi.DotfilesResult { //nolint:revive // t first, as in every helper here
	t.Helper()
	home, err := openHome(p.Files.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = home.Close() }()
	return p.applyDotfiles(ctx, home, agentapi.DotfilesRequest{URL: url, Script: script})
}

func TestDotfilesRunsTheScript(t *testing.T) {
	p := newPersonal(t)
	secrets := filepath.Join(p.Files.Root, agentapi.SecretsFile)
	if err := os.MkdirAll(filepath.Dir(secrets), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secrets, []byte("export API_KEY='hunter2hunter2'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo := dotfilesRepo(t, map[string]string{
		"install.sh":    "#!/bin/bash\npwd > ran; echo done with hunter2hunter2\nsleep 60 & \n",
		"setup/not.sh":  "echo not executable, run by bash\n",
		"setup/fail.sh": "#!/bin/sh\necho half way\nexit 3\n",
		".bashrc":       "# mine\n",
	})
	at := time.Now()
	got := p.apply(t, t.Context(), repo, "install.sh")
	if got.Problem != "" || got.Script != "install.sh" || got.Output != "done with [masked]" || len(got.Linked) != 0 {
		t.Errorf("install.sh = %+v", got)
	}
	if took := time.Since(at); took > 20*time.Second {
		t.Errorf("waited %v for a program the script left running", took)
	}
	if got := strings.TrimSpace(p.read(t, ".dotfiles/ran")); got != filepath.Join(p.home, ".dotfiles") {
		t.Errorf("ran in %q", got)
	}
	// Asked again after Iglu stopped halfway, it uses the clone it has.
	if got := p.apply(t, t.Context(), repo, "setup/not.sh"); got.Problem != "" || got.Output != "not executable, run by bash" {
		t.Errorf("setup/not.sh = %+v", got)
	}
	if got := p.apply(t, t.Context(), repo, "setup/fail.sh"); !strings.Contains(got.Problem, "setup/fail.sh failed: exit status 3") || got.Output != "half way" {
		t.Errorf("setup/fail.sh = %+v", got)
	}
	if got := p.apply(t, t.Context(), "https://github.com/a/other", "install.sh"); !strings.Contains(got.Problem, "already there") {
		t.Errorf("another repository over it = %+v", got)
	}
}

func TestDotfilesStopsAScriptThatHangs(t *testing.T) {
	p := newPersonal(t)
	repo := dotfilesRepo(t, map[string]string{"install.sh": "#!/bin/bash\n(sleep 5; touch ~/late; touch late) &\nsleep 60\n"})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if got := p.apply(t, ctx, repo, "install.sh"); !strings.Contains(got.Problem, "was stopped") {
		t.Errorf("a script that hangs = %+v", got)
	}
	time.Sleep(4 * time.Second)
	if _, err := os.Stat(filepath.Join(p.home, ".dotfiles/late")); err == nil {
		t.Error("what the script started went on after it was stopped")
	}
}

func TestDotfilesLinksTheKnownFilesWithoutAScript(t *testing.T) {
	p := newPersonal(t)
	p.write(t, ".bashrc", "# the igloo's\n", 0o600)
	repo := dotfilesRepo(t, map[string]string{".bashrc": "# mine\n", ".vimrc": "set nu\n", ".zshrc": "# not linked\n"})
	for range 2 { // the second time changes nothing
		got := p.apply(t, t.Context(), repo, "install.sh")
		if got.Problem != "" || got.Script != "" || !slices.Equal(got.Linked, []string{".bashrc", ".vimrc"}) {
			t.Fatalf("linked = %+v", got)
		}
	}
	if got := p.read(t, ".bashrc"); got != "# mine\n" {
		t.Errorf(".bashrc = %q", got)
	}
	if got := p.read(t, ".bashrc.before-dotfiles"); got != "# the igloo's\n" {
		t.Errorf("the igloo's own .bashrc = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(p.home, ".zshrc")); err == nil {
		t.Error(".zshrc was linked")
	}
}

func TestDotfilesSaysWhyACloneFailed(t *testing.T) {
	p := newPersonal(t)
	p.write(t, ".dotfiles.iglu-new/half", "a clone cut short", 0o600)
	if got := p.apply(t, t.Context(), filepath.Join(t.TempDir(), "none"), "install.sh"); !strings.Contains(got.Problem, "was not cloned") {
		t.Errorf("a missing repository = %+v", got)
	}
	if got := p.apply(t, t.Context(), dotfilesRepo(t, map[string]string{".vimrc": "\n"}), "install.sh"); got.Problem != "" {
		t.Errorf("the next try = %+v", got)
	}
}

func TestAWindowsIglooRunsTheScriptMadeForIt(t *testing.T) {
	p := newPersonal(t)
	p.Windows = &Windows{Public: `/ProgramData/Iglu/public`}
	var ran []string
	p.Dev = func(_ context.Context, _ string, argv []string) ([]byte, error) {
		ran = argv
		return nil, nil
	}
	req := agentapi.DotfilesRequest{Script: "setup/install.sh"}
	for _, step := range []struct{ file, script, runs string }{
		{"setup/install.sh", "setup/install.sh", "/Program Files/Git/bin/bash.exe ./setup/install.sh"},
		{"setup/install.ps1", "setup/install.ps1", "powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -File ./setup/install.ps1"},
	} {
		p.write(t, dotfilesDir+"/"+step.file, "script", 0o600)
		home, err := openHome(p.Files.Root)
		if err != nil {
			t.Fatal(err)
		}
		p.Git.Run = func(context.Context, []string, []string, io.Writer) ([]byte, error) { return nil, nil } // it is there already
		got := p.applyDotfiles(t.Context(), home, req)
		_ = home.Close()
		if got.Script != step.script || got.Problem != "" || strings.Join(ran, " ") != step.runs {
			t.Errorf("%+v ran %q", got, ran)
		}
	}
	if _, err := p.asEditor(t.Context(), "--list-extensions"); err != nil || strings.Join(ran, " ") != "/Program Files/Microsoft VS Code/bin/code.cmd --list-extensions" {
		t.Errorf("%v, ran %q", err, ran)
	}
}

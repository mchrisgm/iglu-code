package agent

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// EndUser, RemoveUser, Contents, Generalise and Overwrite note the order they are asked in.
func (m *fakeMachine) EndUser(context.Context, string, string) error {
	m.publishing = append(m.publishing, "end user")
	return nil
}

func (m *fakeMachine) RemoveUser(_ context.Context, _, home, ca string) error {
	m.publishing = append(m.publishing, "remove user", ca)
	return os.RemoveAll(home)
}

func (m *fakeMachine) Contents(context.Context) (*agentapi.Contents, error) {
	m.publishing = append(m.publishing, "contents")
	return &agentapi.Contents{Programs: []agentapi.Installed{{Name: "Git", Version: "2.56.1.2"}}}, nil
}

func (m *fakeMachine) Generalise(context.Context) error {
	m.publishing = append(m.publishing, "generalise")
	return m.unready
}

func (m *fakeMachine) Overwrite(context.Context) error {
	m.publishing = append(m.publishing, "overwrite")
	return nil
}

// livedInWindows is a Windows igloo that a person has worked in.
func livedInWindows(t *testing.T) (*personal, *fakeMachine) {
	t.Helper()
	w, m, _ := windowsIgloo(t)
	drive := filepath.Join(w.Home, "../..")
	p := &personal{Server: &Server{Windows: w, Dir: w.State, Files: Files{Home: w.Home, Windows: true}}, home: w.Home}
	for name, text := range map[string]string{ //nolint:gosec // G101: made-up ones, for the test to look for
		"NTUSER.DAT": "registry", "ntuser.dat.LOG1": "registry",
		".ssh/id_ed25519": "key", ".bash_history": "export TOKEN=abc", ".gitconfig": "[user]", ".aws/credentials": "x",
		".vscode/extensions/x/package.json": "{}", ".cargo/bin/tool.exe": "MZ", "tools/tool.exe": "MZ",
		"work/notes.md": "private", "Desktop/plan.xlsx": "private", "OneDrive - Firm/a.docx": "private",
		"Documents/letter.docx": "private", "Documents/WindowsPowerShell/Modules/x/x.psm1": "function x {}",
		"AppData/Local/Programs/App/app.exe": "MZ", "AppData/Local/R/win-library/4.6/dplyr/DESCRIPTION": "Package: dplyr",
		"AppData/Local/Google/Chrome/User Data/Default/Cookies": "session", "AppData/Local/Temp/a.csv": "1,2",
		"AppData/Roaming/Code/User/settings.json": "{}", "AppData/Roaming/pip/pip.ini": "index-url = https://a:b@x",
		"AppData/Roaming/uv/data/tools/ruff/ruff.exe": "MZ", "AppData/Roaming/uv/data/credentials/credentials.toml": "password",
		"AppData/Roaming/Microsoft/Windows/PowerShell/PSReadLine/ConsoleHost_history.txt": "secret",
		"AppData/Roaming/Microsoft/AddIns/tool.xlam":                                      "PK",
	} {
		put(t, filepath.Join(w.Home, name), text)
	}
	for name, text := range map[string]string{
		"mac": copyMAC, "token": "agent-secret", "drives.json": "{}", LogFile: "GET /?token=abc", "enrol.key": "official key",
	} {
		put(t, filepath.Join(w.State, name), text)
	}
	for _, name := range []string{"$Recycle.Bin/S-1/a.docx", "Windows/Temp/setup.log", "ProgramData/Iglu/hooks/blocked", "Program Files/Tool/tool.exe"} {
		put(t, filepath.Join(drive, name), "x")
	}
	return p, m
}

func TestAWindowsIglooIsCleanedForATeamTemplate(t *testing.T) {
	p, m := livedInWindows(t)
	p.cloneIn(t, "projects/tool")
	p.cloneIn(t, ".pyenv")
	w, req := p.Windows, cleanRequest(t)
	code, body, got := p.sanitised(t, req)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if want := []string{"end user", "remove user", req.CA, "overwrite", "contents", "generalise", "overwrite"}; !slices.Equal(m.publishing, want) {
		t.Errorf("the steps are %q", m.publishing)
	}
	if got.Contents == nil || got.Contents.Programs[0].Name != "Git" {
		t.Errorf("the contents are %+v", got.Contents)
	}

	// Whatever is left on the drive.
	var left []string
	drive := filepath.Join(w.Home, "../..")
	err := filepath.WalkDir(drive, func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(name, "/.git/") {
			rel, _ := filepath.Rel(drive, name)
			left = append(left, rel)
		}
		return err
	})
	const state = "ProgramData/Iglu/state/"
	want := []string{
		"Program Files/Tool/tool.exe", state + "agent.log", state + "build-id", state + "enrol.key",
		state + "home/.cargo/bin/tool.exe", state + "home/.vscode/extensions/x/package.json",
		state + "home/AppData/Local/Programs/App/app.exe", state + "home/AppData/Local/R/win-library/4.6/dplyr/DESCRIPTION",
		state + "home/AppData/Roaming/Microsoft/AddIns/tool.xlam", state + "home/AppData/Roaming/uv/data/tools/ruff/ruff.exe",
		state + "home/Documents/WindowsPowerShell/Modules/x/x.psm1", state + "home/tools/tool.exe", state + "mac",
	}
	if err != nil || !slices.Equal(left, want) {
		t.Errorf("%v, left:\n%s", err, strings.Join(left, "\n"))
	}
	if log := readFile(t, filepath.Join(w.State, LogFile)); strings.Contains(log, "token") {
		t.Errorf("the log has %q", log)
	}
	if key, id := readFile(t, filepath.Join(w.State, "enrol.key")), readFile(t, filepath.Join(w.State, "build-id")); key != req.EnrolKey || id != req.BuildID {
		t.Errorf("the template enrols with %q as %q", key, id)
	}
	if cfg := readFile(t, filepath.Join(w.State, "home/.pyenv/.git/config")); cfg == "" || strings.Contains(cfg, "token123") {
		t.Errorf("the kept clone has the settings %q", cfg)
	}
	files := map[string]int{}
	for _, item := range got.Items {
		files[item.What] = item.Files
	}
	for what, n := range map[string]int{agentapi.CleanSSH: 1, agentapi.CleanHistory: 1, agentapi.CleanPrograms: 6, agentapi.CleanAgent: 3} {
		if files[what] != n {
			t.Errorf("%d files of %s, want %d", files[what], what, n)
		}
	}

	// The next igloo's user gets them, and keeps what Windows made for them.
	home := filepath.Join(t.TempDir(), "iglu")
	put(t, filepath.Join(home, "AppData/Local/Microsoft/x"), "new")
	put(t, filepath.Join(home, ".vscode/extensions/x/package.json"), "new")
	for range 2 {
		if err := moveIn(filepath.Join(w.State, keptHome), home); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := readFile(t, filepath.Join(home, "AppData/Local/Programs/App/app.exe")), readFile(t, filepath.Join(home, ".vscode/extensions/x/package.json")); a != "MZ" || b != "new" {
		t.Errorf("the new user has %q and %q", a, b)
	}
	if _, err := os.Stat(filepath.Join(w.State, keptHome)); !os.IsNotExist(err) {
		t.Errorf("the agent still has them: %v", err)
	}
}

func TestAWindowsIglooKeepsItsWorkFolderIfAsked(t *testing.T) {
	p, _ := livedInWindows(t)
	p.cloneIn(t, "work/tool")
	req := cleanRequest(t)
	req.KeepWork = true
	if code, body, got := p.sanitised(t, req); code != http.StatusOK || !got.KeptWork {
		t.Fatalf("%d %s", code, body)
	}
	kept := filepath.Join(p.Windows.State, keptHome)
	if readFile(t, filepath.Join(kept, "work/notes.md")) != "private" || strings.Contains(readFile(t, filepath.Join(kept, "work/tool/.git/config")), "token123") {
		t.Error("the work folder did not stay, or has the remotes of its clones")
	}
	if _, err := os.Stat(filepath.Join(kept, "Desktop")); !os.IsNotExist(err) {
		t.Error("what was on the desktop stays")
	}
}

func TestAWindowsIglooThatCannotBeCleanedSaysWhy(t *testing.T) {
	p, m := livedInWindows(t)
	m.unready = cannotClean{"Windows could not be made ready for new igloos."}
	if code, body, _ := p.sanitised(t, cleanRequest(t)); code != http.StatusUnprocessableEntity || !strings.Contains(body, "Windows could not be made ready") {
		t.Errorf("%d %s", code, body)
	}
	p, _ = livedInWindows(t)
	elsewhere := t.TempDir()
	put(t, filepath.Join(elsewhere, "App/app.exe"), "MZ")
	if err := os.RemoveAll(filepath.Join(p.home, "AppData/Local/Programs")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(p.home, "AppData/Local")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(p.home, "AppData/Local")); err != nil {
		t.Fatal(err)
	}
	if code, body, _ := p.sanitised(t, cleanRequest(t)); code != http.StatusUnprocessableEntity || !strings.Contains(body, "~/AppData/Local is a link") {
		t.Errorf("%d %s", code, body)
	}
}

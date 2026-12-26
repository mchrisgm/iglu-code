package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const copyMAC = "BC:24:11:00:00:07"

// lived is an igloo a person has worked in: a scratch root with what their
// programs, their repositories and Iglu left there.
func lived(t *testing.T) (*personal, *[]string) {
	t.Helper()
	p := newPersonal(t)
	var ran []string
	root := p.Files.Root
	p.Files.Home = p.home
	p.Dir = filepath.Join(root, "var/lib/iglu")
	p.StopDev = func(context.Context) error { ran = append(ran, "stop dev"); return nil }
	for name, text := range map[string]string{
		"var/lib/iglu/mac": copyMAC, "var/lib/iglu/token": "agent-secret", "var/lib/iglu/control.sha256": strings.Repeat("x", 32),
		"var/lib/iglu/ssh_host_ed25519_key": "host key",
		"etc/iglu/enrol.key":                "official key", "etc/machine-id": "0123456789abcdef\n",
		"usr/local/share/ca-certificates/iglu-internal-ca.crt": "old pin",
		"etc/skel/.bashrc":              "# the distribution's\n",
		"tmp/scratch/a.csv":             "1,2\n",
		"var/tmp/b":                     "b",
		"var/log/journal/x/system.jour": "GET /?token=abc",
		"var/spool/iglu-hooks/blocked":  "ruff",
		"var/spool/cron/crontabs/dev":   "0 7 * * * curl -H 'Authorization: x' https://a",
		"run/iglu/personal/PG_PASS":     "hunter2",
		"etc/sudoers.d/keep":            "root's own",
		"root/.bash_history":            "mysql -pabc\n",
		"var/lib/docker/volumes/db/a":   "rows",
		"var/lib/docker/containers/c":   "PGPASSWORD=abc",
		"var/lib/containerd/b":          "x",
		"var/lib/containers/b":          "x",
		"opt/tool/bin/tool":             "#!/bin/sh\n",
	} {
		put(t, filepath.Join(root, name), text)
	}
	for name, text := range map[string]string{ //nolint:gosec // G101: made-up ones, for the test to look for
		".bash_history": "export TOKEN=abc\n", ".python_history": "x\n", ".zsh_history": "y\n",
		".ssh/id_ed25519": "key", ".git-credentials": "https://a:b@github.com\n", ".gitconfig": "[user]\n\temail = a@firm.example\n",
		".netrc": "machine a login b password c", ".aws/credentials": "[default]", ".config/gh/hosts.yml": "oauth_token: a",
		".cache/pip/x": "x", ".profile": "PATH=$PATH:~/bin\n", "bin/tool": "#!/bin/sh\n",
		".dotfiles/.bashrc": "alias k=kubectl\n", ".dotfiles/.git/config": "[remote \"origin\"]\n",
		".local/share/code-server/User/settings.json":     "{}",
		".local/share/code-server/User/History/1/a.py":    "secret = 1",
		".local/share/code-server/extensions/x/pack.json": "{}",
		".vscode-server/data/User/History/1/b.py":         "secret = 2", // VS Code on the person's own computer keeps its copies here
		"work/notes.md": "private", ".local/share/docker/volumes/db/a": "rows", ".local/share/containers/storage/a": "x",
	} {
		p.write(t, name, text, 0o600)
	}
	if err := os.Symlink(".dotfiles/.bashrc", filepath.Join(p.home, ".bashrc")); err != nil {
		t.Fatal(err)
	}
	return p, &ran
}

// cloneIn makes a real clone with a commit, a token in its remote and a
// credential helper in its settings.
func (p *personal) cloneIn(t *testing.T, rel string) {
	t.Helper()
	dir := filepath.Join(p.home, rel)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=A", "-c", "user.email=a@firm.example", "commit", "-q", "--allow-empty", "-m", "first"},
		{"remote", "add", "origin", "https://x:token123@github.com/firm/repo.git"},
		{"config", "branch.main.remote", "origin"},
		{"config", "http.https://github.com/.extraheader", "Authorization: token123"},
		{"config", "core.sshCommand", "ssh -i ~/.ssh/token123"},
		{"config", "user.email", "a@firm.example"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // G204: the test's own commands
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

func (p *personal) there(rel string) bool {
	_, err := os.Lstat(filepath.Join(p.home, rel))
	return err == nil
}

func cleanRequest(t *testing.T) agentapi.SanitiseRequest {
	t.Helper()
	return agentapi.SanitiseRequest{MAC: copyMAC, BuildID: "team-quant-base-1a2b-3", EnrolKey: strings.Repeat("k", 43), CA: certPEM(t)}
}

func (p *personal) sanitised(t *testing.T, req agentapi.SanitiseRequest) (int, string, agentapi.SanitiseReport) {
	t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	p.sanitise(w, httptest.NewRequest(http.MethodPost, "/sanitise", bytes.NewReader(raw)))
	var got agentapi.SanitiseReport
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, w.Body.String(), got
}

func TestSanitiseRemovesThePersonAndWritesTheNewKey(t *testing.T) {
	p, ran := lived(t)
	p.cloneIn(t, "projects/tool")
	p.cloneIn(t, ".pyenv")
	req := cleanRequest(t)
	code, body, got := p.sanitised(t, req)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if len(*ran) == 0 || (*ran)[0] != "stop dev" {
		t.Error("dev's programs were not stopped first")
	}
	for _, gone := range []string{".bash_history", ".python_history", ".zsh_history", ".ssh", ".git-credentials", ".gitconfig", ".netrc", ".aws",
		".config/gh", ".cache", ".dotfiles", ".local/share/code-server/User", ".vscode-server", ".local/share/docker", ".local/share/containers", "work/notes.md", "projects/tool"} {
		if p.there(gone) {
			t.Errorf("~/%s is still there", gone)
		}
	}
	for _, kept := range []string{"work", "bin/tool", ".profile", ".local/share/code-server/extensions/x/pack.json", ".pyenv/.git/HEAD"} {
		if !p.there(kept) {
			t.Errorf("~/%s is gone", kept)
		}
	}
	if s := p.read(t, ".bashrc"); s != "# the distribution's\n" {
		t.Errorf(".bashrc, a link into the dotfiles, became %q", s)
	}
	root := p.Files.Root
	for _, gone := range []string{"var/lib/iglu/token", "var/lib/iglu/control.sha256", "var/lib/iglu/ssh_host_ed25519_key", "tmp/scratch", "var/tmp/b",
		"var/log/journal/x", "var/spool/iglu-hooks/blocked", "var/spool/cron/crontabs/dev", "run/iglu/personal", "root/.bash_history",
		"var/lib/docker/volumes", "var/lib/docker/containers", "var/lib/containerd/b", "var/lib/containers/b"} {
		if _, err := os.Lstat(filepath.Join(root, gone)); err == nil {
			t.Errorf("/%s is still there", gone)
		}
	}
	for name, want := range map[string]string{
		"etc/iglu/enrol.key": strings.Repeat("k", 43), "etc/iglu/build-id": "team-quant-base-1a2b-3", "etc/machine-id": "",
		"usr/local/share/ca-certificates/iglu-internal-ca.crt": req.CA, "opt/tool/bin/tool": "#!/bin/sh\n",
	} {
		b, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // G304: the test's own file
		if err != nil || string(b) != want {
			t.Errorf("/%s holds %q (%v)", name, b, err)
		}
	}
	if info, err := os.Stat(filepath.Join(root, "etc/iglu/enrol.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the enrolment key can be read by others: %v %v", info, err)
	}
	counts := map[string]int{}
	for _, i := range got.Items {
		counts[i.What] = i.Files
	}
	for _, what := range []string{agentapi.CleanHistory, agentapi.CleanSSH, agentapi.CleanGit, agentapi.CleanSignIns, agentapi.CleanDotfiles,
		agentapi.CleanEditor, agentapi.CleanSecrets, agentapi.CleanAgent, agentapi.CleanTemp, agentapi.CleanWork, agentapi.CleanGitRemotes} {
		if counts[what] == 0 {
			t.Errorf("the report has nothing under %s: %+v", what, got.Items)
		}
	}
	if got.KeptWork {
		t.Error("the report says the work was kept")
	}
	if strings.Contains(body, "netrc") || strings.Contains(body, "notes") {
		t.Errorf("the report names files: %s", body)
	}
	// Asked again after a lost answer, it does the same and says so.
	if code, body, _ := p.sanitised(t, cleanRequest(t)); code != http.StatusOK {
		t.Errorf("the second time: %d %s", code, body)
	}
}

func TestSanitiseKeepsTheWorkWithoutItsRemotes(t *testing.T) {
	p, _ := lived(t)
	p.cloneIn(t, "work/risk")
	p.cloneIn(t, "projects/tool")
	req := cleanRequest(t)
	req.KeepWork = true
	code, body, got := p.sanitised(t, req)
	if code != http.StatusOK || !got.KeptWork {
		t.Fatalf("%d %s", code, body)
	}
	if p.read(t, "work/notes.md") != "private" {
		t.Error("the work changed")
	}
	for _, repo := range []string{"work/risk", "projects/tool"} {
		for _, name := range []string{"config", "logs"} {
			out, _ := exec.Command("grep", "-r", "-e", "token123", "-e", "firm", filepath.Join(p.home, repo, ".git", name)).CombinedOutput() //nolint:gosec // G204: the test's own files
			if strings.Contains(string(out), "token123") || strings.Contains(string(out), "firm") {
				t.Errorf("%s/.git/%s still tells: %s", repo, name, out)
			}
		}
		cmd := exec.Command("git", "-C", filepath.Join(p.home, repo), "log", "--format=%s") //nolint:gosec // G204: the test's own files
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.home, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != "first\n" {
			t.Errorf("%s no longer works: %v %s", repo, err, out)
		}
	}
}

// A link on the way to a listed path would hide what it leads to, so the
// person is told instead.
func TestSanitiseRefusesWhatItCannotClean(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(t *testing.T, p *personal)
		says  string
	}{
		"a linked .config": {func(t *testing.T, p *personal) {
			if err := os.Rename(filepath.Join(p.home, ".config"), filepath.Join(p.home, "conf")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("conf", filepath.Join(p.home, ".config")); err != nil {
				t.Fatal(err)
			}
		}, "~/.config is a link"},
		"a linked work folder": {func(t *testing.T, p *personal) {
			if err := os.RemoveAll(filepath.Join(p.home, "work")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("/srv", filepath.Join(p.home, "work")); err != nil {
				t.Fatal(err)
			}
		}, "~/work is a link"},
		"linked sign-in details": {func(t *testing.T, p *personal) {
			if err := os.Rename(filepath.Join(p.home, ".aws"), filepath.Join(p.home, "keys")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("/home/dev/keys", filepath.Join(p.home, ".aws")); err != nil {
				t.Fatal(err)
			}
		}, "~/.aws is a link"},
		"a linked file": {func(t *testing.T, p *personal) {
			if err := os.Rename(filepath.Join(p.home, ".netrc"), filepath.Join(p.home, "bin/netrc")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("bin/netrc", filepath.Join(p.home, ".netrc")); err != nil {
				t.Fatal(err)
			}
		}, "~/.netrc is a link"},
	} {
		t.Run(name, func(t *testing.T) {
			p, _ := lived(t)
			tc.spoil(t, p)
			if code, body, _ := p.sanitised(t, cleanRequest(t)); code != http.StatusUnprocessableEntity || !strings.Contains(body, tc.says) {
				t.Errorf("%d %s", code, body)
			}
		})
	}
}

func TestSanitiseRemovesLinksIntoTheDotfilesAndNeverFollowsOne(t *testing.T) {
	p, _ := lived(t)
	outside := t.TempDir()
	put(t, filepath.Join(outside, "keep"), "mine")
	put(t, filepath.Join(p.home, ".dotfiles/config/gh/hosts.yml"), "token")
	if err := os.RemoveAll(filepath.Join(p.home, ".config")); err != nil {
		t.Fatal(err)
	}
	// Nothing stays behind of what leads nowhere, as a history that is not kept.
	for at, to := range map[string]string{".config": "/home/dev/.dotfiles/config", ".ssh-old": outside, ".cache/out": outside, ".lesshst": "/dev/null", ".pgpass": "/mnt/drive/pgpass"} { //nolint:gosec // G101: paths, no credentials
		if err := os.Symlink(to, filepath.Join(p.home, at)); err != nil {
			t.Fatal(err)
		}
	}
	if code, body, _ := p.sanitised(t, cleanRequest(t)); code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if p.there(".config") || p.there(".lesshst") || p.there(".pgpass") || !p.there(".ssh-old") {
		t.Error("the links are not as expected")
	}
	if b, err := os.ReadFile(filepath.Join(outside, "keep")); err != nil || string(b) != "mine" { //nolint:gosec // G304: the test's own file
		t.Errorf("a file outside the home folder changed: %q %v", b, err)
	}
}

// Sanitising removes a person's work, so only the copy Iglu names does it.
func TestSanitiseIsForTheNamedCopyAlone(t *testing.T) {
	p, ran := lived(t)
	for name, spoil := range map[string]func(*agentapi.SanitiseRequest){
		"another igloo's address": func(r *agentapi.SanitiseRequest) { r.MAC = "BC:24:11:00:00:08" },
		"no address":              func(r *agentapi.SanitiseRequest) { r.MAC = "" },
		"no key":                  func(r *agentapi.SanitiseRequest) { r.EnrolKey = "" },
		"a key of two lines":      func(r *agentapi.SanitiseRequest) { r.EnrolKey += "\nx" },
		"an odd build id":         func(r *agentapi.SanitiseRequest) { r.BuildID = "../a" },
		"no certificate":          func(r *agentapi.SanitiseRequest) { r.CA = "nonsense" },
	} {
		req := cleanRequest(t)
		spoil(&req)
		if code, _, _ := p.sanitised(t, req); code != http.StatusBadRequest && code != http.StatusConflict {
			t.Errorf("%s: %d", name, code)
		}
	}
	if len(*ran) != 0 || !p.there(".ssh/id_ed25519") || !p.there("work/notes.md") {
		t.Error("a refused request removed something")
	}
}

func TestStopAllEndsOnlyDevsPrograms(t *testing.T) {
	proc := t.TempDir()
	for pid, status := range map[string]string{
		"10": "Name:\tbash\nState:\tS (sleeping)\nUid:\t1000\t1000\t1000\t1000\n",
		"11": "Name:\tiglu-agent\nState:\tR (running)\nUid:\t0\t0\t0\t0\n",
		"12": "Name:\tnode\nState:\tZ (zombie)\nUid:\t1000\t1000\t1000\t1000\n",
		"13": "Name:\tsudo\nState:\tS (sleeping)\nUid:\t1000\t0\t0\t0\n",
		"14": "Name:\tpostgres\nState:\tS (sleeping)\nUid:\t10001\t10001\t10001\t10001\n",
	} {
		put(t, filepath.Join(proc, pid, "status"), status)
	}
	var killed []int
	err := stopAll(proc, 1000, func(pid int, _ syscall.Signal) error {
		killed = append(killed, pid)
		return os.RemoveAll(filepath.Join(proc, strconv.Itoa(pid)))
	})
	slices.Sort(killed)
	if err != nil || !slices.Equal(killed, []int{10, 13}) {
		t.Errorf("killed %v, %v", killed, err)
	}
	put(t, filepath.Join(proc, "10", "status"), "Uid:\t1000\n")
	if err := stopAll(proc, 1000, func(int, syscall.Signal) error { return nil }); err == nil {
		t.Error("a program that does not end was not reported")
	}
}

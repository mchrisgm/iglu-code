package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// commandsIn is a Commands over a scratch root, its reports going to sent.
func commandsIn(t *testing.T) (*Commands, *[]agentapi.CommandEvents, *int) {
	t.Helper()
	dir, err := os.MkdirTemp("", "cmds") // short: socket paths are limited to 108 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	for name, text := range map[string]string{"etc/bash.bashrc": "# Debian's own\nPS1='$ '\n", agentapi.SecretsFile: "export FIRM_KEY='s3cr3t-value'\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	sent, code := new([]agentapi.CommandEvents), new(int)
	*code = http.StatusNoContent
	return &Commands{
		Root: dir, State: filepath.Join(dir, "command-audit.json"), Socket: filepath.Join(dir, "commands.sock"), Group: os.Getgid(), Every: 20 * time.Millisecond, shells: linuxShells, Secrets: func() []string { return secretValues(dir) },
		Report: func(_ context.Context, b agentapi.CommandEvents) (int, error) {
			mu.Lock()
			defer mu.Unlock()
			if *code == 0 {
				return 0, errors.New("Iglu does not answer")
			}
			*sent = append(*sent, b)
			return *code, nil
		},
	}, sent, code
}

func events(sent []agentapi.CommandEvents) int {
	n := 0
	for _, b := range sent {
		n += len(b.Events)
	}
	return n
}

// reported is events while c's own sender may still be adding to sent.
func reported(c *Commands, sent *[]agentapi.CommandEvents) int {
	c.reporting.Lock()
	defer c.reporting.Unlock()
	return events(*sent)
}

func TestCommandAuditInstallsItsHookOnlyWhileOn(t *testing.T) {
	c, _, _ := commandsIn(t)
	bashrc := filepath.Join(c.Root, "etc/bash.bashrc")
	before, _ := os.ReadFile(bashrc) //nolint:gosec // the test's own folder
	for range 2 {                    // the second changes nothing
		if err := c.set(true, nil); err != nil {
			t.Fatal(err)
		}
	}
	text, _ := os.ReadFile(bashrc) //nolint:gosec // the test's own folder
	if !strings.HasPrefix(string(text), string(before)) || strings.Count(string(text), hookFile) != 2 {
		t.Errorf("bash.bashrc = %q", text)
	}
	for _, f := range []string{hookFile, "/etc/profile.d/iglu-command-audit.sh"} {
		if info, err := os.Stat(filepath.Join(c.Root, f)); err != nil || info.Mode().Perm() != 0o644 {
			t.Errorf("%s: %v, %v", f, info, err)
		}
	}
	if _, err := os.Stat(filepath.Join(c.Root, "etc/zsh/zshrc")); err == nil {
		t.Error("zsh is not installed, but got a zshrc")
	}
	// The agent keeps the setting over a restart.
	again := &Commands{Root: c.Root, State: c.State, shells: linuxShells}
	if again.load(); !again.on {
		t.Error("the setting was lost with the agent's restart")
	}
	if err := c.set(false, nil); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(bashrc); string(text) != string(before) { //nolint:gosec // the test's own folder
		t.Errorf("bash.bashrc after = %q", text)
	}
	if _, err := os.Stat(filepath.Join(c.Root, hookFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the hook is still there: %v", err)
	}
}

// PowerShell reads one file for everybody, which mostly is not there. The newer
// PowerShell is not in the template.
func TestCommandAuditInPowerShell(t *testing.T) {
	c, _, _ := commandsIn(t)
	c.shells = windowsShells
	own, seven := filepath.Join(c.Root, windowsShells.files[0]), filepath.Join(c.Root, windowsShells.files[1])
	if err := os.MkdirAll(filepath.Dir(own), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, own); got != "& 'C:\\ProgramData\\Iglu\\public\\command-audit.ps1'\r\n" || !strings.Contains(readFile(t, filepath.Join(c.Root, windowsShells.at)), "iglu-commands") {
		t.Errorf("profile.ps1 is %q", got)
	}
	if _, err := os.Stat(filepath.Dir(seven)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("PowerShell 7 is not installed, but has a folder: %v", err)
	}
	// The firm installs PowerShell 7, with a profile of its own.
	if err := errors.Join(os.MkdirAll(filepath.Dir(seven), 0o750), os.WriteFile(seven, []byte("$a = 1\r\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if c.restore(); !strings.HasPrefix(readFile(t, seven), "$a = 1\r\n& '") {
		t.Errorf("its profile is %q", readFile(t, seven))
	}
	if err := c.set(false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(own); !errors.Is(err, os.ErrNotExist) || readFile(t, seven) != "$a = 1\r\n" {
		t.Errorf("the hook is left behind: %v, %q", err, readFile(t, seven))
	}
}

func TestCommandsTypedInBashAreReportedRedacted(t *testing.T) {
	c, sent, _ := commandsIn(t)
	if err := c.set(true, append([]string{`CUST\d+`}, agentapi.DefaultRedaction...)); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := c.Listen(ctx); err != nil {
		t.Fatal(err)
	}
	hook, _ := os.ReadFile(filepath.Join(c.Root, hookFile))
	rc := filepath.Join(c.Root, "rc")
	if err := os.WriteFile(rc, []byte("HISTCONTROL=ignoreboth\n"+strings.ReplaceAll(string(hook), agentapi.CommandSocket, c.Socket)), 0o600); err != nil { //nolint:gosec // the test's own folder
		t.Fatal(err)
	}
	home := t.TempDir()
	sh := exec.CommandContext(ctx, "bash", "--rcfile", rc, "-i") //nolint:gosec // the test's own folder
	sh.Dir, sh.Env = home, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "HISTFILE=" + home + "/history"}
	sh.Stdin = strings.NewReader(strings.Join([]string{
		"cd /tmp", "(exit 7)", "echo status=$?", " echo from a space", "echo same", "echo same", "",
		"true --token abc -H s3cr3t-value CUST42", "printf 'a\\tb\nc'", "true; exit 0", "",
	}, "\n"))
	out, err := sh.CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "Commands typed in this terminal are recorded.") || !strings.Contains(string(out), "status=7") {
		t.Errorf("the terminal said:\n%s", out)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if c.Flush(ctx); reported(c, sent) == 9 {
			break
		}
	}
	var got []string
	for _, b := range *sent {
		for _, e := range b.Events {
			got = append(got, e.Command)
			if e.ID == "" || time.Since(e.At) > time.Minute || e.TTY == "" {
				t.Errorf("event = %+v", e)
			}
			if where := map[bool]string{true: home, false: "/tmp"}[e.Command == "cd /tmp"]; e.Dir != where {
				t.Errorf("%s ran in %q, want %q", e.Command, e.Dir, where)
			}
			if want := map[bool]int{true: 7}[e.Command == "(exit 7)"]; e.ExitCode != want {
				t.Errorf("%s: exit code %d", e.Command, e.ExitCode)
			}
		}
	}
	want := []string{"cd /tmp", "(exit 7)", "echo status=$?", " echo from a space", "echo same", "echo same", "true --token [masked] -H [masked] [masked]", "printf 'a\\tb\nc'", "true; exit 0"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("reported %q\nwant     %q", got, want)
	}
	history, _ := os.ReadFile(home + "/history") //nolint:gosec // the test's own folder
	if strings.Contains(string(history), "from a space") || strings.Count(string(history), "echo same") != 1 {
		t.Errorf("history kept what HISTCONTROL left out:\n%s", history)
	}
}

// CI may have no zsh; igloos have it when their template installs it.
func TestCommandsTypedInZshAreReported(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh is not installed")
	}
	c, sent, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := c.Listen(ctx); err != nil {
		t.Fatal(err)
	}
	hook, _ := os.ReadFile(filepath.Join(c.Root, hookFile))
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte("setopt HIST_IGNORE_SPACE\n"+strings.ReplaceAll(string(hook), agentapi.CommandSocket, c.Socket)), 0o600); err != nil { //nolint:gosec // the test's own folder
		t.Fatal(err)
	}
	sh := exec.CommandContext(ctx, "zsh", "-i")
	sh.Dir, sh.Env = home, []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	sh.Stdin = strings.NewReader("cd /tmp\n(exit 7)\necho status=$?\n echo from a space\n\ntrue --token abc\nprintf 'a\\tb\nc'\ntrue; exit 0\n")
	out, err := sh.CombinedOutput()
	if err != nil {
		t.Fatalf("zsh: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "Commands typed in this terminal are recorded.") || !strings.Contains(string(out), "status=7") {
		t.Errorf("the terminal said:\n%s", out)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && reported(c, sent) < 7; time.Sleep(10 * time.Millisecond) {
		c.Flush(ctx)
	}
	var got []string
	for _, b := range *sent {
		for _, e := range b.Events {
			got = append(got, fmt.Sprintf("%s: %s (%d)", strings.Replace(e.Dir, home, "~", 1), e.Command, e.ExitCode))
		}
	}
	want := []string{"~: cd /tmp (0)", "/tmp: (exit 7) (7)", "/tmp: echo status=$? (0)", "/tmp:  echo from a space (0)", "/tmp: true --token [masked] (0)", "/tmp: printf 'a\\tb\nc' (0)", "/tmp: true; exit 0 (0)"}
	if !slices.Equal(got, want) {
		t.Errorf("reported %q\nwant     %q", got, want)
	}
}

func TestCommandsWaitForIgluAndCountWhatIsLost(t *testing.T) {
	c, sent, code := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	line := []byte("<13>Dec 22 20:00:00 iglu-command: 1700000000\t0\t/dev/pts/0\t/home/dev\tmake")
	*code = 0
	for range maxCommands + 3 {
		c.take(line)
	}
	c.Flush(t.Context())
	*code = http.StatusNoContent
	c.Flush(t.Context())
	if len(*sent) != 1 || len((*sent)[0].Events) != agentapi.MaxCommandEvents || (*sent)[0].Lost != 3 {
		t.Fatalf("after Iglu came back: %d reports, %d lost", len(*sent), (*sent)[0].Lost)
	}
	*code = http.StatusConflict // turned off at Iglu
	c.Flush(t.Context())
	if want := maxCommands - 2*agentapi.MaxCommandEvents; len(c.kept) != want {
		t.Errorf("kept %d after a refusal, want %d", len(c.kept), want)
	}
	// Noise, and anything after the setting goes off, is dropped.
	before := len(c.kept)
	for _, bad := range []string{"", "iglu-command: x", "<13>x iglu-command: 17\tx\t\t\tmake", "<13>x iglu-command: 17\t0\t\t\t"} {
		c.take([]byte(bad))
	}
	if len(c.kept) != before {
		t.Errorf("noise was kept: %+v", c.kept[before:])
	}
	if err := c.set(false, nil); err != nil {
		t.Fatal(err)
	}
	if c.take(line); len(c.kept) != 0 {
		t.Errorf("%d commands kept with command audit off", len(c.kept))
	}
}

func TestALongOrUnprintableCommandIsMadeStorable(t *testing.T) {
	c, _, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	c.take([]byte("<13>x iglu-command: 1700000000\t0\tnot a tty\t/a\\tb\\\\n\techo \x1b[31m\xff\\nTOKEN=abc " + strings.Repeat("é", agentapi.MaxCommandLine)))
	e := c.kept[0]
	if e.Dir != "/a\tb\\n" || !strings.HasPrefix(e.Command, "echo \ufffd[31m\ufffd\nTOKEN=[masked] éé") || len([]rune(e.Command)) != agentapi.MaxCommandLine || !strings.HasSuffix(e.Command, "…") {
		t.Errorf("event = %q in %q (%d characters)", e.Command[:60], e.Dir, len([]rune(e.Command)))
	}
}

func TestAReportStaysUnderIglusSizeLimit(t *testing.T) {
	c, sent, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	for range agentapi.MaxCommandEvents {
		c.take([]byte("<13>x iglu-command: 1700000000\t0\t/dev/pts/0\t/home/dev\t" + strings.Repeat("<", agentapi.MaxCommandLine))) // six bytes each as JSON
	}
	c.Flush(t.Context())
	raw, err := json.Marshal((*sent)[0])
	if n := len((*sent)[0].Events); err != nil || len(raw) > 1<<20 || n == 0 || n+len(c.kept) != agentapi.MaxCommandEvents {
		t.Errorf("a report of %d commands is %d bytes, %d wait (%v)", n, len(raw), len(c.kept), err)
	}
}

// dev can write to the socket, so a made-up time must not stop the reports
// of the commands around it.
func TestATimeThatCannotBeIsReplaced(t *testing.T) {
	c, sent, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{"999999999999", "-62135596800", "0"} {
		c.take([]byte("<13>x iglu-command: " + at + "\t0\t\t\tmake " + at))
	}
	c.Flush(t.Context())
	if _, err := json.Marshal((*sent)[0]); err != nil || len((*sent)[0].Events) != 3 {
		t.Fatalf("a report of %d commands: %v", len((*sent)[0].Events), err)
	}
	for _, e := range (*sent)[0].Events {
		if d := time.Since(e.At); d < 0 || d > time.Minute {
			t.Errorf("%s was typed at %s", e.Command, e.At)
		}
	}
}

func TestStoppingSendsAllThatWaitsOrCountsIt(t *testing.T) {
	c, sent, code := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	line := []byte("<13>x iglu-command: 1700000000\t0\t\t\tmake")
	for range 2*agentapi.MaxCommandEvents + 1 {
		c.take(line)
	}
	c.Close(t.Context())
	if len(*sent) != 3 || events(*sent) != 2*agentapi.MaxCommandEvents+1 {
		t.Errorf("%d reports of %d commands", len(*sent), events(*sent))
	}
	*code = 0 // Iglu is down
	c.take(line)
	c.take(line)
	c.Close(t.Context())
	*code = http.StatusNoContent
	again := &Commands{Root: c.Root, State: c.State, Report: c.Report}
	again.load()
	again.Close(t.Context())
	if last := (*sent)[len(*sent)-1]; last.Lost != 2 || len(last.Events) != 0 {
		t.Errorf("after the restart: %+v", last)
	}
	n := len(*sent)
	again = &Commands{Root: c.Root, State: c.State, Report: c.Report}
	if again.load(); again.on {
		again.Close(t.Context())
	} else {
		t.Error("the setting was lost")
	}
	if len(*sent) != n {
		t.Error("the same loss was reported twice")
	}
}

// Someone with root in the igloo may remove the hook, and may install zsh.
func TestTheHookIsPutBack(t *testing.T) {
	c, _, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := c.Listen(ctx); err != nil {
		t.Fatal(err)
	}
	zshrc := filepath.Join(c.Root, "etc/zsh/zshrc")
	if err := errors.Join(os.Remove(filepath.Join(c.Root, hookFile)), os.MkdirAll(filepath.Dir(zshrc), 0o750), os.WriteFile(zshrc, []byte("# zsh's own\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	there := func() bool {
		_, err := os.Stat(filepath.Join(c.Root, hookFile))
		rc, _ := os.ReadFile(zshrc) //nolint:gosec // the test's own folder
		return err == nil && strings.HasPrefix(string(rc), "# zsh's own\n") && strings.Contains(string(rc), hookFile)
	}
	for end := time.Now().Add(5 * time.Second); !there(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the hook is still gone")
		}
	}
	if err := c.set(false, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * c.Every)
	if there() {
		t.Error("the hook came back after command audit went off")
	}
}

// /etc/profile is read by sh as well, which cannot read the hook.
func TestTheProfileLineLeavesOtherShellsAlone(t *testing.T) {
	c, _, _ := commandsIn(t)
	if err := c.set(true, nil); err != nil {
		t.Fatal(err)
	}
	line := strings.ReplaceAll(hookLine, hookFile, filepath.Join(c.Root, hookFile))
	out, err := exec.CommandContext(t.Context(), "sh", "-i", "-c", line+"echo the rest").CombinedOutput() //nolint:gosec // the test's own folder
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "the rest") || strings.Contains(string(out), "yntax") {
		t.Errorf("sh said %q, %v", out, err)
	}
}

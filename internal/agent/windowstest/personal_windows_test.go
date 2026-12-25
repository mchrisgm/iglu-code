package windowstest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// overSSH connects as Iglu's gateway does (spec §26.3).
func overSSH(t *testing.T, i *iglu, c *agentapi.Client) *ssh.Client {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	signer, err := ssh.NewSignerFromKey(private)
	must(t, err)
	var ready agentapi.SSHReady
	until(t, 30*time.Second, "the SSH server does not run", func() (err error) {
		ready, err = c.SSHSession(t.Context(), agentapi.SSHSession{PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))})
		return err
	})
	host, _, _, _, err := ssh.ParseAuthorizedKey([]byte(ready.HostKey))
	must(t, err)
	var out *ssh.Client
	cfg := &ssh.ClientConfig{User: "dev", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(host), Timeout: 10 * time.Second}
	until(t, 30*time.Second, "nobody can connect", func() (err error) {
		out, err = ssh.Dial("tcp", netip.AddrPortFrom(i.ip, agentapi.SSHPort).String(), cfg)
		return err
	})
	if other, err := ssh.Dial("tcp", "127.0.0.1:22", cfg); err == nil {
		_ = other.Close()
		t.Error("the key works from another address")
	}
	t.Cleanup(func() { _ = out.Close() })
	return out
}

// commanded runs a line over SSH, with something to read, and gives what it printed
// and its exit code.
func commanded(t *testing.T, c *ssh.Client, line, input string) (string, int) {
	t.Helper()
	s, err := c.NewSession()
	must(t, err)
	defer func() { _ = s.Close() }()
	s.Stdin = strings.NewReader(input)
	out, err := s.CombinedOutput(line)
	if ended, ok := errors.AsType[*ssh.ExitError](err); ok {
		return string(out), ended.ExitStatus()
	}
	must(t, err)
	return string(out), 0
}

// screen is a terminal over SSH.
type screen struct {
	*ssh.Session
	in  io.Writer
	out <-chan string
}

func terminalOver(t *testing.T, c *ssh.Client) screen {
	t.Helper()
	s, err := c.NewSession()
	must(t, err)
	in, err := s.StdinPipe()
	must(t, err)
	out, err := s.StdoutPipe()
	must(t, err)
	must(t, errors.Join(s.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}), s.Shell()))
	shown := make(chan string, 1000)
	go func() {
		defer close(shown)
		for b := make([]byte, 32<<10); ; {
			n, err := out.Read(b)
			shown <- string(b[:n])
			if err != nil {
				return
			}
		}
	}()
	return screen{s, in, shown}
}

// types waits for what the terminal shows, types an answer, and so on, as typed does.
func (s screen) types(t *testing.T, steps ...string) string {
	t.Helper()
	limit := time.After(90 * time.Second)
	for shown := ""; ; {
		select {
		case more, open := <-s.out:
			if shown += more; !open {
				t.Fatalf("the terminal ends, waiting for %q: %q", steps[0], shown)
			}
		case <-limit:
			t.Fatalf("the terminal does not show %q: %q", steps[0], shown)
		}
		if !regexp.MustCompile(steps[0]).MatchString(shown) {
			continue
		}
		if len(steps) == 1 {
			return shown
		}
		shown = ""
		_, err := io.WriteString(s.in, steps[1])
		must(t, err)
		steps = steps[2:]
	}
}

// proxy is Iglu's egress proxy, which lets everything out and notes where to.
func proxy(t *testing.T, i *iglu) (asked func() []string) {
	t.Helper()
	l, err := net.Listen("tcp", netip.AddrPortFrom(i.ip, 3128).String())
	must(t, err)
	var hosts []string
	hs := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		i.mu.Lock()
		hosts = append(hosts, r.URL.Hostname())
		i.mu.Unlock()
		up, err := net.DialTimeout("tcp", r.Host, 10*time.Second)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer func() { _ = up.Close() }()
		w.WriteHeader(http.StatusOK)
		down, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = down.Close() }()
		go func() { _, _ = io.Copy(up, buf); _ = up.Close() }()
		_, _ = io.Copy(down, up)
	})}
	go func() { _ = hs.Serve(l) }()
	t.Cleanup(func() { _ = hs.Close() })
	return func() []string {
		i.mu.Lock()
		defer i.mu.Unlock()
		return slices.Clone(hosts)
	}
}

// personal tries what people bring along (spec §26) while nobody is signed in to the
// desktop. settings are the igloo's own.
func personal(t *testing.T, i *iglu, c *agentapi.Client, settings agentapi.Config) {
	t.Helper()
	ctx := t.Context()
	settings.CommandAudit = true

	t.Run("an editor over SSH", func(t *testing.T) {
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:22", time.Second); err == nil {
			_ = conn.Close()
			t.Error("an SSH server runs before anybody asked for it")
		}
		settings.SSH = true
		_, err := c.ApplyConfig(ctx, settings)
		must(t, err)
		over := overSSH(t, i, c)
		if got, code := commanded(t, over, `echo "a  b"& cd& set STAGE& type C:\ProgramData\Iglu\run\personal\KEY_FILE& exit 7`, ""); code != 7 || got != "\"a  b\"\r\n"+agentapi.WindowsHome+"\r\nSTAGE=dev\r\ns3cret in a file" {
			t.Errorf("a command says %q and ends with %d", got, code)
		}
		// VS Code gives PowerShell its script so.
		if got, code := commanded(t, over, "powershell -NoProfile -NonInteractive -Command -", "Write-Output (\"six \" + (2*3))\nexit 5\n"); code != 5 || !strings.Contains(got, "six 6") {
			t.Errorf("a script says %q and ends with %d", got, code)
		}
		if got, code := commanded(t, over, "dir nothing-here", ""); code != 1 || !strings.Contains(got, "File Not Found") {
			t.Errorf("a command that fails says %q and ends with %d", got, code)
		}
		changed := settings
		changed.Env = map[string]string{"STAGE": "prod"}
		_, err = c.ApplyConfig(ctx, changed)
		must(t, err)
		if got, _ := commanded(t, over, "set STAGE", ""); got != "STAGE=prod\r\n" {
			t.Errorf("after a change of the settings a new command has %q", got)
		}
		_, err = c.ApplyConfig(ctx, settings)
		must(t, err)

		term := terminalOver(t, over)
		got := term.types(t, `iglu>`, "'stage='+$env:STAGE; 'wide='+$Host.UI.RawUI.WindowSize.Width; 'end='+(1+1)\r", "end=2")
		if !strings.Contains(got, "stage=dev") || !strings.Contains(got, "wide=120") {
			t.Errorf("the terminal shows %q", got)
		}
		must(t, term.WindowChange(50, 90))
		term.types(t, "iglu>", "'wide='+$Host.UI.RawUI.WindowSize.Width\r", "wide=90", "Start-Sleep 80\r", "80", "\x03", "iglu>", "'still='+(2+2)\r", "still=4", "exit 3\r", "exit")
		if ended, ok := errors.AsType[*ssh.ExitError](term.Wait()); !ok || ended.ExitStatus() != 3 {
			t.Errorf("the terminal ends with %v", ended)
		}
		until(t, 30*time.Second, "what was typed is not recorded", func() error {
			i.mu.Lock()
			defer i.mu.Unlock()
			if !slices.ContainsFunc(i.commands, func(e agentapi.CommandEvent) bool { return e.Command == "'still='+(2+2)" }) {
				return errors.New("not among them")
			}
			return nil
		})

		files, err := over.NewSession()
		must(t, err)
		in, err := files.StdinPipe()
		must(t, err)
		out, err := files.StdoutPipe()
		must(t, errors.Join(err, files.RequestSubsystem("sftp")))
		_, err = in.Write([]byte{0, 0, 0, 5, 1, 0, 0, 0, 3}) // SSH_FXP_INIT, version 3
		must(t, err)
		answer := make([]byte, 5)
		if _, err := io.ReadFull(out, answer); err != nil || answer[4] != 2 { // SSH_FXP_VERSION
			t.Errorf("sftp says %v, %v", answer, err)
		}
		_ = files.Close()

		// A terminal whose person has gone leaves nothing behind.
		terminalOver(t, over).types(t, "iglu>", "ping -t 127.0.0.1\r", "Reply from")
		must(t, over.Close())
		until(t, 20*time.Second, "a program goes on without its terminal", func() error {
			if left := powershell(t, "(Get-Process ping -ErrorAction SilentlyContinue).Count"); left != "0" {
				return errors.New(left)
			}
			return nil
		})
	})

	t.Run("the editor's settings travel", func(t *testing.T) {
		files := map[string]string{"settings.json": `{"editor.tabSize": 3}`, "keybindings.json": "[]", "snippets/python.json": "{}"}
		must(t, c.ImportSettings(ctx, files))
		if raw, err := os.ReadFile(filepath.Join(agentapi.WindowsHome, `AppData\Roaming\Code\User\settings.json`)); err != nil || string(raw) != files["settings.json"] {
			t.Errorf("VS Code reads %q, %v", raw, err)
		}
		asked := proxy(t, i)
		got, err := c.InstallExtension(ctx, "redhat.vscode-yaml")
		if err != nil || got.Shipped {
			t.Errorf("an extension from the marketplace: %+v, %v", got, err)
		}
		if hosts := asked(); !slices.Contains(hosts, "marketplace.visualstudio.com") {
			t.Errorf("the proxy was asked for %v", hosts)
		}
		if got, err := c.InstallExtension(ctx, "iglu.iglu"); err != nil || !got.Shipped {
			t.Errorf("an extension of the template: %+v, %v", got, err)
		}
		for _, id := range []string{"vscodevim.vim", "iglu.nobody-made-this"} { // the firm does not allow the first
			_, err := c.InstallExtension(ctx, id)
			t.Logf("%s: %v", id, err)
			if refused, ok := errors.AsType[*agentapi.Refused](err); !ok || refused.Status != http.StatusUnprocessableEntity {
				t.Errorf("%s was installed: %v", id, err)
			}
		}
		out, err := c.ExportSettings(ctx)
		must(t, err)
		if out.Files["settings.json"] != files["settings.json"] || out.Files["snippets/python.json"] != "{}" || !slices.Equal(out.Extensions, []string{"redhat.vscode-yaml"}) {
			t.Errorf("the igloo gives back %+v", out)
		}
	})

	t.Run("dotfiles", func(t *testing.T) {
		src := t.TempDir()
		for name, content := range map[string]string{
			"install.sh":  "echo \"bash in $PWD\"; echo \"key: $API_KEY\"; git --version; exit 4\n",
			"install.ps1": "Write-Output \"PowerShell in $PWD, stage $env:STAGE\"\r\nNew-Item -Path HKCU:\\Software\\Dotfiles -Force | Out-Null\r\nGet-Content C:\\ProgramData\\Iglu\\run\\personal\\KEY_FILE\r\n",
			"other.sh":    "echo \"bash in $PWD\"; echo \"key: $API_KEY\"; git --version; exit 4\n",
			".gitconfig":  "[alias]\n\tmine = status\n",
		} {
			must(t, os.WriteFile(filepath.Join(src, name), []byte(content), 0o600))
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main", src}, {"-C", src, "add", "."}, {"-C", src, "-c", "user.name=t", "-c", "user.email=t@iglu.test", "commit", "-q", "-m", "first"},
			{"clone", "-q", "--bare", src, filepath.Join(i.repo, "dotfiles.git")}, {"-C", filepath.Join(i.repo, "dotfiles.git"), "update-server-info"}} {
			run(t, "git", args...)
		}
		from := agentapi.DotfilesRequest{URL: i.url + "/firm/dotfiles.git", Script: "install.sh"}
		got, err := c.ApplyDotfiles(ctx, from)
		if home := agentapi.WindowsHome + `\.dotfiles`; err != nil || got.Script != "install.ps1" || got.Problem != "" || !strings.HasPrefix(got.Output, "PowerShell in "+home+", stage dev") || strings.Contains(got.Output, "s3cret") {
			t.Errorf("%+v, %v", got, err)
		}
		from.Script = "other.sh"
		got, err = c.ApplyDotfiles(ctx, from)
		if err != nil || got.Script != "other.sh" || got.Problem != "other.sh failed: exit status 4" || !strings.HasPrefix(got.Output, "bash in /c/Users/iglu/.dotfiles") || !strings.Contains(got.Output, "git version") || strings.Contains(got.Output, "s3cret") {
			t.Errorf("%+v, %v", got, err)
		}
		from.Script = "missing.sh"
		got, err = c.ApplyDotfiles(ctx, from)
		if err != nil || !slices.Equal(got.Linked, []string{".gitconfig"}) || got.Problem != "" {
			t.Errorf("%+v, %v", got, err)
		}
		if raw, err := os.ReadFile(filepath.Join(agentapi.WindowsHome, ".gitconfig")); err != nil || !bytes.Contains(raw, []byte("mine")) {
			t.Errorf("the linked file has %q, %v", raw, err)
		}
	})
}

// closed says whether Iglu's gateway finds nothing, once the igloo's owner turned
// their own editor off.
func closed(ctx context.Context, t *testing.T, c *agentapi.Client, settings agentapi.Config) {
	t.Helper()
	settings.SSH = false
	_, err := c.ApplyConfig(ctx, settings)
	must(t, err)
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:22", time.Second); err == nil {
		_ = conn.Close()
		t.Error("the SSH server goes on")
	}
	if left, _ := filepath.Glob(filepath.Join(agentapi.WindowsPublic, `ssh\*`)); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

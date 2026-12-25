package windowstest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows/registry"

	"github.com/mchrisgm/iglu-code/internal/agent"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const sshDir = `C:\iglu-ssh`

func sshConf(port int, user, extra string) string {
	return fmt.Sprintf(`Port %d
HostKey %s/host
PasswordAuthentication no
AllowUsers iglu
AuthorizedKeysFile %s/keys
DisableForwarding yes
Subsystem sftp sftp-server.exe
LoginGraceTime 20
LogLevel DEBUG3
%s
`, port, "C:/iglu-ssh/"+user, "C:/iglu-ssh/"+user, extra)
}

func try(t *testing.T, c *ssh.Client, what string, fn func(s *ssh.Session) (string, error)) {
	s, err := c.NewSession()
	if err != nil {
		t.Logf("--- %s: no session: %v", what, err)
		return
	}
	defer s.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		out, err := fn(s)
		t.Logf("--- %s: %v\n%s", what, err, out)
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		_ = s.Close()
		t.Logf("--- %s: no answer in 30 s", what)
	}
}

func command(line string) func(s *ssh.Session) (string, error) {
	return func(s *ssh.Session) (string, error) {
		b, err := s.CombinedOutput(line)
		return string(b), err
	}
}

func all(t *testing.T, port int, auth ...ssh.AuthMethod) {
	c, err := ssh.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &ssh.ClientConfig{User: "iglu", Auth: auth, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 20 * time.Second}) //nolint:gosec // a try
	if err != nil {
		t.Logf("--- it lets nobody in: %v", err)
		return
	}
	defer c.Close()
	try(t, c, "who", command("whoami /all"))
	try(t, c, "variables", command("set"))
	try(t, c, "secret", command(`type C:\iglu-ssh-user\secret.txt`))
	try(t, c, "drives", command(`net use & dir Z:\`))
	try(t, c, "quotes", command(`echo "a b" & exit 7`))
	try(t, c, "powershell stdin", func(s *ssh.Session) (string, error) {
		s.Stdin = strings.NewReader("Write-Output \"from stdin $env:STAGE\"\r\nGet-Location\r\n")
		b, err := s.CombinedOutput("powershell")
		return string(b), err
	})
	try(t, c, "sftp", func(s *ssh.Session) (string, error) {
		in, _ := s.StdinPipe()
		out, _ := s.StdoutPipe()
		if err := s.RequestSubsystem("sftp"); err != nil {
			return "", err
		}
		_, _ = in.Write([]byte{0, 0, 0, 5, 1, 0, 0, 0, 3})
		b := make([]byte, 9)
		_, err := io.ReadFull(out, b)
		return fmt.Sprintf("%q", b), err
	})
	try(t, c, "a terminal", func(s *ssh.Session) (string, error) {
		in, _ := s.StdinPipe()
		var b bytes.Buffer
		s.Stdout, s.Stderr = &b, &b
		if err := s.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}); err != nil {
			return "", err
		}
		if err := s.Shell(); err != nil {
			return "", err
		}
		time.Sleep(4 * time.Second)
		_, _ = io.WriteString(in, "echo in-a-terminal\r")
		time.Sleep(2 * time.Second)
		_ = s.WindowChange(50, 100)
		_, _ = io.WriteString(in, "exit\r")
		err := s.Wait()
		return fmt.Sprintf("%q", b.String()), err
	})
	try(t, c, "a program that stays", command(`powershell -NoProfile -Command "Start-Process -WindowStyle Hidden ping -ArgumentList '-t','127.0.0.1'"`))
}

func keyFor(t *testing.T, name string) ssh.AuthMethod {
	_, host, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	block, err := ssh.MarshalPrivateKey(host, "")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(sshDir, name, "host"), pem.EncodeToMemory(block), 0o600))
	_, mine, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	signer, err := ssh.NewSignerFromKey(mine)
	must(t, err)
	line := fmt.Sprintf(`restrict,pty,from="127.0.0.1",expiry-time="%s" %s`, time.Now().UTC().Add(20*time.Minute).Format("20060102150405Z"), ssh.MarshalAuthorizedKey(signer.PublicKey()))
	must(t, os.WriteFile(filepath.Join(sshDir, name, "keys"), []byte(line), 0o600))
	return ssh.PublicKeys(signer)
}

func TestLabSSH(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	program := build(t, "v1.0.0", base64.StdEncoding.EncodeToString(pub), "../../../cmd/iglu-agent")
	ctx := context.Background()
	t.Log(powershell(t, `Get-Service *ssh* | Format-List Name,Status,StartType | Out-String; Get-ChildItem C:\Windows\System32\OpenSSH, 'C:\Program Files\OpenSSH*' -ErrorAction SilentlyContinue | Select-Object FullName | Out-String; (Get-Item C:\Windows\System32\OpenSSH\sshd.exe).VersionInfo.ProductVersion; Get-ItemProperty HKLM:\SOFTWARE\OpenSSH -ErrorAction SilentlyContinue | Out-String; Get-NetFirewallRule *ssh* | Format-List Name,Enabled | Out-String`))
	m := &agent.System{Program: program, Units: sshDir + `\units`}
	must(t, os.MkdirAll(`C:\iglu-ssh-user`, 0o755))
	must(t, os.MkdirAll(filepath.Dir(program), 0o755))
	run(t, "icacls", program, "/grant", "*S-1-1-0:RX")

	for _, admin := range []bool{false, true} {
		t.Logf("=================== admin %v", admin)
		must(t, m.Account(ctx, "iglu", userPassword, admin))
		_, err = m.SignIn("iglu", userPassword, admin)
		must(t, err)
		must(t, m.SetVars(0, map[string]string{"STAGE": "dev from Iglu"}))
		must(t, m.SecretFiles("iglu", userPassword, !admin, map[string]map[string]string{`C:\iglu-ssh-user`: {"secret.txt": "a secret in a file"}}))
		if !admin {
			share(t)
		}
		if err := m.Map(0, agent.Drive{Letter: "Z:", Share: `\\127.0.0.1\iglutest`, User: "iglufiles", Password: filePassword}); err != nil {
			t.Logf("the drive: %v", err)
		}

		for _, name := range []string{"user", "system"} {
			must(t, os.MkdirAll(filepath.Join(sshDir, name), 0o755))
		}
		run(t, "icacls", sshDir+`\system`, "/inheritance:r", "/grant", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F")
		run(t, "icacls", sshDir+`\user`, "/inheritance:r", "/grant", "*S-1-5-18:(OI)(CI)F", "iglu:(OI)(CI)R")

		// A: Windows' sshd as the user, in their sign-in without a desktop.
		auth := keyFor(t, "user")
		must(t, os.WriteFile(sshDir+`\user\conf`, []byte(sshConf(2222, "user", "")), 0o644))
		log, err := os.Create(sshDir + fmt.Sprintf(`\user-%v.log`, admin))
		must(t, err)
		must(t, m.StartUnit("sshd", agent.Unit{Args: []string{`C:\Windows\System32\OpenSSH\sshd.exe`, "-D", "-e", "-f", "C:/iglu-ssh/user/conf"}, Dir: `C:\Users\iglu`}, log))
		time.Sleep(3 * time.Second)
		t.Log("=== sshd as the user")
		all(t, 2222, auth)
		if admin { // the shell of our own
			k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, `SOFTWARE\OpenSSH`, registry.ALL_ACCESS)
			must(t, err)
			must(t, k.SetStringValue("DefaultShell", `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`))
			t.Log("=== sshd as the user, PowerShell the default")
			all(t, 2222, auth)
			must(t, k.DeleteValue("DefaultShell"))
		}
		running, end := m.UnitState("sshd")
		t.Logf("sshd as the user: running %v, end %+v", running, end)
		must(t, m.StopUnit("sshd"))
		_ = log.Close()
		raw, _ := os.ReadFile(log.Name())
		t.Logf("its log, the start and the end:\n%s\n…\n%s", raw[:min(len(raw), 9000)], raw[max(0, len(raw)-3000):])
		t.Log(powershell(t, `Get-Process ping,sshd*,ssh-shellhost -ErrorAction SilentlyContinue | Select-Object Id,Name | Out-String`))

		// B: as Windows' own service runs it, with the key and the password.
		auth = keyFor(t, "system")
		must(t, os.WriteFile(sshDir+`\system\conf`, []byte(strings.Replace(sshConf(2223, "system", "AuthenticationMethods publickey,password"), "PasswordAuthentication no", "PasswordAuthentication yes", 1)), 0o644))
		cmd := exec.CommandContext(ctx, `C:\Windows\System32\OpenSSH\sshd.exe`, "-D", "-E", sshDir+fmt.Sprintf(`\system-%v.log`, admin), "-f", "C:/iglu-ssh/system/conf")
		must(t, cmd.Start())
		time.Sleep(3 * time.Second)
		t.Log("=== sshd as LocalSystem")
		all(t, 2223, auth, ssh.Password(userPassword))
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		raw, _ = os.ReadFile(sshDir + fmt.Sprintf(`\system-%v.log`, admin))
		t.Logf("its log:\n%s\n…\n%s", raw[:min(len(raw), 6000)], raw[max(0, len(raw)-3000):])
	}
	_ = agentapi.DesktopUser
}

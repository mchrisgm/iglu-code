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
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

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
	try(t, c, "who", command("whoami /groups | findstr Label & whoami /user"))
	try(t, c, "variables", command("set S & set T & set PATH"))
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
	must(t, os.MkdirAll(`C:\Program Files\Iglu`, 0o755))
	program := `C:\Program Files\Iglu\iglu-agent.exe`
	raw, err := os.ReadFile(build(t, "v1.0.0", base64.StdEncoding.EncodeToString(pub), "../../../cmd/iglu-agent"))
	must(t, err)
	must(t, os.WriteFile(program, raw, 0o755))
	ctx := context.Background()
	m := &agent.System{Program: program, Units: sshDir + `\units`}
	must(t, os.MkdirAll(`C:\iglu-ssh-user`, 0o755))

	for n, v := range []struct {
		admin    bool
		detached bool
		force    string
	}{{false, false, ""}, {false, true, ""}, {false, true, "ForceCommand \"C:/Program Files/Iglu/iglu-agent.exe\" shell"}, {true, false, "ForceCommand \"C:/Program Files/Iglu/iglu-agent.exe\" shell"}, {true, true, "ForceCommand \"C:/Program Files/Iglu/iglu-agent.exe\" shell"}} {
		t.Logf("=================== %+v", v)
		must(t, m.Account(ctx, "iglu", userPassword, v.admin))
		_, err = m.SignIn("iglu", userPassword, v.admin)
		must(t, err)
		must(t, m.SetVars(0, map[string]string{"STAGE": "old"}))
		must(t, m.SecretFiles("iglu", userPassword, n == 0, map[string]map[string]string{`C:\iglu-ssh-user`: {"secret.txt": "a secret in a file"}}))
		if n == 0 {
			share(t)
		}
		if err := m.Map(0, agent.Drive{Letter: "Z:", Share: `\\127.0.0.1\iglutest`, User: "iglufiles", Password: filePassword}); err != nil {
			t.Logf("the drive: %v", err)
		}
		must(t, os.MkdirAll(sshDir+`\user`, 0o755))
		run(t, "icacls", sshDir+`\user`, "/inheritance:r", "/grant", "*S-1-5-18:(OI)(CI)F", "iglu:(OI)(CI)R")
		auth := keyFor(t, "user")
		must(t, os.WriteFile(sshDir+`\user\conf`, []byte(sshConf(2222, "user", v.force)), 0o644))
		log, err := os.Create(sshDir + fmt.Sprintf(`\user-%d.log`, n))
		must(t, err)
		u := agent.Unit{Args: []string{`C:\Windows\System32\OpenSSH\sshd.exe`, "-D", "-e", "-f", "C:/iglu-ssh/user/conf"}, Dir: `C:\Users\iglu`}
		if v.detached {
			u.Env = map[string]string{"IGLU_LAB_DETACHED": "1"}
		}
		must(t, m.StartUnit("sshd", u, log))
		time.Sleep(3 * time.Second)
		must(t, m.SetVars(0, map[string]string{"STAGE": "new", "SECRET": "new"}))
		all(t, 2222, auth)
		must(t, m.StopUnit("sshd"))
		_ = log.Close()
		raw, _ := os.ReadFile(log.Name())
		for line := range strings.Lines(string(raw)) {
			if strings.Contains(line, "spawn") || strings.Contains(line, "pty") || strings.Contains(line, "rror") || strings.Contains(line, "xit") {
				t.Log(strings.TrimSpace(line))
			}
		}
		t.Log(powershell(t, `Get-Process | Where-Object Name -match 'ping|sshd|shellhost|conhost' | Select-Object Id,Name,SessionId | Out-String; exit 0`))
	}
	_ = agentapi.DesktopUser
}

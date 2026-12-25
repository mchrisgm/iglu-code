package agent

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// sshIgloo is a Windows igloo's SSH server, with the shell of this machine, and a way
// to connect with a key that Iglu gave it.
func sshIgloo(t *testing.T) (s *SSH, connect func() (*ssh.Client, error)) {
	t.Helper()
	m := &fakeMachine{units: map[string]Unit{sshWinUnit: {}}}
	s = &SSH{State: filepath.Join(t.TempDir(), "ssh"), Now: time.Now, Machine: m}
	host, err := s.hostKey()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	sftp := filepath.Join(t.TempDir(), "sftp-server")
	if err := os.WriteFile(sftp, []byte("#!/bin/sh\necho files\n"), 0o700); err != nil { //nolint:gosec // a program
		t.Fatal(err)
	}
	server := SSHServer{Folder: s.State, SFTP: sftp,
		Program: func(line string) (*exec.Cmd, error) {
			if line == "missing" {
				return nil, errors.New("no such program")
			}
			return exec.Command("/bin/sh", "-c", line), nil //nolint:gosec // G204: the lines of these tests
		},
		Console: func(_ *exec.Cmd, screen io.ReadWriter, sizes <-chan ConsoleSize) (int, error) {
			b := make([]byte, 5)
			_, err := io.ReadFull(screen, b)
			for size := range sizes { // until the other side is gone
				_, _ = fmt.Fprintf(screen, "%s in %v;", b, size)
			}
			return 0, err
		}}
	go func() { _ = server.Serve(ln) }()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.session(t.Context(), string(ssh.MarshalAuthorizedKey(signer.PublicKey())), netip.MustParseAddr("127.0.0.1")); err != nil {
		t.Fatal(err)
	}
	return s, func() (*ssh.Client, error) {
		return ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{User: "dev", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(host), Timeout: 5 * time.Second})
	}
}

func TestTheSSHServerOfAWindowsIglooRunsWhatItIsAsked(t *testing.T) {
	_, connect := sshIgloo(t)
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	for line, want := range map[string]struct {
		out, problem string
		code         int
	}{
		`read x; echo "got $x"; echo oh >&2; exit 7`: {"got it\n", "oh\n", 7},
		"echo second": {"second\n", "", 0}, // on the same connection
		"missing":     {"", "Iglu could not start it: no such program\r\n", 1},
	} {
		one, err := c.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		var out, problem bytes.Buffer
		one.Stdin, one.Stdout, one.Stderr = strings.NewReader("it\n"), &out, &problem
		err = one.Run(line)
		code := 0
		if ended, ok := errors.AsType[*ssh.ExitError](err); ok {
			code = ended.ExitStatus()
		} else if err != nil {
			t.Fatal(err)
		}
		if out.String() != want.out || problem.String() != want.problem || code != want.code {
			t.Errorf("%s: %q, %q, %d", line, &out, &problem, code)
		}
	}

	files, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := files.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := files.RequestSubsystem("sftp"); err != nil {
		t.Fatal(err)
	}
	if b, err := io.ReadAll(out); err != nil || string(b) != "files\n" {
		t.Errorf("sftp: %q, %v", b, err)
	}
	other, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.RequestSubsystem("netconf"); err == nil {
		t.Error("it has a subsystem besides sftp")
	}
	if up, err := c.Dial("tcp", "127.0.0.1:1"); err == nil || !strings.Contains(err.Error(), "forwards nothing") {
		t.Errorf("a port: %v, %v", up, err)
	}
	if ln, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		t.Errorf("it listens on %v", ln.Addr())
	}
}

func TestATerminalOverSSHHasTheSizeOfThePersonsOwn(t *testing.T) {
	_, connect := sshIgloo(t)
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	one, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	in, err := one.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := one.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(one.RequestPty("xterm-256color", 40, 120, ssh.TerminalModes{}), one.Shell()); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(in, "hello"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"hello in {120 40};", "hello in {130 50};"} {
		b := make([]byte, len(want))
		if _, err := io.ReadFull(out, b); err != nil || string(b) != want {
			t.Errorf("%q, %v", b, err)
		}
		if err := one.WindowChange(50, 130); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheSSHServerOfAWindowsIglooTakesOnlyTheKeysOfItsSessions(t *testing.T) {
	s, connect := sshIgloo(t)
	good := readFile(t, s.keysFile())
	for what, keys := range map[string]string{
		"an older key":                     strings.ReplaceAll(good, time.Now().UTC().Format("2006"), "2020"),
		"the key of another server":        strings.ReplaceAll(good, "127.0.0.1", "127.0.0.2"),
		"a key that somebody else put in":  good[strings.Index(good, "ssh-ed25519"):],
		"no key":                           "",
		"another key":                      sessionPublicKey(t),
		"a key without an end to its time": strings.Replace(good, "expiry-time", "expired-time", 1),
	} {
		if err := os.WriteFile(s.keysFile(), []byte(keys), 0o600); err != nil {
			t.Fatal(err)
		}
		if c, err := connect(); err == nil {
			_ = c.Close()
			t.Errorf("%s opens the igloo", what)
		}
	}
	if err := os.WriteFile(s.keysFile(), []byte(sessionPublicKey(t)+good), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
}

package agent

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSHServer is the SSH server of a Windows igloo (iglu-agent ssh), which runs as
// the igloo's user and answers Iglu's gateway alone (spec §26.3). Windows' own
// server gives a program no variables that changed after it started, and started as
// the user it opens no terminal (D-1015).
type SSHServer struct {
	// Folder is where the agent keeps the host key and the keys of the sessions,
	// which the user may only read.
	Folder string
	// SFTP is Windows' own program for file transfers.
	SFTP string
	// Program is what a session runs: a line that somebody gave ssh, or the shell.
	Program func(line string) (*exec.Cmd, error)
	// Console runs it in a console of the sizes that come, and says how it ended. The
	// other side is gone when no more can come.
	Console func(cmd *exec.Cmd, screen io.ReadWriter, sizes <-chan ConsoleSize) (code int, err error)
}

// ConsoleSize is the size of a terminal in characters.
type ConsoleSize struct{ Columns, Rows uint32 }

// Serve answers until the listener closes.
func (s SSHServer) Serve(ln net.Listener) error {
	raw, err := os.ReadFile(filepath.Join(s.Folder, sshHostKey))
	if err != nil {
		return err
	}
	host, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return fmt.Errorf("the host key cannot be read: %w", err)
	}
	cfg := &ssh.ServerConfig{PublicKeyCallback: s.mayConnect, MaxAuthTries: 3}
	cfg.AddHostKey(host)
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go s.connection(c, cfg)
	}
}

// mayConnect takes the keys that SSH.session wrote down, each for its time and
// from its address, and no option that it does not write. The user's name is no
// matter: an igloo has one user.
func (s SSHServer) mayConnect(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	from, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(s.Folder, sshKeysName))
	for err == nil {
		var known ssh.PublicKey
		var options []string
		if known, _, options, raw, err = ssh.ParseAuthorizedKey(raw); err != nil || !bytes.Equal(known.Marshal(), key.Marshal()) {
			continue
		}
		i := slices.IndexFunc(options, func(o string) bool { return strings.HasPrefix(o, "expiry-time=") })
		if i < 0 {
			continue
		}
		until, bad := time.Parse(`expiry-time="20060102150405Z"`, options[i])
		if bad == nil && time.Now().Before(until) && slices.Contains(options, fmt.Sprintf(`from="%s"`, from.Addr().Unmap())) {
			return &ssh.Permissions{}, nil
		}
	}
	return nil, errors.New("Iglu gave no such key") //nolint:staticcheck // Iglu's name
}

func (s SSHServer) connection(c net.Conn, cfg *ssh.ServerConfig) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second)) // as LoginGraceTime of a Linux igloo
	_, channels, asks, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	_ = c.SetDeadline(time.Time{})
	go ssh.DiscardRequests(asks)
	for n := range channels {
		if n.ChannelType() != "session" { // the gateway carries ports itself, through the agent
			_ = n.Reject(ssh.Prohibited, "the igloo's SSH server forwards nothing")
			continue
		}
		if ch, asks, err := n.Accept(); err == nil {
			go s.session(ch, asks)
		}
	}
}

// session runs one shell, command or file transfer (RFC 4254 §6).
func (s SSHServer) session(ch ssh.Channel, asks <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	sizes := make(chan ConsoleSize, 1)
	defer close(sizes)
	console, started := false, false
	for r := range asks {
		ok, line := false, ""
		switch r.Type {
		case "pty-req":
			var p struct {
				Term                         string
				Columns, Rows, Width, Height uint32
				Modes                        string
			}
			if ok = !started && ssh.Unmarshal(r.Payload, &p) == nil; ok {
				console = true
				resize(sizes, ConsoleSize{p.Columns, p.Rows})
			}
		case "window-change":
			var p struct{ Columns, Rows, Width, Height uint32 }
			if ok = console && ssh.Unmarshal(r.Payload, &p) == nil; ok {
				resize(sizes, ConsoleSize{p.Columns, p.Rows})
			}
		case "shell":
			ok = !started
		case "exec":
			var p struct{ Line string }
			ok = !started && ssh.Unmarshal(r.Payload, &p) == nil && p.Line != ""
			line = p.Line
		case "subsystem":
			var p struct{ Name string }
			ok = !started && ssh.Unmarshal(r.Payload, &p) == nil && p.Name == "sftp"
			if _, err := os.Stat(s.SFTP); err != nil {
				ok = false
			}
			line = s.SFTP
		}
		if r.WantReply {
			_ = r.Reply(ok, nil)
		}
		if ok && r.Type != "pty-req" && r.Type != "window-change" {
			started = true
			go s.run(ch, line, console, sizes)
		}
	}
}

// resize leaves only the last size to be read.
func resize(sizes chan ConsoleSize, to ConsoleSize) {
	select {
	case <-sizes:
	default:
	}
	sizes <- to
}

// run runs what a session is for, and tells the other side how it ended.
func (s SSHServer) run(ch ssh.Channel, line string, console bool, sizes <-chan ConsoleSize) {
	defer func() { _ = ch.Close() }()
	cmd, err := s.Program(line)
	code := 0
	switch {
	case err != nil:
	case console:
		code, err = s.Console(cmd, ch, sizes)
	default:
		var in io.WriteCloser
		if in, err = cmd.StdinPipe(); err != nil { // cmd.Stdin would have it wait for the other side
			break
		}
		cmd.Stdout, cmd.Stderr = ch, ch.Stderr()
		if err = cmd.Start(); err != nil {
			break
		}
		go func() { _, _ = io.Copy(in, ch); _ = in.Close() }()
		if err = cmd.Wait(); cmd.ProcessState != nil {
			code, err = cmd.ProcessState.ExitCode(), nil
		}
	}
	if err != nil {
		_, _ = fmt.Fprintf(ch.Stderr(), "Iglu could not start it: %v\r\n", err)
		code = 1
	}
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{uint32(code)})) //nolint:gosec // G115: Windows' codes have 32 bits
}

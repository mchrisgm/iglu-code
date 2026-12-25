package sshgate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Mock is the igloos' side of the gateway in mock mode (spec §30): an SSH
// server in this process that takes each session's key once, as an igloo does,
// and answers terminals and commands without running anything.
type Mock struct {
	mu   sync.Mutex
	host ssh.Signer
	let  map[netip.Addr]mockIgloo
}

// mockIgloo is an igloo that expects someone: their key, and what its terminal asks with.
type mockIgloo struct{ key, prompt string }

// Session is Gateway.Agent.
func (m *Mock) Session(_ context.Context, ig store.Igloo, req agentapi.SSHSession) (agentapi.SSHReady, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(req.PublicKey))
	if err != nil {
		return agentapi.SSHReady{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.host == nil {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return agentapi.SSHReady{}, err
		}
		if m.host, err = ssh.NewSignerFromKey(private); err != nil {
			return agentapi.SSHReady{}, err
		}
		m.let = map[netip.Addr]mockIgloo{}
	}
	in := mockIgloo{string(key.Marshal()), "dev@igloo:~$ "}
	if ig.WorkspaceKind == entitlements.KindWindowsVM {
		in.prompt = "PS " + agentapi.WindowsHome + "> "
	}
	m.let[*ig.Ip] = in
	return agentapi.SSHReady{HostKey: string(ssh.MarshalAuthorizedKey(m.host.PublicKey()))}, nil
}

// Dial is Gateway.Dial.
func (m *Mock) Dial(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
	// Both ends of an SSH connection begin by writing, which net.Pipe cannot do.
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer func() { _ = ln.Close() }()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", ln.Addr().String())
	if err != nil {
		return nil, err
	}
	igloo, err := ln.Accept()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	go m.serve(igloo, addr.Addr())
	return conn, nil
}

func (m *Mock) serve(conn net.Conn, addr netip.Addr) {
	defer func() { _ = conn.Close() }()
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if meta.User() != "dev" || m.let[addr].key != string(key.Marshal()) {
			return nil, errors.New("not the session's key")
		}
		return &ssh.Permissions{Extensions: map[string]string{"prompt": m.let[addr].prompt}}, nil
	}}
	m.mu.Lock()
	config.AddHostKey(m.host)
	m.mu.Unlock()
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer func() { _ = server.Close() }()
	go ssh.DiscardRequests(requests)
	for ch := range channels {
		if ch.ChannelType() != "session" {
			_ = ch.Reject(ssh.Prohibited, "administratively prohibited")
			continue
		}
		if c, asks, err := ch.Accept(); err == nil {
			go mockSession(c, asks, server.Permissions.Extensions["prompt"])
		}
	}
}

func mockSession(ch ssh.Channel, asks <-chan *ssh.Request, prompt string) {
	for r := range asks {
		switch r.Type {
		case "shell":
			_ = r.Reply(true, nil)
			go func() { mockShell(ch, prompt); mockExit(ch) }()
		case "exec":
			_ = r.Reply(true, nil)
			var command struct{ Line string }
			_ = ssh.Unmarshal(r.Payload, &command)
			_, _ = fmt.Fprintf(ch, "This is mock mode, so nothing runs here. You asked for: %s\n", command.Line)
			mockExit(ch)
		default:
			_ = r.Reply(r.Type == "pty-req" || r.Type == "env" || r.Type == "window-change", nil)
		}
	}
}

func mockExit(ch ssh.Channel) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
	_ = ch.Close()
}

// mockShell echoes what is typed, until exit or Ctrl+D.
func mockShell(ch io.ReadWriter, prompt string) {
	_, _ = io.WriteString(ch, "This is mock mode: you reached your igloo's terminal, but nothing runs here. Type exit to leave.\r\n"+prompt)
	var line []byte
	for b := make([]byte, 1); ; {
		if _, err := ch.Read(b); err != nil {
			return
		}
		switch c := b[0]; {
		case c == 4: // Ctrl+D
			return
		case c == '\r' || c == '\n':
			if strings.TrimSpace(string(line)) == "exit" {
				_, _ = io.WriteString(ch, "\r\n")
				return
			}
			line = line[:0]
			_, _ = io.WriteString(ch, "\r\n"+prompt)
		case (c == 127 || c == 8) && len(line) > 0:
			line = line[:len(line)-1]
			_, _ = io.WriteString(ch, "\b \b")
		case c >= ' ' && c < 127 && len(line) < 1000:
			line = append(line, c)
			_, _ = ch.Write(b)
		}
	}
}

package sshgate

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
)

type settings map[string]string

func (v settings) Decode(key string, into any) error {
	raw, ok := v[key]
	if !ok {
		return errors.New("no setting " + key)
	}
	return json.Unmarshal([]byte(raw), into)
}

// gate is a running gateway in front of the mock igloos.
type gate struct {
	*Gateway
	pool  *pgxpool.Pool
	addr  string
	alice string
	key   ssh.Signer
	stop  func() // stops the gateway and waits for it

	mu     sync.Mutex
	events []string
	refuse int // the status the igloo's agent answers with, 0 for ready
	clock  time.Duration
}

func (g *gate) run(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := g.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (g *gate) one(t *testing.T, sql string, args ...any) (out string) {
	t.Helper()
	if err := g.pool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (g *gate) heard() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.events)
}

func (g *gate) now() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return time.Now().Add(g.clock)
}

const sshOn = `{"sync.local_ide": "ssh_gateway", "features.file_download": "on", "features.file_upload": "on"}`

func newGate(t *testing.T) *gate {
	t.Helper()
	pool := newPool(t)
	g := &gate{pool: pool, alice: newUser(t, pool, "alice")}
	g.run(t, `INSERT INTO igloos (owner_id, name, status, ip, settings_json) VALUES ($1, 'risk', 'running', '10.0.0.9', $2)`, g.alice, sshOn)
	mock := &Mock{}
	host, _ := newKey(t)
	g.Gateway = &Gateway{Keys: NewKeys(pool), Host: host, Tunnels: tunnel.New(pool), Dial: mock.Dial,
		Agent: func(ctx context.Context, ig store.Igloo, req agentapi.SSHSession) (agentapi.SSHReady, error) {
			g.mu.Lock()
			status := g.refuse
			g.mu.Unlock()
			if status != 0 {
				return agentapi.SSHReady{}, &agentapi.Refused{Status: status}
			}
			return mock.Session(ctx, ig, req)
		},
		Record: func(_ context.Context, e audit.Event) {
			reason, _ := e.Details["reason"].(string)
			g.mu.Lock()
			defer g.mu.Unlock()
			g.events = append(g.events, strings.TrimSpace(strings.Join([]string{e.Action, string(e.Outcome), reason}, " ")))
		}}
	g.Keys.now, g.Tunnels.Now = g.now, g.now
	g.Tunnels.Hosting = hosting.New(pool, settings{"hosting.web_zone": `"apps.firm.internal"`, "hosting.default_exposure": `"private"`, "hosting.static_csp_sources": `[]`})
	g.Tunnels.Hosting.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		return map[string]json.RawMessage{"hosting.local_forward": json.RawMessage("false"), "hosting.ports": json.RawMessage(`["8000-9000"]`)}, nil
	}
	g.Tunnels.Hosting.Groups = func(context.Context, string) ([]hosting.GroupRef, error) { return nil, nil }
	g.Tunnels.Dial = func(ctx context.Context, _ store.Igloo, port int) (agentapi.Stream, error) {
		return agentapi.Fake{}.Tunnel(ctx, port)
	}
	signer, line := newKey(t)
	g.key = signer
	if _, err := g.Keys.Add(context.Background(), g.alice, "laptop", line, 30); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0") //nolint:noctx // closed by Serve
	if err != nil {
		t.Fatal(err)
	}
	g.addr = ln.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- g.Serve(ctx, ln) }()
	g.stop = sync.OnceFunc(func() {
		cancel()
		select {
		case err := <-served:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the gateway did not stop")
		}
	})
	t.Cleanup(g.stop)
	return g
}

// connect signs in as igloo with key. banner is what the server said first.
func (g *gate) connect(t *testing.T, igloo string, key ssh.Signer) (c *ssh.Client, banner string, err error) {
	t.Helper()
	c, err = ssh.Dial("tcp", g.addr, &ssh.ClientConfig{User: igloo, Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: ssh.FixedHostKey(g.Host.PublicKey()), BannerCallback: func(m string) error { banner = m; return nil }, Timeout: 10 * time.Second})
	if err == nil {
		t.Cleanup(func() { _ = c.Close() })
	}
	return c, banner, err
}

func (g *gate) in(t *testing.T) *ssh.Client {
	t.Helper()
	c, banner, err := g.connect(t, "risk", g.key)
	if err != nil {
		t.Fatalf("%v, after %q", err, banner)
	}
	return c
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("it did not happen in time")
}

func TestAPersonReachesTheirIgloo(t *testing.T) {
	g := newGate(t)
	// The name is the igloo's in any case, as hosts are.
	c, _, err := g.connect(t, "RISK", g.key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := s.Output("uname -a"); err != nil || !strings.Contains(string(out), "uname -a") {
		t.Fatalf("the command said %q, %v", out, err)
	}
	if got := g.one(t, `SELECT concat_ws(' ', t.kind, k.label, k.last_used_at IS NOT NULL, t.token_id IS NULL) FROM tunnels t JOIN ssh_keys k ON k.id = t.ssh_key_id WHERE t.closed_at IS NULL`); got != "ssh laptop t t" {
		t.Errorf("open: %s", got)
	}
	_ = c.Close()
	eventually(t, func() bool { return len(g.heard()) == 2 })
	if got := g.heard(); !slices.Equal(got, []string{"ssh_session.open success", "ssh_session.close success finished"}) {
		t.Errorf("heard %q", got)
	}
	if got := g.one(t, `SELECT concat_ws(' ', close_reason, bytes_out > 40) FROM tunnels`); got != "finished t" {
		t.Errorf("closed: %s", got)
	}
}

// A command that ends at once must not close the person's half before the
// person's computer has heard that the command was accepted.
func TestAQuickCommandIsAnsweredBeforeItsEnd(t *testing.T) {
	c := newGate(t).in(t)
	for i := range 40 {
		var all sync.WaitGroup
		for range 20 {
			all.Go(func() {
				s, err := c.NewSession()
				if err != nil {
					t.Error(err)
					return
				}
				if out, err := s.Output("true"); err != nil {
					t.Errorf("round %d: the command said %q, %v", i, out, err)
				}
			})
		}
		all.Wait()
		if t.Failed() {
			return
		}
	}
}

func TestATerminalPassesKeysThrough(t *testing.T) {
	g := newGate(t)
	g.run(t, `UPDATE igloos SET workspace_kind = 'vm_windows'`)
	s, err := g.in(t).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	in, _ := s.StdinPipe()
	out, _ := s.StdoutPipe()
	if err := errors.Join(s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}), s.Shell(), s.WindowChange(30, 100)); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(in, "hello\rexit\r")
	b, err := io.ReadAll(out)
	if err != nil || !strings.Contains(string(b), `PS C:\Users\iglu> hello`) {
		t.Errorf("the terminal showed %q, %v", b, err)
	}
	if err := s.Wait(); err != nil {
		t.Errorf("the shell ended with %v", err)
	}
}

func TestWhoIsNotLetIn(t *testing.T) {
	g := newGate(t)
	stranger, _ := newKey(t)
	bob := newUser(t, g.pool, "bob")
	g.run(t, `INSERT INTO igloos (owner_id, name, status, ip, settings_json) VALUES ($1, 'bobs', 'running', '10.0.0.8', $2)`, bob, sshOn)
	for _, c := range []struct {
		name, set, igloo string
		key              ssh.Signer
		agent            int
		says, audited    string
	}{
		{name: "a key nobody registered", key: stranger},
		{name: "an expired key", set: "UPDATE ssh_keys SET created_at = now() - interval '2 days', expires_at = now() - interval '1 day'", says: `"laptop" has expired`, audited: "key_expired"},
		{name: "a suspended person", set: "UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE display_name = 'alice'", says: "suspended", audited: "suspended"},
		{name: "someone else's igloo", igloo: "bobs", says: `no igloo named "bobs"`, audited: "not_found"},
		{name: "no such igloo", igloo: "ri\x1b[31msk", says: `no igloo named "ri[31msk"`, audited: "not_found"},
		{name: "local editor off", set: `UPDATE igloos SET settings_json = '{"sync.local_ide": "off"}'`, says: "Local editor", audited: "local_ide_off"},
		{name: "settings from before the switch", set: `UPDATE igloos SET settings_json = '{}'`, says: "Local editor", audited: "local_ide_off"},
		{name: "stopped", set: "UPDATE igloos SET status = 'stopped'", says: "iglu start risk"},
		{name: "quarantined", set: "UPDATE igloos SET status = 'quarantined'", says: "Contact security", audited: "quarantined"},
		{name: "emergency stop", set: "UPDATE igloos SET network_cut_at = now()", says: "emergency stop", audited: "emergency_stop"},
		{name: "an old template", agent: http.StatusNotImplemented, says: "newest template", audited: "no_ssh_server"},
		{name: "an old agent in Windows", set: "UPDATE igloos SET workspace_kind = 'vm_windows'", agent: http.StatusNotFound, says: "newest template", audited: "no_ssh_server"},
		{name: "still starting", agent: http.StatusConflict, says: "Try again in a minute"},
		{name: "an agent that fails", agent: http.StatusInternalServerError, says: "could not reach"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.set != "" {
				g.run(t, c.set)
			}
			g.mu.Lock()
			g.events, g.refuse = nil, c.agent
			g.mu.Unlock()
			igloo, key := c.igloo, c.key
			if igloo == "" {
				igloo = "risk"
			}
			if key == nil {
				key = g.key
			}
			_, banner, err := g.connect(t, igloo, key)
			if err == nil {
				t.Fatal("let in")
			}
			if !strings.Contains(banner, c.says) || (c.says == "") != (banner == "") {
				t.Errorf("said %q, want %q", banner, c.says)
			}
			want := []string{}
			if c.audited != "" {
				want = []string{"ssh_session.open denied " + c.audited}
			}
			got := slices.DeleteFunc(g.heard(), func(e string) bool { return strings.Contains(e, " success") }) // of one that opened and did not arrive
			if !slices.Equal(got, want) {
				t.Errorf("audited %q, want %q", got, want)
			}
			g.run(t, "UPDATE users SET status = 'active', suspended_reason = NULL")
			g.run(t, "UPDATE ssh_keys SET created_at = now(), expires_at = now() + interval '30 days'")
			g.run(t, "UPDATE igloos SET status = 'running', network_cut_at = NULL, settings_json = $1", sshOn)
		})
	}
	eventually(t, func() bool { return g.one(t, "SELECT count(*)::text FROM tunnels WHERE closed_at IS NULL") == "0" })
	if got := g.one(t, "SELECT string_agg(DISTINCT close_reason, ',') FROM tunnels"); got != "unreachable" {
		t.Errorf("the ones that did not arrive closed with %s", got)
	}
}

// Whatever ends the right to a connection ends the open one, and says so in
// its terminal.
func TestAnOpenConnectionIsCut(t *testing.T) {
	for _, c := range []struct{ name, set, want, says string }{
		{"killed", "UPDATE tunnels SET killed_at = now()", "killed", "an administrator"},
		{"key removed", "DELETE FROM ssh_keys", "signed_out", "removed"},
		{"key expired", "UPDATE ssh_keys SET created_at = now() - interval '2 days', expires_at = now() - interval '1 day'", "signed_out", "expired"},
		{"suspended", "UPDATE users SET status = 'suspended', suspended_reason = 'manual'", "signed_out", ""},
		{"switched off", `UPDATE igloos SET settings_json = '{"sync.local_ide": "off"}'`, "not_allowed", "no longer allow"},
		{"quarantined", "UPDATE igloos SET status = 'quarantined'", "quarantined", "Contact security"},
		{"emergency stop", "UPDATE igloos SET network_cut_at = now()", "emergency_stop", "emergency stop"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := newGate(t)
			client := g.in(t)
			s, err := client.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			var told strings.Builder
			s.Stderr = &told
			if _, err := s.StdinPipe(); err != nil { // without one the client ends the shell's input
				t.Fatal(err)
			}
			if err := s.Shell(); err != nil {
				t.Fatal(err)
			}
			if err := g.Tunnels.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := g.heard(); len(got) != 1 {
				t.Fatalf("heard %q before anything changed", got)
			}
			g.run(t, c.set)
			if err := g.Tunnels.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.Wait(); err == nil {
				t.Error("the shell ended as if it had finished")
			}
			if !strings.Contains(told.String(), "Iglu closed this connection to risk") || !strings.Contains(told.String(), c.says) {
				t.Errorf("told %q", told.String())
			}
			_ = client.Wait()
			if got := g.heard(); !slices.Equal(got, []string{"ssh_session.open success", "ssh_session.close success " + c.want}) {
				t.Errorf("heard %q", got)
			}
		})
	}
}

func TestOnlyTheIgloosOwnPortsAreForwarded(t *testing.T) {
	g := newGate(t)
	c := g.in(t)
	for _, host := range []string{"localhost", "127.0.0.1"} {
		conn, err := c.Dial("tcp", net.JoinHostPort(host, "8501"))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, "GET /page HTTP/1.1\r\nHost: app\r\nConnection: close\r\n\r\n")
		if b, err := io.ReadAll(conn); err != nil || !strings.Contains(string(b), "port 8501") {
			t.Errorf("%s:8501 answered %q, %v", host, b, err)
		}
	}
	for addr, says := range map[string]string{"localhost:7999": "8000-9000", "localhost:22": "cannot be used", "localhost:8081": "cannot be used",
		"10.0.0.1:8501": "own localhost", "intranet.firm.example:443": "own localhost"} {
		if conn, err := c.Dial("tcp", addr); err == nil {
			_ = conn.Close()
			t.Errorf("%s was forwarded", addr)
		} else if !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v, want %q", addr, err, says)
		}
	}
	if ln, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		_ = ln.Close()
		t.Error("ssh -R was allowed")
	}
	if conn, err := c.Dial("unix", "/run/docker.sock"); err == nil {
		_ = conn.Close()
		t.Error("a socket was forwarded")
	}
	s, err := c.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	for _, ask := range []string{"auth-agent-req@openssh.com", "x11-req", "something@else"} {
		if ok, err := s.SendRequest(ask, true, nil); ok || err != nil {
			t.Errorf("%s: %v, %v", ask, ok, err)
		}
	}
	if err := s.Setenv("LANG", "C.UTF-8"); err != nil {
		t.Errorf("a variable: %v", err)
	}
}

// A port that stops being allowed ends the connection that forwards it.
func TestAForwardedPortIsCheckedAgain(t *testing.T) {
	g := newGate(t)
	c := g.in(t)
	conn, err := c.Dial("tcp", "localhost:8501")
	if err != nil {
		t.Fatal(err)
	}
	g.Tunnels.Hosting.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		return map[string]json.RawMessage{"hosting.ports": json.RawMessage(`["8600-8700"]`)}, nil
	}
	if err := g.Tunnels.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(conn); err == nil && len(g.heard()) == 1 {
		t.Error("the port stayed open")
	}
	_ = c.Wait()
	if got := g.heard(); !slices.Equal(got, []string{"ssh_session.open success", "ssh_session.close success not_allowed"}) {
		t.Errorf("heard %q", got)
	}
}

// deaf is a computer that stops reading what Iglu sends it.
type deaf struct {
	net.Conn
	now, closed chan struct{}
}

func (d *deaf) Read(b []byte) (int, error) {
	select {
	case <-d.now:
		<-d.closed
		return 0, net.ErrClosed
	default:
		return d.Conn.Read(b)
	}
}

type closing struct {
	net.Conn
	closed func()
}

func (c *closing) Close() error {
	c.closed()
	return c.Conn.Close()
}

// A computer that reads nothing blocks every answer to it, and is cut off all
// the same.
func TestAConnectionThatReadsNothingIsCut(t *testing.T) {
	g := newGate(t)
	cut := make(chan struct{})
	dial := g.Dial
	g.Dial = func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
		c, err := dial(ctx, addr)
		return &closing{c, sync.OnceFunc(func() { close(cut) })}, err
	}
	tcp, err := net.Dial("tcp", g.addr) //nolint:noctx // closed below
	if err != nil {
		t.Fatal(err)
	}
	conn := &deaf{Conn: tcp, now: make(chan struct{}), closed: make(chan struct{})}
	t.Cleanup(func() { close(conn.closed); _ = tcp.Close() })
	c, chans, reqs, err := ssh.NewClientConn(conn, g.addr, &ssh.ClientConfig{User: "risk", Auth: []ssh.AuthMethod{ssh.PublicKeys(g.key)}, HostKeyCallback: ssh.FixedHostKey(g.Host.PublicKey())})
	if err != nil {
		t.Fatal(err)
	}
	client := ssh.NewClient(c, chans, reqs)
	var typing []io.Writer
	for range 6 {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		in, err := s.StdinPipe()
		if err := errors.Join(err, s.Shell()); err != nil {
			t.Fatal(err)
		}
		typing = append(typing, in)
	}
	close(conn.now)
	for _, in := range typing { // each return is answered with a prompt, more than the connection holds
		go func() { _, _ = io.WriteString(in, strings.Repeat("\r", 200_000)) }()
	}
	time.Sleep(2 * time.Second)
	for range mostChannels + 20 {
		go func() { _, _, _ = client.OpenChannel("session", nil) }()
	}
	time.Sleep(500 * time.Millisecond)
	select {
	case <-cut:
		t.Fatal("it was cut before anything happened")
	default:
	}
	g.run(t, "UPDATE tunnels SET killed_at = now()")
	if err := g.Tunnels.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cut:
	case <-time.After(5 * time.Second):
		t.Error("the igloo's half is still open 5 seconds after the connection was closed")
	}
}

func TestAStoppingGatewaySaysSo(t *testing.T) {
	g := newGate(t)
	s, err := g.in(t).NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var told strings.Builder
	s.Stderr = &told
	if _, err := s.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	if err := s.Shell(); err != nil {
		t.Fatal(err)
	}
	g.stop()
	_ = s.Wait()
	if !strings.Contains(told.String(), "Iglu is restarting") {
		t.Errorf("told %q", told.String())
	}
	if got := g.heard(); !slices.Equal(got, []string{"ssh_session.open success", "ssh_session.close success stopping"}) {
		t.Errorf("heard %q", got)
	}
}

// Connections that never sign in cannot take every place.
func TestSilentConnectionsAreLimited(t *testing.T) {
	g := newGate(t)
	hello := func() (net.Conn, error) {
		conn, err := net.Dial("tcp", g.addr) //nolint:noctx // closed below
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, err = conn.Read(make([]byte, 1))
		return conn, err
	}
	var first net.Conn
	for i := range mostWaitingEach {
		conn, err := hello()
		if err != nil {
			t.Fatalf("connection %d: %v", i+1, err)
		}
		first = conn
	}
	if _, err := hello(); !errors.Is(err, io.EOF) && !isReset(err) {
		t.Fatalf("one too many: %v", err)
	}
	_ = first.Close()
	eventually(t, func() bool { _, _, err := g.connect(t, "risk", g.key); return err == nil })
}

func isReset(err error) bool { return err != nil && strings.Contains(err.Error(), "reset") }

func TestHostKeyIsTheSeeds(t *testing.T) {
	seed := []byte(strings.Repeat("k", 32))
	a, err := HostKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := HostKey(seed)
	if ssh.FingerprintSHA256(a.PublicKey()) != ssh.FingerprintSHA256(b.PublicKey()) {
		t.Error("the same seed made two keys")
	}
	if _, err := HostKey(seed[:31]); err == nil {
		t.Error("a short seed was taken")
	}
}

// oneWriter is an SSH channel as the library has it: its error stream and its
// end are not safe to use from two goroutines, which the race detector sees.
type oneWriter struct {
	ssh.Channel
	said  []byte
	ended bool
}

func (o *oneWriter) Stderr() io.ReadWriter { return o }
func (o *oneWriter) CloseWrite() error     { o.ended = true; return nil }
func (o *oneWriter) Write(b []byte) (int, error) {
	if o.ended {
		return 0, io.EOF
	}
	o.said = append(o.said, b...)
	return len(b), nil
}

// Iglu's last words come while a command still writes errors, or ends.
func TestLastWordsWaitForTheTerminalsOwnOutput(t *testing.T) {
	ch := &oneWriter{}
	errs := &errorStream{ch: ch}
	all := &terminals{open: map[*errorStream]struct{}{}}
	defer all.add(errs)()
	var work sync.WaitGroup
	work.Go(func() { all.tell("Iglu closed this connection") })
	work.Go(func() {
		for range 50 {
			_, _ = errs.Write([]byte("oops\n"))
		}
		errs.end()
	})
	work.Wait()
	if !ch.ended || strings.Count(string(ch.said), "oops\n") != 50 {
		t.Errorf("said %q, ended %v", ch.said, ch.ended)
	}
}

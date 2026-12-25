package sshgate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
)

const (
	// signInWait is how long a connection may take to sign in and reach its
	// igloo.
	signInWait = 30 * time.Second
	// mostWaiting is how many connections may be signing in at once, and
	// mostWaitingEach how many of them from one address.
	mostWaiting, mostWaitingEach = 100, 10
	// mostChannels is how many terminals, commands and forwarded ports one
	// connection may have open. An editor uses about ten.
	mostChannels = 100
)

// Gateway takes SSH connections from people's own computers and carries each
// into the igloo its user name says (spec §26.3).
type Gateway struct {
	Keys *Keys
	// Host is the gateway's own host key.
	Host ssh.Signer
	// Tunnels holds and checks the connections, and forwards ports.
	Tunnels *tunnel.Service
	// Agent asks a running igloo's agent to let one session key sign in.
	Agent func(ctx context.Context, ig store.Igloo, key agentapi.SSHSession) (agentapi.SSHReady, error)
	// Dial reaches an igloo's SSH server.
	Dial func(ctx context.Context, addr netip.AddrPort) (net.Conn, error)
	// Record writes to the audit log.
	Record func(ctx context.Context, e audit.Event)

	mu      sync.Mutex
	waiting map[netip.Addr]int
	total   int
}

// Serve answers connections on ln until ctx ends, then closes them all and
// returns once each is written down.
func (g *Gateway) Serve(ctx context.Context, ln net.Listener) error {
	defer context.AfterFunc(ctx, func() { _ = ln.Close() })()
	held, stop := tunnel.Stop(ctx)
	defer stop()
	var open sync.WaitGroup
	defer open.Wait()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return err
			}
			slog.WarnContext(ctx, "an SSH connection was not accepted", "event", "ssh.accept_failed", "error", err.Error())
			select { // most likely out of file descriptors, which passes
			case <-ctx.Done():
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		open.Go(func() {
			defer func() { _ = conn.Close() }()
			g.serve(held, conn)
		})
	}
}

// wait holds one of the places for connections that have not signed in yet.
func (g *Gateway) wait(from netip.Addr) (leave func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.total >= mostWaiting || g.waiting[from] >= mostWaitingEach {
		return nil, false
	}
	if g.waiting == nil {
		g.waiting = map[netip.Addr]int{}
	}
	g.total++
	g.waiting[from]++
	return sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.total--
		if g.waiting[from]--; g.waiting[from] == 0 {
			delete(g.waiting, from)
		}
	}), true
}

// joined is a connection that signed in: held in the tunnels table, with its
// other half into the igloo.
type joined struct {
	held  *tunnel.SSH
	igloo ssh.Conn
	name  string
	gone  chan struct{} // closed when the igloo ends its half
}

// serve carries one connection from its first byte to its last.
func (g *Gateway) serve(ctx context.Context, conn net.Conn) {
	from, _ := netip.ParseAddrPort(conn.RemoteAddr().String())
	addr := from.Addr().Unmap()
	leave, ok := g.wait(addr)
	if !ok {
		return
	}
	defer leave()
	hello, cancel := context.WithTimeout(ctx, signInWait)
	defer cancel()
	// A slow or silent client is cut off, and so is everyone at shutdown.
	signedIn := context.AfterFunc(hello, func() { _ = conn.Close() })

	// The igloo is reached before the sign-in succeeds, so that every reason
	// it cannot be is told in the same way, above "Permission denied".
	var in *joined
	config := &ssh.ServerConfig{
		ServerVersion: "SSH-2.0-Iglu",
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			row, err := g.Keys.find(hello, key)
			if err != nil {
				return nil, err
			}
			return &ssh.Permissions{ExtraData: map[any]any{keyRow{}: row}}, nil
		},
		// The client has now shown that it holds the private key.
		VerifiedPublicKeyCallback: func(meta ssh.ConnMetadata, _ ssh.PublicKey, p *ssh.Permissions, _ string) (*ssh.Permissions, error) {
			row, _ := p.ExtraData[keyRow{}].(store.SSHKeyByFingerprintRow)
			who := audit.Actor{UserID: row.SshKey.UserID.String(), Display: row.DisplayName, Provider: "ssh", IP: addr.String(), UserAgent: printable(string(meta.ClientVersion()))}
			got, err := g.join(ctx, hello, row, printable(meta.User()), who)
			if err != nil {
				return nil, g.refuse(hello, who, row, err)
			}
			in = got
			return p, nil
		},
	}
	config.AddHostKey(g.Host)
	person, channels, requests, err := ssh.NewServerConn(conn, config)
	if in != nil {
		defer func() {
			_ = in.igloo.Close()
			in.held.Close(tunnel.Finished)
		}()
	}
	if err != nil {
		slog.DebugContext(ctx, "an SSH sign-in failed", "event", "ssh.sign_in_failed", "source", addr.String(), "error", err.Error())
		return
	}
	if !signedIn() { // the wait ran out at the last moment, and closed conn
		return
	}
	leave()
	carry(person, channels, requests, in)
}

type keyRow struct{}

// join checks that the key may be used and the igloo entered, and connects to
// the igloo. The connection lasts as long as ctx; reaching it as long as hello.
func (g *Gateway) join(ctx, hello context.Context, row store.SSHKeyByFingerprintRow, name string, who audit.Actor) (*joined, error) {
	key := row.SshKey
	switch {
	case row.UserStatus != "active":
		return nil, tunnel.Refuse("suspended", "Your Iglu account is suspended.")
	case !key.ExpiresAt.Time.After(g.Keys.now()):
		return nil, tunnel.Refuse("key_expired", fmt.Sprintf("Your key %q has expired. Register a new one on your Profile page in Iglu.", key.Label))
	}
	q := store.New(g.Keys.pool)
	ig, err := q.IglooByName(hello, store.IglooByNameParams{OwnerID: key.UserID, Name: strings.ToLower(name)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, tunnel.Refuse("not_found", fmt.Sprintf("You have no igloo named %q. Connect as <igloo name>@<this server>.", name))
	}
	if err != nil {
		return nil, err
	}
	allowed, err := igloos.LocalEditor(ig.SettingsJson)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, tunnel.Refuse("local_ide_off", fmt.Sprintf("%s does not take connections from your own computer. Turn on Local editor in its settings, if your policies allow it.", ig.Name))
	}
	held, err := g.Tunnels.OpenSSH(ctx, key.UserID, key.ID, ig, func(ctx context.Context, opened bool, t tunnel.Tunnel) {
		action := t.Object() + ".close"
		if opened {
			action = t.Object() + ".open"
		}
		g.Record(ctx, audit.Event{Actor: who, Action: action, TargetType: t.Object(), TargetID: t.ID, Outcome: audit.Success, Details: t.Details()})
	})
	if err != nil {
		return nil, err
	}
	in := &joined{held: held, name: ig.Name, gone: make(chan struct{})}
	if in.igloo, err = g.reach(hello, ig, in.gone); err != nil {
		held.Close(tunnel.Unreachable)
		return nil, err
	}
	if err := q.SSHKeyUsed(hello, store.SSHKeyUsedParams{ID: key.ID, Now: at(g.Keys.now())}); err != nil {
		slog.WarnContext(hello, "a key's last use was not saved", "event", "ssh.key_use_failed", "error", err.Error())
	}
	return in, nil
}

// reach signs in to the igloo's SSH server as dev, with a key made for this
// connection. gone is closed when the igloo's half ends.
func (g *Gateway) reach(ctx context.Context, ig store.Igloo, gone chan struct{}) (ssh.Conn, error) {
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		return nil, err
	}
	ready, err := g.Agent(ctx, ig, agentapi.SSHSession{PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))})
	if err != nil {
		return nil, notReady(ig, err)
	}
	host, _, _, _, err := ssh.ParseAuthorizedKey([]byte(ready.HostKey))
	if err != nil {
		return nil, fmt.Errorf("sshgate: the igloo's host key: %w", err)
	}
	conn, err := g.Dial(ctx, netip.AddrPortFrom(*ig.Ip, agentapi.SSHPort))
	if err != nil {
		return nil, fmt.Errorf("sshgate: the igloo's SSH server: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	igloo, channels, requests, err := ssh.NewClientConn(conn, ig.Name, &ssh.ClientConfig{
		User: "dev", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.FixedHostKey(host), HostKeyAlgorithms: []string{host.Type()}, ClientVersion: "SSH-2.0-Iglu",
	})
	if err != nil || !stop() {
		_ = conn.Close()
		return nil, fmt.Errorf("sshgate: sign in to the igloo: %w", errors.Join(err, ctx.Err()))
	}
	// The igloo's server has nothing to ask of the person's computer.
	go ssh.DiscardRequests(requests)
	go func() {
		for ch := range channels {
			_ = ch.Reject(ssh.Prohibited, "not here")
		}
		close(gone)
	}()
	return igloo, nil
}

// notReady turns the agent's answers that the person can act on into words.
func notReady(ig store.Igloo, err error) error {
	r, ok := errors.AsType[*agentapi.Refused](err)
	older := ok && r.Status == http.StatusNotFound && ig.WorkspaceKind == igloos.KindWindowsVM // whose agent learned it later
	switch {
	case older, ok && r.Status == http.StatusNotImplemented:
		return tunnel.Refuse("no_ssh_server", fmt.Sprintf("%s was made from a template without an SSH server. Move it to the newest template in Iglu.", ig.Name))
	case ok && (r.Status == http.StatusConflict || r.Status == http.StatusNotFound):
		return tunnel.Refuse("starting", fmt.Sprintf("The SSH server of %s is not up yet. Try again in a minute.", ig.Name))
	}
	return err
}

// quiet are the refusals that are not worth an audit event: an editor that
// waits for its igloo tries again every few seconds.
var quiet = []string{"not_running", "starting", "too_many"}

// refuse writes down why a person with a registered key was not let in, and
// has their SSH client show it.
func (g *Gateway) refuse(ctx context.Context, who audit.Actor, row store.SSHKeyByFingerprintRow, err error) error {
	why, ok := tunnel.Refusal(err)
	if !ok {
		slog.ErrorContext(ctx, "an SSH connection did not reach its igloo", "event", "ssh.failed", "error", err.Error())
		why.Message = "Iglu could not reach the igloo. Try again."
	} else if !slices.Contains(quiet, why.Code) {
		g.Record(context.WithoutCancel(ctx), audit.Event{Actor: who, Action: "ssh_session.open", TargetType: "ssh_key", TargetID: row.SshKey.ID.String(), Outcome: audit.Denied,
			Details: map[string]any{"reason": why.Code}})
	}
	return &ssh.BannerError{Err: err, Message: "Iglu: " + why.Message + "\r\n"}
}

// find looks a key up. The answer is the same for a key nobody registered and
// for one that cannot be looked up now.
func (k *Keys) find(ctx context.Context, key ssh.PublicKey) (store.SSHKeyByFingerprintRow, error) {
	row, err := store.New(k.pool).SSHKeyByFingerprint(ctx, ssh.FingerprintSHA256(key))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.ErrorContext(ctx, "an SSH key could not be looked up", "event", "ssh.key_lookup_failed", "error", err.Error())
	}
	if err != nil {
		return row, errors.New("sshgate: this key is not registered")
	}
	return row, nil
}

// carry joins the person's half to the igloo's until either ends or Iglu cuts
// them.
func carry(person *ssh.ServerConn, channels <-chan ssh.NewChannel, requests <-chan *ssh.Request, in *joined) {
	// Every request about the whole connection is refused: ssh -R and the
	// forwarding of sockets among them (spec §26.3).
	go ssh.DiscardRequests(requests)
	var work sync.WaitGroup
	terminals := &terminals{open: map[*errorStream]struct{}{}}
	ctx, cancel := context.WithCancel(context.Background()) // of the forwarded ports
	// The cut does not wait for the loop below, which can be stuck on a
	// computer that reads nothing.
	work.Go(func() {
		select {
		case <-in.held.Done():
			terminals.tell("Iglu closed this connection to " + in.name + ": " + words(in.held.Why()))
		case <-in.gone:
		}
		cancel()
		_ = person.Close()
		_ = in.igloo.Close()
	})
	places := make(chan struct{}, mostChannels)
	for ch := range channels { // ends once the person's half is closed
		select {
		case places <- struct{}{}:
		default:
			_ = ch.Reject(ssh.ResourceShortage, "too many channels are open")
			continue
		}
		work.Go(func() {
			defer func() { <-places }()
			switch ch.ChannelType() {
			case "session":
				session(ch, in, terminals)
			case "direct-tcpip":
				forward(ctx, ch, in)
			default:
				_ = ch.Reject(ssh.Prohibited, "Iglu does not carry this")
			}
		})
	}
	_ = in.igloo.Close() // which ends the wait above
	work.Wait()
}

// words says why Iglu cut a connection.
func words(why string) string {
	switch why {
	case "killed":
		return "an administrator ended it, or you did in Iglu."
	case tunnel.SignedOut:
		return "your key was removed or has expired."
	case tunnel.NotAllowed:
		return "your policies or the igloo's settings no longer allow it."
	case "quarantined":
		return "the igloo is quarantined. Contact security."
	case "emergency_stop":
		return "the igloo is under an emergency stop."
	case tunnel.Stopping:
		return "Iglu is restarting. Connect again."
	case "not_owner":
		return "the igloo is no longer yours."
	}
	return "Iglu could not check that it is still allowed. Connect again."
}

// terminals are the open terminals and commands of a connection, to tell why
// it ends.
type terminals struct {
	mu   sync.Mutex
	open map[*errorStream]struct{}
}

func (t *terminals) add(e *errorStream) (done func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.open[e] = struct{}{}
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(t.open, e)
	}
}

// errorStream is the error stream of a terminal, where the igloo's own errors and
// Iglu's last words meet. An SSH channel takes one writer at a time there,
// and its end counts as one.
type errorStream struct {
	mu sync.Mutex
	ch ssh.Channel
}

func (e *errorStream) Write(b []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ch.Stderr().Write(b)
}

// end says that nothing more comes, on either stream.
func (e *errorStream) end() {
	e.mu.Lock()
	defer e.mu.Unlock()
	_ = e.ch.CloseWrite()
}

// tell writes line to each terminal. One that reads nothing holds the end up
// for a second at most.
func (t *terminals) tell(line string) {
	t.mu.Lock()
	open := make([]*errorStream, 0, len(t.open))
	for e := range t.open {
		open = append(open, e)
	}
	t.mu.Unlock()
	told := make(chan struct{})
	go func() {
		defer close(told)
		for _, e := range open {
			_, _ = io.WriteString(e, "\r\n"+line+"\r\n")
		}
	}()
	select {
	case <-told:
	case <-time.After(time.Second):
	}
}

// passed are the requests about a terminal or command that go through to the
// igloo. The others are refused, agent forwarding (auth-agent-req@openssh.com)
// and X11 (x11-req) among them.
var passed = []string{"pty-req", "env", "shell", "exec", "subsystem", "window-change", "signal", "break", "eow@openssh.com"}

// session joins one terminal, command or file transfer.
func session(ch ssh.NewChannel, in *joined, terminals *terminals) {
	inner, answers, err := in.igloo.OpenChannel("session", nil)
	if err != nil {
		_ = ch.Reject(ssh.ConnectionFailed, "the igloo did not open a session")
		return
	}
	defer func() { _ = inner.Close() }()
	outer, asks, err := ch.Accept()
	if err != nil {
		go ssh.DiscardRequests(answers)
		return
	}
	defer func() { _ = outer.Close() }()
	errs := &errorStream{ch: outer}
	defer terminals.add(errs)()

	// answering is held from passing a request on until the person's side has
	// its answer. A quick command is over before that, and closing its channel
	// then would leave the request without one.
	var answering sync.Mutex
	go func() {
		for r := range asks {
			answering.Lock()
			ok := false
			if slices.Contains(passed, r.Type) {
				ok, _ = inner.SendRequest(r.Type, r.WantReply, r.Payload)
			}
			if r.WantReply {
				_ = r.Reply(ok, nil)
			}
			answering.Unlock()
		}
		_ = inner.Close() // the person's side is closed
	}()
	go func() {
		_, _ = io.Copy(in.held.In(inner), outer)
		_ = inner.CloseWrite()
	}()
	var output sync.WaitGroup
	output.Go(func() { _, _ = io.Copy(in.held.Out(outer), inner) })
	output.Go(func() { _, _ = io.Copy(in.held.Out(errs), inner.Stderr()) })
	for r := range answers { // how the command ended
		if r.Type == "exit-status" || r.Type == "exit-signal" {
			_, _ = outer.SendRequest(r.Type, false, r.Payload)
		}
		if r.WantReply {
			_ = r.Reply(false, nil)
		}
	}
	output.Wait()
	answering.Lock()
	defer answering.Unlock()
	errs.end()
}

// destination is what a direct-tcpip channel asks for (RFC 4254 §7.2).
type destination struct {
	Host     string
	Port     uint32
	From     string
	FromPort uint32
}

// forward carries one connection of ssh -L or ssh -D to a port of the igloo's
// own localhost, through the agent and by the rules of hosting.ports.
func forward(ctx context.Context, ch ssh.NewChannel, in *joined) {
	var to destination
	if ssh.Unmarshal(ch.ExtraData(), &to) != nil || to.Port > 65535 {
		_ = ch.Reject(ssh.ConnectionFailed, "the request cannot be read")
		return
	}
	if host := strings.ToLower(to.Host); host != "localhost" && host != "127.0.0.1" && host != "::1" {
		_ = ch.Reject(ssh.Prohibited, "Iglu forwards ports of the igloo's own localhost only")
		return
	}
	up, err := in.held.Dial(ctx, int(to.Port))
	if err != nil {
		reason, message := ssh.ConnectionFailed, "nothing answers on port "+strconv.Itoa(int(to.Port))
		if why, ok := tunnel.Refusal(err); ok {
			reason, message = ssh.Prohibited, why.Message
		}
		_ = ch.Reject(reason, message)
		return
	}
	defer func() { _ = up.Close() }()
	outer, asks, err := ch.Accept()
	if err != nil {
		return
	}
	defer func() { _ = outer.Close() }()
	go func() {
		ssh.DiscardRequests(asks)
		_ = up.Close() // the person's side is closed
	}()
	go func() {
		_, _ = io.Copy(up, outer)
		_ = up.CloseWrite()
	}()
	_, _ = io.Copy(outer, up)
}

// printable keeps a client's own words to what can be logged and shown.
func printable(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return -1
		}
		return r
	}, s)
	return s[:min(len(s), 128)]
}

// HostKey is the gateway's host key from its 32-byte seed (audit.ServerKey).
func HostKey(seed []byte) (ssh.Signer, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("sshgate: the host key's seed has the wrong length")
	}
	return ssh.NewSignerFromKey(ed25519.NewKeyFromSeed(seed))
}

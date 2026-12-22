package tunnel

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// SSH is one connection through the SSH gateway (spec §26.3). It is held,
// checked, counted and killed like the iglu command's tunnels, and may forward
// ports by their rules.
type SSH struct {
	c     *command
	h     *held
	ig    store.Igloo
	leave func()
}

// OpenSSH opens a connection to an igloo of user's, which came with the
// registered key. The caller has checked both, and the igloo's own switch.
// Refusal says why it failed when it is the person's to know. record is as in
// Serve; when ctx ends, so does the connection.
func (s *Service) OpenSSH(ctx context.Context, user, key pgtype.UUID, ig store.Igloo, record func(ctx context.Context, opened bool, t Tunnel)) (*SSH, error) {
	q := store.New(s.pool)
	if err := ready(ig); err != nil {
		return nil, err
	}
	if err := underStop(ctx, q, ig); err != nil {
		return nil, err
	}
	leave, err := s.sshSeats.Take(user.String())
	if err != nil {
		return nil, refused(http.StatusTooManyRequests, "too_many", "You have too many SSH connections open. Close one and try again.")
	}
	id, err := q.InsertTunnel(ctx, store.InsertTunnelParams{Kind: "ssh", UserID: user, IglooID: ig.ID, SshKeyID: key, Now: at(s.Now())})
	if err != nil {
		leave()
		return nil, err
	}
	c := &command{s: s, caller: Caller{UserID: user.String()}, record: record, open: map[string]*held{}, killed: map[string]bool{}}
	c.ctx, c.end = context.WithCancelCause(ctx)
	h := &held{Tunnel: Tunnel{ID: id.String(), IglooID: ig.ID.String(), UserID: user.String(), KeyID: key.String(), SSH: true}, id: id, igloo: ig.ID}
	c.mu.Lock()
	c.keep("ssh", h)
	c.mu.Unlock()
	s.mu.Lock()
	s.commands[c] = struct{}{}
	s.mu.Unlock()
	return &SSH{c: c, h: h, ig: ig, leave: leave}, nil
}

// Refusal is what to tell the person about an error of this package, and
// false for one that is not theirs to know.
func Refusal(err error) (cliapi.Refusal, bool) {
	why, ok := errors.AsType[*refusal](err)
	if !ok {
		return cliapi.Refusal{}, false
	}
	return why.Refusal, true
}

// Refuse is a refusal with the gateway's own reason.
func Refuse(code, message string) error { return refused(http.StatusForbidden, code, "%s", message) }

// Stop is a context for OpenSSH that ends when ctx does, with Stopping as the
// reason in the record.
func Stop(ctx context.Context) (context.Context, context.CancelFunc) {
	out, end := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { end(ended(Stopping)) })
	return out, func() { stop(); end(ended(Finished)) }
}

// Done is closed when Iglu cuts the connection; Why then says what for.
func (x *SSH) Done() <-chan struct{} { return x.h.ctx.Done() }

// Why is one of this package's reasons. Call it after Done.
func (x *SSH) Why() string {
	<-x.h.ctx.Done()
	x.c.mu.Lock() // close holds it
	defer x.c.mu.Unlock()
	if x.h.why != "" {
		return x.h.why
	}
	return x.c.why()
}

// Close ends the connection and writes that it did, for why unless Iglu had
// a reason of its own already.
func (x *SSH) Close(why string) {
	x.c.end(ended(why))
	x.c.s.leave(x.c)
	x.leave()
}

// In counts what is written to w, towards the igloo.
func (x *SSH) In(w io.Writer) io.Writer { return counter{w, func(n int) { x.h.in.Add(int64(n)) }} }

// Out counts what is written to w, towards the person's computer.
func (x *SSH) Out(w io.Writer) io.Writer { return counter{w, func(n int) { x.h.out.Add(int64(n)) }} }

type counter struct {
	io.Writer
	add func(n int)
}

func (c counter) Write(p []byte) (int, error) {
	n, err := c.Writer.Write(p)
	c.add(n)
	return n, err
}

// Dial connects to a port on the igloo's loopback, for ssh -L and -D. The
// ports are those of hosting.ports (spec §26.3); hosting.local_forward is
// about the iglu command and is not asked, because SSH needs downloads on.
func (x *SSH) Dial(ctx context.Context, port int) (agentapi.Stream, error) {
	_, l, err := x.c.s.Hosting.Of(ctx, x.h.igloo)
	if err != nil {
		return nil, err
	}
	if err := portAllowed(l, port); err != nil {
		return nil, err
	}
	st, err := x.c.s.Dial(ctx, x.ig, port)
	if err != nil {
		return nil, err
	}
	return &forwarded{Stream: counted{st, x.h}, done: x.h.ports.add(port)}, nil
}

// forwarded is a stream to a port that counts as open until it is closed.
type forwarded struct {
	agentapi.Stream
	done func()
}

func (f *forwarded) Close() error {
	f.done()
	return f.Stream.Close()
}

// openPorts counts the open streams to each port.
type openPorts struct {
	mu sync.Mutex
	n  map[int]int
}

func (o *openPorts) add(port int) (done func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.n == nil {
		o.n = map[int]int{}
	}
	o.n[port]++
	return sync.OnceFunc(func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if o.n[port]--; o.n[port] == 0 {
			delete(o.n, port)
		}
	})
}

func (o *openPorts) list() []int {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]int, 0, len(o.n))
	for p := range o.n {
		out = append(out, p)
	}
	return out
}

// portsAllowed checks the ports an SSH connection forwards now.
func (s *Service) portsAllowed(ctx context.Context, h *held) error {
	ports := h.ports.list()
	if len(ports) == 0 {
		return nil
	}
	_, l, err := s.Hosting.Of(ctx, h.igloo)
	if err != nil {
		return err
	}
	for _, p := range ports {
		if err := portAllowed(l, p); err != nil {
			return err
		}
	}
	return nil
}

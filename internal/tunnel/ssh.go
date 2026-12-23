package tunnel

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// SSH is one connection through the SSH gateway (spec §26.3). It may forward
// ports by the rules of the iglu command's tunnels.
type SSH struct {
	*Held
	ig store.Igloo
}

// OpenSSH opens a connection to an igloo of user's, which came with the
// registered key. The caller has checked both, and the igloo's own switch.
// Refusal says why it failed when it is the person's to know. record is as in
// Serve; when ctx ends, so does the connection.
func (s *Service) OpenSSH(ctx context.Context, user, key pgtype.UUID, ig store.Igloo, record func(ctx context.Context, opened bool, t Tunnel)) (*SSH, error) {
	h := &held{Tunnel: Tunnel{UserID: user.String(), KeyID: key.String(), Kind: KindSSH}}
	h.check = func(ctx context.Context) error { return s.portsAllowed(ctx, h) }
	x, err := s.hold(ctx, &s.sshSeats, h, "SSH connections", ig, store.InsertTunnelParams{UserID: user, SshKeyID: key}, record)
	if err != nil {
		return nil, err
	}
	return &SSH{Held: x, ig: ig}, nil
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

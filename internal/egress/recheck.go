package egress

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"sync"
)

// open is an allowed connection still running, with what it was allowed for.
type open struct {
	src  netip.Addr
	ig   Igloo // as it was when allowed
	host string
	port int
	stop context.CancelFunc
}

// openConns are the connections Recheck looks at.
type openConns struct {
	mu    sync.Mutex
	conns map[*open]struct{}
}

func (o *openConns) add(c *open) (remove func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.conns == nil {
		o.conns = map[*open]struct{}{}
	}
	o.conns[c] = struct{}{}
	return func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		delete(o.conns, c)
	}
}

func (o *openConns) list() []*open {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]*open, 0, len(o.conns))
	for c := range o.conns {
		out = append(out, c)
	}
	return out
}

// OpenTo counts the igloo's open connections to its proxied data sources, by
// the source's slug (the live console's drawer, §19.5).
// shortcut: this server's own proxy only; add up every server's if Iglu ever runs more than one.
func (p *Proxy) OpenTo(igloo string) map[string]int {
	out := map[string]int{}
	for _, c := range p.open.list() {
		if c.ig.ID != igloo {
			continue
		}
		if slug := c.ig.Rules.Source(c.host, c.port); slug != "" {
			out[slug]++
		}
	}
	return out
}

// Recheck ends open connections the igloo may no longer make: its settings
// or its owner's entitlements changed, or it stopped, was quarantined or was
// deleted (§7.5). Each one ended is refused like a new request, and audited.
// A lookup that fails leaves the connection to the next pass.
func (p *Proxy) Recheck(ctx context.Context) error {
	type looked struct {
		ig  Igloo
		err error
	}
	seen := map[netip.Addr]looked{}
	var failed error
	for _, c := range p.open.list() {
		l, ok := seen[c.src]
		if !ok {
			l.ig, l.err = p.Igloo(ctx, c.src)
			seen[c.src] = l
		}
		reason := ""
		switch {
		case errors.Is(l.err, ErrUnknownIgloo), l.err == nil && l.ig.ID != c.ig.ID:
			reason = DenyUnknownIgloo
		case l.err != nil:
			failed = l.err
			continue
		default:
			_, reason = l.ig.Rules.Allows(c.host, c.port)
		}
		if reason == "" {
			continue
		}
		slog.Info("egress: ending a connection no longer allowed", "event", "egress.connection_ended", "igloo_id", c.ig.ID, "host", c.host, "port", c.port, "reason", reason)
		c.stop()
		if p.Denied != nil {
			p.Denied(ctx, c.ig, c.host, c.port, reason)
		}
	}
	return failed
}

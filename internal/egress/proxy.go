package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Deny reasons the proxy adds to the rules' own.
const (
	DenyUnknownIgloo = "unknown_igloo"
	DenyUnresolved   = "unresolved"
	DenyInternal     = "internal_address"
)

// ErrUnknownIgloo means no running igloo holds the source address.
var ErrUnknownIgloo = errors.New("egress: no running igloo has this address")

// Igloo is the igloo behind a source address, with its egress rules.
type Igloo struct {
	ID, Owner string
	Rules     Rules
}

// Proxy is the egress proxy (§7.5): an HTTP proxy that tunnels CONNECT and
// forwards plain HTTP for igloos, deciding on the host and port only. It
// never interprets TLS.
type Proxy struct {
	// Igloo finds the igloo behind a source address, or ErrUnknownIgloo.
	Igloo func(ctx context.Context, src netip.Addr) (Igloo, error)
	// Resolve and Dial default to the system resolver and a plain dialer.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	// Denied is told of every refusal, to log it (§7.5: user, igloo, host, port).
	Denied func(ctx context.Context, ig Igloo, host string, port int, reason string)
	// Decided, if set, is told of every decision: reason is empty when the
	// connection is allowed (the live console's Egress source, §19.5).
	Decided func(ig Igloo, host string, port int, reason string)
	// Usage, if set, counts every allowed connection (§7.5).
	Usage *Usage
	// MaxConns caps each igloo's open connections, and BytesPerSecond the
	// bandwidth they share, both ways together (§7.5). 0 means no limit.
	MaxConns       int
	BytesPerSecond float64
	// Limits, if set, gives both as the settings are now.
	Limits func() (maxConns int, bytesPerSecond float64)
	// Never are the igloo subnet and Iglu's own addresses: no name leads
	// there, whatever the rules say.
	Never []netip.Prefix

	limits limits
	open   openConns
}

const dialTimeout = 10 * time.Second

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var host string
	var port int
	switch {
	case r.Method == http.MethodConnect:
		h, ps, err := net.SplitHostPort(r.Host)
		host = h
		if err != nil {
			host = r.Host
		}
		port, _ = strconv.Atoi(ps)
	case r.URL.IsAbs() && r.URL.Scheme == "http":
		host, port = r.URL.Hostname(), 80
		if ps := r.URL.Port(); ps != "" {
			port, _ = strconv.Atoi(ps)
		}
	default:
		http.Error(w, "This is Iglu's egress proxy: use CONNECT, or an absolute http:// URL.", http.StatusBadRequest)
		return
	}

	// One name for a host, however the igloo writes it: the logs and the
	// anomaly rules compare what is counted here.
	host = strings.TrimSuffix(strings.ToLower(host), ".")

	ctx := r.Context()
	src, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		p.refuse(ctx, w, Igloo{}, host, port, DenyUnknownIgloo)
		return
	}
	ig, err := p.Igloo(ctx, src.Addr().Unmap())
	if err != nil {
		if !errors.Is(err, ErrUnknownIgloo) {
			slog.Error("egress: igloo lookup", "event", "egress.lookup_failed", "from", src.Addr(), "err", err)
		}
		p.refuse(ctx, w, Igloo{}, host, port, DenyUnknownIgloo)
		return
	}
	reason := DenyBadHost
	if port > 0 && port < 65536 {
		_, reason = ig.Rules.Allows(host, port)
	}
	if reason != "" {
		p.refuse(ctx, w, ig, host, port, reason)
		return
	}
	addrs, reason := p.publicAddrs(ctx, ig.Rules, host, port)
	if reason != "" {
		p.refuse(ctx, w, ig, host, port, reason)
		return
	}

	maxConns, bytesPerSecond := p.MaxConns, p.BytesPerSecond
	if p.Limits != nil {
		maxConns, bytesPerSecond = p.Limits()
	}
	bandwidth, release, ok := p.limits.take(ig.ID, maxConns, bytesPerSecond)
	if !ok {
		p.refuse(ctx, w, ig, host, port, DenyTooManyConnections)
		return
	}
	defer release() // tunnel and forward return once the connection is over
	metrics.EgressRequests.WithLabelValues("allow", "").Inc()
	if p.Decided != nil {
		p.Decided(ig, host, port, "")
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer p.open.add(&open{src: src.Addr().Unmap(), ig: ig, host: host, port: port, stop: stop})()
	r = r.WithContext(ctx)
	to := upstream{ig: ig, host: host, addrs: addrs, port: port, bandwidth: bandwidth}
	if r.Method == http.MethodConnect {
		p.tunnel(w, r, to)
		return
	}
	p.forward(w, r, to)
}

// publicAddrs resolves host and refuses it when any answer is not a public
// address, so that no name (or rebinding trick) leads into the firm. The
// hosts and networks of internalAllowed are the exceptions, and the
// collaboration server, which an admin names for being on Iglu's own host.
func (p *Proxy) publicAddrs(ctx context.Context, rules Rules, host string, port int) ([]netip.Addr, string) {
	resolve := p.Resolve
	if resolve == nil {
		resolve = lookup
	}
	var addrs []netip.Addr
	var err error
	if a, ok := literal(host); ok {
		addrs = []netip.Addr{a}
	} else {
		addrs, err = resolve(ctx, host)
	}
	if err != nil || len(addrs) == 0 {
		return nil, DenyUnresolved
	}
	collab := covers(rules.Collab, strings.TrimSuffix(strings.ToLower(host), "."), port)
	for _, a := range addrs {
		if a = a.Unmap().WithZone(""); collab && !a.IsLinkLocalUnicast() && !a.IsMulticast() && !a.IsUnspecified() {
			continue
		}
		if Forbidden(a, p.Never) || !Public(a) && !rules.internalAllowed(host, port, a) {
			return nil, DenyInternal
		}
	}
	return addrs, ""
}

// Forbidden reports addresses no rule opens: this host, the link (and so a
// cloud's metadata service), multicast, and those in never.
func Forbidden(a netip.Addr, never []netip.Prefix) bool {
	a = a.Unmap().WithZone("")
	return a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsMulticast() || a.IsUnspecified() ||
		slices.ContainsFunc(never, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Unreachable says why igloos cannot reach host because of where it resolves,
// or nothing: a registry or gateway address outside networks
// (network.internal_service_cidrs) answers this server but not them. A name
// that does not resolve here says nothing.
func Unreachable(ctx context.Context, resolve func(context.Context, string) ([]netip.Addr, error), host string, networks, never []netip.Prefix) string {
	if resolve == nil {
		resolve = lookup
	}
	addrs, err := resolve(ctx, host)
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		switch {
		case Forbidden(a, never):
			return fmt.Sprintf("Igloos cannot reach %s: it resolves to %s, which the egress proxy always refuses (loopback, link-local, the igloo subnet or Iglu itself).", host, a.Unmap())
		case !Public(a) && !slices.ContainsFunc(networks, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) }):
			return fmt.Sprintf("Igloos cannot reach %s: it resolves to the internal address %s, outside Internal registry and AI gateway networks (network.internal_service_cidrs).", host, a.Unmap())
		}
	}
	return ""
}

func lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// upstream is where an allowed request goes, and what it is counted against.
type upstream struct {
	ig        Igloo
	host      string
	addrs     []netip.Addr
	port      int
	bandwidth *rate.Limiter // nil: no limit
}

// dial connects to the first address that answers. Only checked addresses
// are dialled, never the name, so a second DNS answer cannot differ.
func (p *Proxy) dial(ctx context.Context, to upstream) (net.Conn, error) {
	dial := p.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: dialTimeout}
		dial = d.DialContext
	}
	var errs []error
	for _, a := range to.addrs {
		c, err := dial(ctx, "tcp", netip.AddrPortFrom(a.Unmap(), uint16(to.port)).String()) //nolint:gosec // port checked to be 1-65535
		if err == nil {
			if to.bandwidth != nil {
				c = &throttled{Conn: c, limit: to.bandwidth}
			}
			if p.Usage != nil {
				c = &counted{Conn: c, f: p.Usage.open(to.ig, to.host)}
			}
			return c, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request, to upstream) {
	up, err := p.dial(r.Context(), to)
	if err != nil {
		http.Error(w, "The destination did not answer.", http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		_ = up.Close()
		http.Error(w, "Tunnelling is not supported here.", http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		_ = up.Close()
		return
	}
	if _, err := down.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		_ = up.Close()
		_ = down.Close()
		return
	}
	// Recheck ends the tunnel by cancelling its context; so does its own end.
	go func() {
		<-r.Context().Done()
		_ = up.Close()
		_ = down.Close()
	}()
	done := make(chan struct{}, 2)
	pipe := func(dst net.Conn, src io.Reader) {
		_, _ = io.Copy(dst, src)
		if tc, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = tc.CloseWrite()
		}
		done <- struct{}{}
	}
	go pipe(up, buf) // buf holds anything the client sent after the CONNECT
	go pipe(down, up)
	<-done
	<-done
	_ = up.Close()
	_ = down.Close()
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, to upstream) {
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) { pr.Out.URL = pr.In.URL; pr.Out.Host = pr.In.Host },
		Transport: &http.Transport{
			Proxy:               nil, // never chain to the server's own proxy
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: dialTimeout,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return p.dial(ctx, to)
			},
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "The destination did not answer.", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

func (p *Proxy) refuse(ctx context.Context, w http.ResponseWriter, ig Igloo, host string, port int, reason string) {
	metrics.EgressRequests.WithLabelValues("deny", reason).Inc()
	if p.Decided != nil {
		p.Decided(ig, host, port, reason)
	}
	if p.Denied != nil {
		p.Denied(ctx, ig, host, port, reason)
	}
	http.Error(w, "Iglu's egress policy does not allow this destination ("+reason+").", http.StatusForbidden)
}

// reserved are ranges outside the private and local ones Go knows that must
// not be reached either: shared address space, benchmarking, documentation,
// reserved, and the IPv6 translation prefixes that can wrap a private IPv4.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("2001::/32"),
}

// Public reports whether a is a public unicast address.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range reserved {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

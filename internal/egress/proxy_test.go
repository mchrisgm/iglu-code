package egress

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/metrics/metricstest"
)

// harness runs the proxy in front of one upstream server. Every name
// resolves to addrs, and every dial goes to the upstream, recording the
// address the proxy asked for.
type harness struct {
	proxy  *httptest.Server
	mu     sync.Mutex
	dialed []string
	denied []string
	usage  *Usage
	p      *Proxy
	// domains is what the igloo is allowed now; a test may change it.
	domains []string
	// data is its attached data sources' HTTPS targets, sources the slug of each.
	data    []string
	sources map[string]string
}

func newHarness(t *testing.T, upstream string, addrs ...string) *harness {
	return newLimitedHarness(t, 0, upstream, addrs...)
}

func newLimitedHarness(t *testing.T, maxConns int, upstream string, addrs ...string) *harness {
	t.Helper()
	h := &harness{usage: &Usage{}, domains: []string{"allowed.example", "allowed.example:80", "missing.example"}}
	p := &Proxy{
		MaxConns: maxConns,
		Usage:    h.usage,
		Igloo: func(_ context.Context, src netip.Addr) (Igloo, error) {
			if !src.IsLoopback() {
				return Igloo{}, ErrUnknownIgloo
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			return Igloo{ID: "igloo-1", Owner: "user-1", Rules: Rules{Mode: "allowlist", Domains: h.domains, Data: h.data, DataSource: h.sources,
				DataNetworks: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}}}, nil
		},
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host == "missing.example" {
				return nil, errors.New("no such host")
			}
			var out []netip.Addr
			for _, a := range addrs {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		},
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			h.mu.Lock()
			h.dialed = append(h.dialed, addr)
			h.mu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, upstream)
		},
		Denied: func(_ context.Context, ig Igloo, host string, port int, reason string) {
			h.mu.Lock()
			h.denied = append(h.denied, fmt.Sprintf("%s %s:%d %s", ig.ID, host, port, reason))
			h.mu.Unlock()
		},
	}
	h.p = p
	h.proxy = httptest.NewServer(p)
	t.Cleanup(h.proxy.Close)
	return h
}

// connect sends a CONNECT for target and returns the connection and the
// status line.
func (h *harness) connect(t *testing.T, target string) (net.Conn, *bufio.Reader, int) {
	t.Helper()
	c, err := net.Dial("tcp", h.proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return c, br, resp.StatusCode
}

func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); _ = c.Close() }()
		}
	}()
	return ln.Addr().String()
}

// settled waits until every counted connection has closed.
func settled(t *testing.T, u *Usage) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		u.mu.Lock()
		open := 0
		for f := range u.flows {
			if !f.closed.Load() {
				open++
			}
		}
		u.mu.Unlock()
		if open == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d connections still open", open)
		}
	}
}

func TestConnectTunnelsToTheCheckedAddress(t *testing.T) {
	h := newHarness(t, echoServer(t), "93.184.216.34")
	allowed, out, in := metricstest.Total(metrics.EgressRequests, "decision", "allow"), metricstest.Total(metrics.EgressBytesOut), metricstest.Total(metrics.EgressBytesIn)
	c, br, status := h.connect(t, "allowed.example:443")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if _, err := fmt.Fprint(c, "ping\n"); err != nil {
		t.Fatal(err)
	}
	line, err := br.ReadString('\n')
	if err != nil || line != "ping\n" {
		t.Fatalf("echo %q, %v", line, err)
	}
	if len(h.dialed) != 1 || h.dialed[0] != "93.184.216.34:443" {
		t.Errorf("dialed %v, want the resolved address", h.dialed)
	}
	// The allow is counted for the igloo and host, with its bytes each way,
	// once the tunnel has closed: an upload is counted after the write to
	// the destination returns, which can be after the echo came back.
	_ = c.Close()
	settled(t, h.usage)
	rows := h.usage.Take(time.Date(2026, 12, 20, 9, 30, 41, 0, time.UTC))
	want := UsageRow{Igloo: "igloo-1", Owner: "user-1", Host: "allowed.example", Minute: time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC), Connections: 1, BytesUp: 5, BytesDown: 5}
	if len(rows) != 1 || rows[0] != want {
		t.Errorf("usage = %+v, want %+v", rows, want)
	}
	if metricstest.Total(metrics.EgressRequests, "decision", "allow") < allowed+1 || metricstest.Total(metrics.EgressBytesOut) < out+5 || metricstest.Total(metrics.EgressBytesIn) < in+5 {
		t.Error("the allow and its bytes were not counted for /metrics")
	}
}

func TestConnectRefusals(t *testing.T) {
	for _, c := range []struct {
		name, target string
		addrs        []string
		want         string
	}{
		{"a host the rules refuse", "blocked.example:443", []string{"93.184.216.34"}, "igloo-1 blocked.example:443 not_allowed"},
		{"a host written another way", "Blocked.EXAMPLE.:443", []string{"93.184.216.34"}, "igloo-1 blocked.example:443 not_allowed"},
		{"a name that resolves inside the firm", "allowed.example:443", []string{"10.1.2.3"}, "igloo-1 allowed.example:443 internal_address"},
		{"one internal address among public ones", "allowed.example:443", []string{"93.184.216.34", "127.0.0.1"}, "igloo-1 allowed.example:443 internal_address"},
		{"the shared address space", "allowed.example:443", []string{"100.64.0.9"}, "igloo-1 allowed.example:443 internal_address"},
		{"an IPv4-mapped private address", "allowed.example:443", []string{"::ffff:192.168.1.1"}, "igloo-1 allowed.example:443 internal_address"},
		{"a name that does not resolve", "missing.example:443", nil, "igloo-1 missing.example:443 unresolved"},
		{"an IP literal", "93.184.216.34:443", nil, "igloo-1 93.184.216.34:443 ip_literal"},
		{"no port", "allowed.example", nil, "igloo-1 allowed.example:0 bad_host"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, echoServer(t), c.addrs...)
			reason := c.want[strings.LastIndex(c.want, " ")+1:]
			denied := metricstest.Total(metrics.EgressRequests, "decision", "deny", "reason", reason)
			if _, _, status := h.connect(t, c.target); status != http.StatusForbidden {
				t.Errorf("status %d, want 403", status)
			}
			if metricstest.Total(metrics.EgressRequests, "decision", "deny", "reason", reason) < denied+1 {
				t.Errorf("the %s denial was not counted for /metrics", reason)
			}
			if len(h.dialed) != 0 {
				t.Errorf("dialed %v", h.dialed)
			}
			if len(h.denied) != 1 || h.denied[0] != c.want {
				t.Errorf("denied %v, want %q", h.denied, c.want)
			}
		})
	}
}

func TestAttachedDataMayBeReachedInsideTheDataNetworksOnly(t *testing.T) {
	for _, c := range []struct {
		name, target, addr string
		data               []string
		status             int
	}{
		{"an attached source inside the data networks", "api.firm.example:443", "10.20.1.5", []string{"api.firm.example"}, http.StatusOK},
		{"an attached source outside them", "api.firm.example:443", "10.1.2.3", []string{"api.firm.example"}, http.StatusForbidden},
		{"another port of the source", "api.firm.example:8443", "10.20.1.5", []string{"api.firm.example"}, http.StatusForbidden},
		{"an allowed domain inside the data networks", "allowed.example:443", "10.20.1.5", []string{"api.firm.example"}, http.StatusForbidden},
		{"a source no longer attached", "api.firm.example:443", "10.20.1.5", nil, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, echoServer(t), c.addr)
			h.data = c.data
			if _, _, status := h.connect(t, c.target); status != c.status {
				t.Errorf("status %d, want %d (denied %v)", status, c.status, h.denied)
			}
		})
	}
}

func TestPlainHTTPIsForwardedWithoutTheIgloosAddress(t *testing.T) {
	var got http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = io.WriteString(w, "hello from "+r.Host+r.URL.Path) //nolint:gosec // G705: a test server answering the test
	}))
	defer upstream.Close()
	h := newHarness(t, upstream.Listener.Addr().String(), "93.184.216.34")
	proxyURL, _ := url.Parse(h.proxy.URL)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}

	resp, err := client.Get("http://allowed.example:80/debian/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello from allowed.example:80/debian/" {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if v := got.Get("X-Forwarded-For"); v != "" {
		t.Errorf("X-Forwarded-For %q leaks the igloo's address", v)
	}
	if len(h.dialed) != 1 || h.dialed[0] != "93.184.216.34:80" {
		t.Errorf("dialed %v", h.dialed)
	}

	resp, err = client.Get("http://blocked.example/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a refused host answered %d", resp.StatusCode)
	}
}

func TestOnlyCONNECTAndPlainHTTPAreProxied(t *testing.T) {
	h := newHarness(t, echoServer(t), "93.184.216.34")
	for _, raw := range []string{
		"GET / HTTP/1.1\r\nHost: allowed.example\r\n\r\n",                        // not a proxy request
		"GET https://allowed.example/ HTTP/1.1\r\nHost: allowed.example\r\n\r\n", // https must use CONNECT
		"GET ftp://allowed.example/ HTTP/1.1\r\nHost: allowed.example\r\n\r\n",   // another scheme
	} {
		c, err := net.Dial("tcp", h.proxy.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprint(c, raw); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		_ = c.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%q answered %d", strings.SplitN(raw, "\r\n", 2)[0], resp.StatusCode)
		}
	}
	if len(h.dialed) != 0 {
		t.Errorf("dialed %v", h.dialed)
	}
}

func TestAnUnknownSourceGetsNothing(t *testing.T) {
	p := &Proxy{Igloo: func(context.Context, netip.Addr) (Igloo, error) { return Igloo{}, ErrUnknownIgloo }}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodConnect, "github.com:443", nil)
	req.RemoteAddr = "10.77.0.9:40000"
	p.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("status %d", rec.Code)
	}
}

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1::": true,
		"10.0.0.1": false, "172.16.5.4": false, "192.168.0.1": false, "127.0.0.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "0.0.0.0": false, "255.255.255.255": false, "224.0.0.1": false, "198.18.0.1": false,
		"::1": false, "fe80::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "64:ff9b::a00:1": false, "2002:a00:1::": false,
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("Public(%s) = %v", addr, got)
		}
	}
}

func TestAnIglooHasAConnectionLimit(t *testing.T) {
	h := newLimitedHarness(t, 1, echoServer(t), "93.184.216.34")
	first, _, status := h.connect(t, "allowed.example:443")
	if status != http.StatusOK {
		t.Fatalf("first: %d", status)
	}
	if _, _, status := h.connect(t, "allowed.example:443"); status != http.StatusForbidden {
		t.Fatalf("over the limit: %d, want 403", status)
	}
	h.mu.Lock()
	denied := strings.Join(h.denied, ";")
	h.mu.Unlock()
	if !strings.Contains(denied, "igloo-1 allowed.example:443 "+DenyTooManyConnections) {
		t.Errorf("denied %q, want the limit recorded", denied)
	}
	// Closing the first frees its place.
	_ = first.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, _, status := h.connect(t, "allowed.example:443")
		if status == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after closing: %d", status)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAnOpenTunnelEndsWhenItIsNoLongerAllowed(t *testing.T) {
	h := newHarness(t, echoServer(t), "93.184.216.34")
	h.data, h.sources = []string{"allowed.example"}, map[string]string{"allowed.example": "prices"}
	kept, keptReader, status := h.connect(t, "allowed.example:443")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if got := h.p.OpenData(); len(got) != 1 || len(got["igloo-1"]) != 1 || got["igloo-1"]["prices"] != 1 {
		t.Errorf("open to data sources %v", got)
	}
	// Still allowed: the recheck leaves it alone.
	if err := h.p.Recheck(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(kept, "ping\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := keptReader.ReadString('\n'); err != nil || line != "ping\n" {
		t.Fatalf("echo %q, %v", line, err)
	}

	// The settings change: the next recheck ends it, and says why.
	h.mu.Lock()
	h.domains, h.data = []string{"other.example"}, nil
	h.mu.Unlock()
	if err := h.p.Recheck(t.Context()); err != nil {
		t.Fatal(err)
	}
	_ = kept.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := keptReader.ReadString('\n'); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the tunnel is still open: %v", err)
	}
	h.mu.Lock()
	denied := strings.Join(h.denied, ";")
	h.mu.Unlock()
	if !strings.Contains(denied, "igloo-1 allowed.example:443 not_allowed") {
		t.Errorf("denied %q, want the ended tunnel recorded", denied)
	}
}

// §9.4, §12.11: a registry mirror or AI gateway on the firm's network is
// reached only by the igloo's own names, inside the listed networks.
func TestRegistriesAndGatewaysMayBeInsideTheListedNetworksOnly(t *testing.T) {
	rules := Rules{Mode: "allowlist", Domains: []string{"wiki.firm.example"},
		Always: []string{"mirror.firm.example"}, Internal: []string{"mirror.firm.example", "gw.firm.example"},
		InternalNetworks: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("127.0.0.0/8"),
			netip.MustParsePrefix("169.254.0.0/16")}}
	never := []netip.Prefix{netip.MustParsePrefix("10.77.0.0/22"), netip.MustParsePrefix("10.0.5.20/32")}
	for _, tc := range []struct {
		name, host, addr, want string
	}{
		{"a mirror inside the list", "mirror.firm.example", "10.1.2.3", ""},
		{"a gateway inside the list", "gw.firm.example", "10.1.2.3", ""},
		{"a name only a domain set allows", "wiki.firm.example", "10.1.2.3", DenyInternal},
		{"a mirror outside the list", "mirror.firm.example", "192.168.1.1", DenyInternal},
		{"a mirror on loopback", "mirror.firm.example", "127.0.0.1", DenyInternal},
		{"a mirror on link-local", "mirror.firm.example", "169.254.169.254", DenyInternal},
		{"a mirror on another igloo", "mirror.firm.example", "10.77.0.9", DenyInternal},
		{"a mirror on Iglu's own address", "mirror.firm.example", "::ffff:10.0.5.20", DenyInternal},
	} {
		p := &Proxy{Never: never, Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(tc.addr)}, nil
		}}
		if _, got := p.publicAddrs(t.Context(), rules, tc.host, 443); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// §7.5, §12.19: the collaboration server runs on Iglu's own host. Nothing else
// there is reached by naming it, and it never leads to a cloud's metadata.
func TestTheCollaborationServerMayBeOnIglusOwnHost(t *testing.T) {
	never := []netip.Prefix{netip.MustParsePrefix("10.0.5.20/32")}
	for _, tc := range []struct {
		name, host string
		port       int
		addr, want string
	}{
		{"on loopback", "Collab.firm.example.", 8100, "127.0.0.1", ""},
		{"on Iglu's own address", "collab.firm.example", 8100, "::ffff:10.0.5.20", ""},
		{"another port of the host", "collab.firm.example", 5432, "127.0.0.1", DenyInternal},
		{"another name", "wiki.firm.example", 8100, "127.0.0.1", DenyInternal},
		{"the metadata service", "collab.firm.example", 8100, "::ffff:169.254.169.254", DenyInternal},
		{"no address", "collab.firm.example", 8100, "0.0.0.0", DenyInternal},
		{"given by address", "127.0.0.1", 8101, "", ""},
		{"by address, another port", "127.0.0.1", 8100, "", DenyInternal},
	} {
		p := &Proxy{Never: never, Resolve: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(tc.addr)}, nil
		}}
		rules := Rules{Mode: "allowlist", Collab: []string{"collab.firm.example:8100", "127.0.0.1:8101"}}
		if _, got := p.publicAddrs(t.Context(), rules, tc.host, tc.port); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		if ok, _ := rules.Allows(tc.host, tc.port); ok != (tc.want == "" || tc.addr != "127.0.0.1" && tc.addr != "") {
			t.Errorf("%s: allowed %v", tc.name, ok)
		}
	}
}

// Test connection says when igloos cannot reach what the server can.
func TestUnreachableNamesTheInternalAddress(t *testing.T) {
	networks := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for addr, want := range map[string]bool{"93.184.216.34": false, "10.1.2.3": false, "192.168.1.1": true, "127.0.0.1": true} {
		resolve := func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(addr)}, nil
		}
		if got := Unreachable(t.Context(), resolve, "mirror.firm.example", networks, nil); (got != "") != want {
			t.Errorf("%s: %q", addr, got)
		}
	}
}

// §7.5: a listed literal still has its address checked, and is not resolved.
func TestAListedIPLiteralStillHasItsAddressChecked(t *testing.T) {
	rules := Rules{Data: []string{"10.20.1.5", "127.0.0.1", "192.168.1.1"}, DataNetworks: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")},
		Always: []string{"[fd00::5]:8443"}, Internal: []string{"[fd00::5]:8443"}, InternalNetworks: []netip.Prefix{netip.MustParsePrefix("fd00::/8")}}
	p := &Proxy{Resolve: func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("asked DNS") }}
	for _, tc := range []struct {
		host string
		port int
		want string
	}{
		{"10.20.1.5", 443, ""}, {"fd00::5", 8443, ""}, {"127.0.0.1", 443, DenyInternal}, {"192.168.1.1", 443, DenyInternal},
	} {
		if _, got := p.publicAddrs(t.Context(), rules, tc.host, tc.port); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.host, got, tc.want)
		}
	}
}

package api

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"testing"
	"time"
)

func prefixes(t *testing.T, cidrs ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, len(cidrs))
	for i, c := range cidrs {
		out[i] = netip.MustParsePrefix(c)
	}
	return out
}

func TestClientIP(t *testing.T) {
	trusted := prefixes(t, "10.0.0.0/8", "fd00::/8")
	cases := []struct {
		name   string
		remote string
		xff    []string
		want   string
	}{
		{"direct client, no header", "203.0.113.7:4000", nil, "203.0.113.7"},
		// Spec §31: X-Forwarded-For is trusted only from a trusted peer.
		{"untrusted peer cannot spoof the header", "203.0.113.7:4000", []string{"1.2.3.4"}, "203.0.113.7"},
		{"trusted proxy passes the client on", "10.0.0.1:4000", []string{"198.51.100.9"}, "198.51.100.9"},
		// The right-most untrusted address wins: everything left of it is client-supplied.
		{"client-supplied entries are ignored", "10.0.0.1:4000", []string{"1.2.3.4, 198.51.100.9"}, "198.51.100.9"},
		{"a chain of trusted proxies is skipped", "10.0.0.1:4000", []string{"198.51.100.9, 10.0.0.2, 10.0.0.3"}, "198.51.100.9"},
		{"several header lines are read as one list", "10.0.0.1:4000", []string{"1.2.3.4", "198.51.100.9, 10.0.0.2"}, "198.51.100.9"},
		{"only trusted addresses falls back to the peer", "10.0.0.1:4000", []string{"10.0.0.2"}, "10.0.0.1"},
		{"trusted proxy without the header", "10.0.0.1:4000", nil, "10.0.0.1"},
		{"garbage right of the client falls back to the peer", "10.0.0.1:4000", []string{"198.51.100.9, not-an-ip"}, "10.0.0.1"},
		{"IPv6 peer and client", "[fd00::1]:4000", []string{"2001:db8::5"}, "2001:db8::5"},
		{"IPv4-mapped IPv6 peer matches an IPv4 range", "[::ffff:10.0.0.1]:4000", []string{"198.51.100.9"}, "198.51.100.9"},
		{"entries with ports are not addresses", "10.0.0.1:4000", []string{"198.51.100.9:1234"}, "10.0.0.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			r.RemoteAddr = c.remote
			for _, v := range c.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := clientIP(r, trusted).String(); got != c.want {
				t.Errorf("clientIP = %s, want %s", got, c.want)
			}
		})
	}
}

func TestClientIPWithNoTrustedProxiesIsAlwaysThePeer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.0.0.1:4000"
	r.Header.Set("X-Forwarded-For", "198.51.100.9")
	if got := clientIP(r, nil).String(); got != "10.0.0.1" {
		t.Errorf("clientIP = %s, want the peer 10.0.0.1", got)
	}
}

// fakeClock is a manually advanced clock for the limiter.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newTestLimiter(perMinute int) (*rateLimiter, *fakeClock) {
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	l := newRateLimiter(perMinute)
	l.now = clock.now
	return l, clock
}

func TestRateLimiterAllowsTheLimitThenRefuses(t *testing.T) {
	l, clock := newTestLimiter(300)
	ip := netip.MustParseAddr("198.51.100.9")
	for i := range 300 {
		if ok, _ := l.allow(ip); !ok {
			t.Fatalf("request %d was refused inside the limit", i+1)
		}
	}
	ok, retry := l.allow(ip)
	if ok {
		t.Fatal("request 301 in the same instant was allowed")
	}
	if retry <= 0 || retry > time.Second {
		t.Errorf("retry-after = %v, want a fraction of a second at 5 requests per second", retry)
	}

	clock.t = clock.t.Add(time.Minute)
	if ok, _ := l.allow(ip); !ok {
		t.Error("still refused after a full minute")
	}
}

// Spec §15.3: the limit per address is every server's together, a share each.
func TestServersShareTheLimitPerAddress(t *testing.T) {
	l, _ := newTestLimiter(300)
	running := 3
	l.servers = func() int { return running }
	n := 0
	for ok := true; ok; n++ {
		ok, _ = l.allow(netip.MustParseAddr("198.51.100.9"))
	}
	if n-1 != 100 {
		t.Errorf("one of three servers let %d through, want 100", n-1)
	}
	running = 0 // none has beaten yet
	if ok, _ := l.allow(netip.MustParseAddr("198.51.100.10")); !ok {
		t.Error("refused before the servers know each other")
	}
}

func TestRateLimiterKeepsClientsApart(t *testing.T) {
	l, _ := newTestLimiter(2)
	a, b := netip.MustParseAddr("198.51.100.1"), netip.MustParseAddr("198.51.100.2")
	l.allow(a)
	l.allow(a)
	if ok, _ := l.allow(a); ok {
		t.Fatal("a was not limited")
	}
	if ok, _ := l.allow(b); !ok {
		t.Error("b was limited by a's requests")
	}
}

func TestRateLimiterCountsAnIPv6SlashSixtyFourAsOneClient(t *testing.T) {
	// One customer usually holds a whole /64 and could otherwise rotate addresses.
	l, _ := newTestLimiter(2)
	l.allow(netip.MustParseAddr("2001:db8:1:2::1"))
	l.allow(netip.MustParseAddr("2001:db8:1:2::2"))
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8:1:2:ffff::3")); ok {
		t.Error("a third address in the same /64 was allowed")
	}
	if ok, _ := l.allow(netip.MustParseAddr("2001:db8:1:3::1")); !ok {
		t.Error("a different /64 was limited")
	}
}

func TestRateLimiterForgetsIdleClients(t *testing.T) {
	l, clock := newTestLimiter(300)
	for i := range 1000 {
		l.allow(netip.AddrFrom4([4]byte{198, 51, byte(i >> 8), byte(i)}))
	}
	clock.t = clock.t.Add(5 * time.Minute)
	l.allow(netip.MustParseAddr("203.0.113.1")) // any request triggers the sweep
	if n := len(l.buckets); n > 1 {
		t.Errorf("%d buckets kept after every client went idle; memory would grow without bound", n)
	}
}

func TestServerAnswers429InTheErrorShapeWithRetryAfter(t *testing.T) {
	s := New(Config{})
	var rec *httptest.ResponseRecorder
	for range globalRatePerMinute + 1 {
		rec = httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.RemoteAddr = "198.51.100.9:4000"
		s.ServeHTTP(rec, r)
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d after %d requests in a burst, want 429", rec.Code, globalRatePerMinute+1)
	}
	if got := decode[Error](t, rec); got.Error != "rate_limited" {
		t.Errorf("error code = %q", got.Error)
	}
	if secs, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || secs < 1 {
		t.Errorf("Retry-After = %q, want whole seconds of at least 1", rec.Header().Get("Retry-After"))
	}

	// Another client is unaffected.
	rec = httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	r.RemoteAddr = "198.51.100.10:4000"
	s.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Errorf("a second client got %d, want 200", rec.Code)
	}
}

func TestServerLimitsByTheForwardedClientBehindATrustedProxy(t *testing.T) {
	// Without this, every user behind the firm's proxy would share one bucket (spec §31).
	s := New(Config{TrustedProxies: func() []netip.Prefix { return prefixes(t, "10.0.0.0/8") }})
	send := func(client string) int {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.RemoteAddr = "10.0.0.1:4000"
		r.Header.Set("X-Forwarded-For", client)
		s.ServeHTTP(rec, r)
		return rec.Code
	}
	for range globalRatePerMinute {
		send("198.51.100.9")
	}
	if got := send("198.51.100.9"); got != http.StatusTooManyRequests {
		t.Errorf("the busy client got %d, want 429", got)
	}
	if got := send("198.51.100.10"); got != http.StatusOK {
		t.Errorf("another client behind the same proxy got %d, want 200", got)
	}
}

func TestAccessLogRecordsTheClientIP(t *testing.T) {
	logs := captureLogs(t)
	r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	r.RemoteAddr = "198.51.100.9:4000"
	New(Config{}).ServeHTTP(httptest.NewRecorder(), r)
	lines := logs()
	if len(lines) != 1 || lines[0]["client_ip"] != "198.51.100.9" {
		t.Errorf("want one access log line with client_ip 198.51.100.9, got %v", lines)
	}
}

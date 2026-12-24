package api

import (
	"context"
	"math"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/scim"
)

// globalRatePerMinute is the per-client limit on the main origin (spec §31).
const globalRatePerMinute = 300

// clientIP works out who is calling (spec §31). X-Forwarded-For is believed
// only when the direct peer is a trusted proxy, and then the right-most
// address that is not itself a trusted proxy is the client: everything to its
// left was supplied by the client and could be forged. In every other case,
// including a header it cannot parse, the answer is the peer.
func clientIP(r *http.Request, trusted []netip.Prefix) netip.Addr {
	peer := netip.Addr{}
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		peer = ap.Addr().Unmap()
	}
	if !isTrusted(peer, trusted) {
		return peer
	}
	entries := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(entries) - 1; i >= 0; i-- {
		entry := strings.TrimSpace(entries[i])
		if entry == "" {
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			return peer
		}
		addr = addr.Unmap()
		if !isTrusted(addr, trusted) {
			return addr
		}
	}
	return peer
}

func isTrusted(addr netip.Addr, trusted []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	for _, p := range trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

type clientIPKey struct{}

// ClientIP returns the calling client's address for the request ctx belongs
// to. It feeds rate limits, audit, alerts and login checks (spec §31). The
// zero Addr means the address is unknown.
func ClientIP(ctx context.Context) netip.Addr {
	addr, _ := ctx.Value(clientIPKey{}).(netip.Addr)
	return addr
}

// withClientIP resolves the client address once per request.
func (s *Server) withClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var trusted []netip.Prefix
		if s.trustedProxies != nil {
			trusted = s.trustedProxies()
		}
		ctx := context.WithValue(r.Context(), clientIPKey{}, clientIP(r, trusted))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withRateLimit refuses a client that exceeds the global limit with 429 and a
// Retry-After header. What a provider pushes over SCIM has a limit of its own.
func (s *Server) withRateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limiter := s.limiter
		if s.scim != nil && strings.HasPrefix(r.URL.Path, scim.Prefix+"/") {
			limiter = s.scimLimiter
		}
		ok, retry := limiter.allow(ClientIP(r.Context()))
		if !ok {
			retryAfter(w, retry)
			WriteError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Wait a moment and try again.", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rateLimiter is a token bucket per client: a burst of up to the
// per-minute limit, refilled evenly. It lives in memory, so each server
// counts on its own, up to its share of the limit (spec §15.3).
type rateLimiter struct {
	perMinute float64
	servers   func() int // how many share the limit; nil is this one alone
	now       func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(perMinute int) *rateLimiter {
	return &rateLimiter{perMinute: float64(perMinute), now: time.Now, buckets: make(map[string]*bucket)}
}

// allow spends one token for addr. When refused, it also returns how long
// until the next token.
func (l *rateLimiter) allow(addr netip.Addr) (bool, time.Duration) {
	key, perMinute, now := limiterKey(addr).String(), l.perMinute, l.now()
	if l.servers != nil {
		perMinute /= float64(max(1, l.servers()))
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: perMinute, last: now}
		l.buckets[key] = b
	}
	perSecond := perMinute / 60
	b.tokens = math.Min(perMinute, b.tokens+now.Sub(b.last).Seconds()*perSecond)
	b.last = now
	if b.tokens < 1 {
		return false, time.Duration((1 - b.tokens) / perSecond * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

// sweep drops clients idle long enough to have a full bucket again, at most
// once a minute, so memory follows the number of active clients.
func (l *rateLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for key, b := range l.buckets {
		if now.Sub(b.last) >= time.Minute {
			delete(l.buckets, key)
		}
	}
}

// limiterKey groups an IPv6 address by its /64, which is what one customer is
// normally given; otherwise a client could rotate addresses past the limit.
func limiterKey(addr netip.Addr) netip.Addr {
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.Addr()
		}
	}
	return addr
}

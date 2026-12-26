package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/projects"
)

// maxBodyBytes is the default request body limit (spec §31: 1 MB JSON). Routes
// that stream more, such as download staging, set their own explicit limit.
const maxBodyBytes = 1 << 20

// contentSecurityPolicy allows only same-origin resources and no inline or
// evaluated script (spec §31). Workspaces and hosted sites are other origins
// and open in their own tabs, so nothing here needs to frame or load them.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; " +
	"base-uri 'self'; form-action 'self'; object-src 'none'"

// chain wraps next in the standard middleware, outermost first: the request ID
// and client address exist before anything logs, the access log sees the final
// status, recovery sits inside it so a panic is logged as the 500 it becomes,
// and the rate limit sits inside the security headers so a 429 carries them.
func (s *Server) chain(next http.Handler) http.Handler {
	return withRequestID(s.withClientIP(withAccessLog(withRecovery(
		s.withSecurityHeaders(s.withRateLimit(withBodyLimit(withSource(s.withAddress(next)))))))))
}

// Internal wraps another listener's handler (the internal listener, spec
// §12.3) in the same chain as the main API, limited to perMinute requests per
// address. Igloos call it directly, so no proxy is trusted.
func Internal(next http.Handler, perMinute int) http.Handler {
	s := &Server{limiter: newRateLimiter(perMinute)}
	return s.chain(next)
}

// Edge wraps a handler that serves its own origin (the workspace host, spec
// §20) in the outer part of the chain: request ID, client address, access
// log, recovery and a perMinute rate limit per address. It sets no security
// headers or body limit, because the proxied app brings its own.
func Edge(next http.Handler, perMinute int, trusted func() []netip.Prefix) http.Handler {
	s := &Server{limiter: newRateLimiter(perMinute), trustedProxies: trusted}
	return withRequestID(s.withClientIP(withAccessLog(withRecovery(s.withRateLimit(next)))))
}

// withSource tags the request's audit events with source=editor when the
// page sending it was opened from an editor's deep link (spec §12.20). Any
// other value is ignored, so a caller cannot write free text into the audit.
func withSource(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Iglu-Source") == "editor" {
			r = r.WithContext(audit.WithSource(r.Context(), "editor"))
		}
		next.ServeHTTP(w, r)
	})
}

// withRequestID gives every request a fresh random ID, in the context and in
// the X-Request-ID response header. A client-supplied ID is never used: it
// would let a caller write arbitrary text into every log line.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := make([]byte, 16)
		_, _ = rand.Read(raw) // never fails (crypto/rand)
		id := hex.EncodeToString(raw)
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), logKey{}, &logFields{requestID: id})))
	})
}

// statusWriter remembers the status code for the access log.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer (flush, hijack).
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// withAccessLog logs one line per request. It records the path but never the
// query string, which carries OAuth codes and tickets (spec §31).
func withAccessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			slog.InfoContext(r.Context(), "request", "event", "http.request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration_ms", time.Since(start).Milliseconds(),
				"client_ip", ClientIP(r.Context()).String(),
			)
		}()
		next.ServeHTTP(sw, r)
	})
}

// withRecovery turns a handler panic into a generic 500, so one bad request
// never takes the server down (spec §33). The panic value and stack go to the
// log only.
func withRecovery(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			if p == http.ErrAbortHandler { //nolint:errorlint // sentinel identity, as net/http compares it
				panic(p) // a deliberate connection drop; net/http handles it
			}
			slog.ErrorContext(r.Context(), "handler panicked", "event", "http.panic", "panic", p, "stack", string(debug.Stack()))
			WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		}()
		next.ServeHTTP(w, r)
	})
}

// withSecurityHeaders sets the main origin's security headers on every
// response (spec §31).
func (s *Server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		csp := contentSecurityPolicy
		if hosts := s.videoHosts(); len(hosts) > 0 {
			// Tutorial videos (spec §29.3); the setting holds domain names only.
			csp += "; media-src 'self' https://" + strings.Join(hosts, " https://") + ";"
		}
		h.Set("Content-Security-Policy", csp)
		// A browser keeps HSTS for every port of a host, and a home may have one
		// without HTTPS.
		if s.home == nil && s.firstStart == nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY") // for browsers that predate frame-ancestors
		next.ServeHTTP(w, r)
	})
}

// largeBodies are the routes that take an upload larger than maxBodyBytes,
// with their own limit.
var largeBodies = map[string]int64{"POST /api/admin/import/validate": maxBundleBytes,
	"POST /api/admin/repo-templates/archives": projects.ArchiveMaxBytes, "POST /api/admin/tutorial-images": learning.MaxImageBytes + 1, "POST /api/first-start/restore": maxBackupBytes}

// maxBackupBytes is more than the database of a home, or of most companies,
// takes in a backup. It is read as it comes, and kept nowhere.
const maxBackupBytes = 64 << 30

// withBodyLimit caps request bodies at maxBodyBytes, or a route's own limit
// in largeBodies. Reading past the limit fails with *http.MaxBytesError and
// closes the connection.
func withBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, ok := largeBodies[r.Method+" "+r.URL.Path]
		if !ok {
			limit = maxBodyBytes
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		next.ServeHTTP(w, r)
	})
}

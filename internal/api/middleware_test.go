package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// captureLogs routes slog through the request-ID-aware handler into a buffer
// for the length of one test and returns the decoded JSON lines.
func captureLogs(t *testing.T) func() []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(NewLogger(&buf))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() []map[string]any {
		var lines []map[string]any
		for line := range strings.Lines(buf.String()) {
			var m map[string]any
			if err := json.Unmarshal([]byte(line), &m); err != nil {
				t.Fatalf("log line is not JSON: %q", line)
			}
			lines = append(lines, m)
		}
		return lines
	}
}

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestRequestIDIsGeneratedReturnedAndInContext(t *testing.T) {
	var seen string
	h := withRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = RequestID(r.Context())
	}))

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	first := rec.Header().Get("X-Request-ID")
	if !hex32.MatchString(first) {
		t.Fatalf("X-Request-ID = %q, want 32 hex characters", first)
	}
	if seen != first {
		t.Errorf("context ID = %q, header = %q", seen, first)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Header().Get("X-Request-ID") == first {
		t.Error("two requests share a request ID")
	}
}

func TestRequestIDIgnoresAClientSuppliedValue(t *testing.T) {
	// The ID is written to every log line; a client must not choose it.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-Request-ID", "forged\nlevel=ERROR")
	rec := httptest.NewRecorder()
	withRequestID(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Request-ID"); !hex32.MatchString(got) {
		t.Errorf("X-Request-ID = %q, want a generated value", got)
	}
}

func TestRequestIDOutsideARequestIsEmpty(t *testing.T) {
	if got := RequestID(context.Background()); got != "" {
		t.Errorf("RequestID(background) = %q, want empty", got)
	}
}

func TestLogsCarryTheRequestID(t *testing.T) {
	logs := captureLogs(t)
	rec := httptest.NewRecorder()
	withRequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		slog.InfoContext(r.Context(), "inside handler")
		slog.With("k", "v").InfoContext(r.Context(), "derived logger")
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	id := rec.Header().Get("X-Request-ID")
	lines := logs()
	if len(lines) != 2 {
		t.Fatalf("got %d log lines, want 2", len(lines))
	}
	for _, line := range lines {
		if line["request_id"] != id {
			t.Errorf("log %q has request_id %v, want %q", line["msg"], line["request_id"], id)
		}
	}
}

func TestAccessLogRecordsOneLineWithoutTheQueryString(t *testing.T) {
	logs := captureLogs(t)
	h := withRequestID(withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})))
	// Query strings carry OAuth codes and tickets (spec §31: secrets are never logged).
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/auth/callback/github?code=s3cret&state=abc", nil))

	lines := logs()
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1", len(lines))
	}
	line := lines[0]
	if line["method"] != "POST" || line["path"] != "/auth/callback/github" || line["status"] != float64(http.StatusTeapot) {
		t.Errorf("access log = %v", line)
	}
	if _, ok := line["duration_ms"]; !ok {
		t.Error("access log has no duration_ms")
	}
	if line["request_id"] == nil {
		t.Error("access log has no request_id")
	}
	if raw, _ := json.Marshal(line); strings.Contains(string(raw), "s3cret") {
		t.Errorf("access log leaks the query string: %s", raw)
	}
}

func TestAccessLogDefaultsTo200WhenTheHandlerOnlyWrites(t *testing.T) {
	logs := captureLogs(t)
	withAccessLog(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if got := logs()[0]["status"]; got != float64(http.StatusOK) {
		t.Errorf("status = %v, want 200", got)
	}
}

func TestRecoveryTurnsAPanicIntoAGeneric500(t *testing.T) {
	logs := captureLogs(t)
	rec := httptest.NewRecorder()
	withRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("db password is hunter2")
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if got := decode[Error](t, rec); got.Error != "internal" {
		t.Errorf("error code = %q, want internal", got.Error)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("response leaks the panic value: %s", rec.Body.String())
	}
	lines := logs()
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || lines[0]["stack"] == nil {
		t.Errorf("want one ERROR log with a stack, got %v", lines)
	}
}

func TestRecoveryLetsAbortHandlerThrough(t *testing.T) {
	// http.ErrAbortHandler is how a handler deliberately drops a connection.
	defer func() {
		if p := recover(); p != http.ErrAbortHandler { //nolint:errorlint // sentinel identity, as net/http compares it
			t.Errorf("recovered %v, want http.ErrAbortHandler", p)
		}
	}()
	withRecovery(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	t.Error("the abort panic was swallowed")
}

func TestBodyLimitRejectsMoreThanOneMegabyte(t *testing.T) {
	var readErr error
	h := withBodyLimit(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, readErr = io.ReadAll(r.Body)
	}))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(make([]byte, maxBodyBytes))))
	if readErr != nil {
		t.Errorf("a body of exactly the limit failed: %v", readErr)
	}

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(make([]byte, maxBodyBytes+1))))
	var tooBig *http.MaxBytesError
	if !errors.As(readErr, &tooBig) {
		t.Errorf("a body over the limit gave %v, want *http.MaxBytesError", readErr)
	}
}

func TestEveryResponseCarriesTheSecurityHeaders(t *testing.T) {
	// Through the whole server, on a success and on an error (spec §31).
	for _, path := range []string{"/healthz", "/no-such-route"} {
		rec := do(t, New(Config{}), http.MethodGet, path)
		want := map[string]string{
			"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
			"Referrer-Policy":           "same-origin",
			"X-Content-Type-Options":    "nosniff",
			"X-Frame-Options":           "DENY",
		}
		for name, value := range want {
			if got := rec.Header().Get(name); got != value {
				t.Errorf("%s: %s = %q, want %q", path, name, got, value)
			}
		}
		csp := rec.Header().Get("Content-Security-Policy")
		for _, directive := range []string{"default-src 'self'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'", "base-uri 'self'"} {
			if !strings.Contains(csp, directive) {
				t.Errorf("%s: CSP %q lacks %q", path, csp, directive)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: CSP allows inline or eval: %q", path, csp)
		}
		if rec.Header().Get("Permissions-Policy") == "" {
			t.Errorf("%s: no Permissions-Policy", path)
		}
		if !hex32.MatchString(rec.Header().Get("X-Request-ID")) {
			t.Errorf("%s: no X-Request-ID", path)
		}
	}
}

func TestServerLogsEachRequestOnce(t *testing.T) {
	// The chain is in place on the real server: a request is logged once.
	logs := captureLogs(t)
	do(t, New(Config{}), http.MethodGet, "/healthz")
	lines := logs()
	if len(lines) != 1 || lines[0]["msg"] != "request" || lines[0]["path"] != "/healthz" {
		t.Errorf("want one access log line for /healthz, got %v", lines)
	}
}

// The workspace host (spec §20) answers on its own origin, so it gets the
// edge of the chain only: no CSP, which would break code-server's pages.
func TestEdgeGivesARequestIDLogLineAndRateLimitWithoutTheAPIHeaders(t *testing.T) {
	logs := captureLogs(t)
	h := Edge(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if RequestID(r.Context()) == "" {
			t.Error("no request ID in the context")
		}
		w.WriteHeader(http.StatusNoContent)
	}), 2, nil)
	codes := []int{}
	for range 3 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		codes = append(codes, rec.Code)
		if rec.Header().Get("Content-Security-Policy") != "" {
			t.Error("the edge set the API's CSP")
		}
	}
	if codes[0] != http.StatusNoContent || codes[2] != http.StatusTooManyRequests {
		t.Errorf("codes = %v, want 204 first and 429 last", codes)
	}
	if n := len(logs()); n != 3 {
		t.Errorf("want 3 access log lines, got %d", n)
	}
}

func TestOnlyTheEditorSourceTagsAudit(t *testing.T) {
	for header, want := range map[string]bool{"editor": true, "": false, "anything else": false} {
		got := false
		h := withSource(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = audit.SourceOf(r.Context()) == "editor"
		}))
		req := httptest.NewRequest(http.MethodPost, "/api/igloos/x/finish", nil)
		req.Header.Set("Iglu-Source", header)
		h.ServeHTTP(httptest.NewRecorder(), req)
		if got != want {
			t.Errorf("Iglu-Source %q tagged %v", header, got)
		}
	}
}

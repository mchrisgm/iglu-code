package api

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/clitoken"
)

const secureOrigin = "https://192.168.1.20:8080"

// overTLS is the change that makes a request one over Iglu's own HTTPS.
func overTLS(r *http.Request) {
	r.TLS = &tls.ConnectionState{}
	if r.Header.Get("Origin") != "" {
		r.Header.Set("Origin", secureOrigin)
	}
}

func TestTheOwnerSetsUpHTTPS(t *testing.T) {
	s, pool := homeServer(t)
	device, other := enter(t, s), enter(t, s)
	state := func(change func(*http.Request), c *http.Cookie) GetHomeHttps200JSONResponse {
		t.Helper()
		return decode[GetHomeHttps200JSONResponse](t, nearby(s, http.MethodGet, "/api/home/https", "", change, c))
	}
	if got := state(nil, device); got.Certificate != nil || got.Covered || got.Only || got.Over != HomeHttpsOverNone || got.Address != secureOrigin {
		t.Errorf("before = %+v", got)
	}
	if rec := nearby(s, http.MethodGet, "/iglu.crt", "", nil); rec.Code != http.StatusNotFound {
		t.Errorf("the certificate before there is one = %d, want 404", rec.Code)
	}
	if rec := nearby(s, http.MethodPost, "/api/home/https", "", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("a stranger makes a certificate = %d, want 401", rec.Code)
	}

	rec := nearby(s, http.MethodPost, "/api/home/https", "", nil, device)
	if got := decode[MakeHomeHttps200JSONResponse](t, rec); got.Certificate == nil || !strings.HasPrefix(*got.Certificate, "Iglu at home ") || !got.Covered {
		t.Fatalf("a certificate = %d %+v", rec.Code, got)
	}
	// A device gets it before it can sign in, over plain HTTP.
	file := nearby(s, http.MethodGet, "/iglu.crt", "", nil)
	block, _ := pem.Decode(file.Body.Bytes())
	if block == nil || file.Header().Get("Content-Type") != "application/x-x509-ca-cert" || !strings.Contains(file.Header().Get("Content-Disposition"), `filename="iglu.crt"`) {
		t.Fatalf("the certificate is served as %v:\n%s", file.Header(), file.Body)
	}
	if ca, err := x509.ParseCertificate(block.Bytes); err != nil || !ca.IsCA {
		t.Errorf("the certificate is no authority's: %v", err)
	}

	// Nobody locks themselves out: only who came over HTTPS can end plain HTTP.
	if rec := nearby(s, http.MethodPut, "/api/home/https", `{"only":true}`, nil, device); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "not_https") {
		t.Errorf("HTTPS only, asked for over plain HTTP = %d %s, want 409", rec.Code, rec.Body)
	}
	proxied := func(r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", secureOrigin)
	}
	entered := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, proxied)
	if rec := nearby(s, http.MethodPut, "/api/home/https", `{"only":true}`, proxied, cookie(entered, "__Host-iglu")); rec.Code != http.StatusConflict {
		t.Errorf("HTTPS only, asked for through a proxy = %d, want 409", rec.Code)
	}
	if got := state(proxied, cookie(entered, "__Host-iglu")); got.Over != HomeHttpsOverProxy {
		t.Errorf("through a proxy = %+v", got)
	}

	entered = nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, overTLS)
	secure := cookie(entered, "__Host-iglu")
	if secure == nil || !secure.Secure {
		t.Fatalf("over HTTPS the passcode = %d and the cookie %+v", entered.Code, secure)
	}
	if got := state(overTLS, secure); got.Over != HomeHttpsOverIglu || got.Only {
		t.Errorf("over HTTPS = %+v", got)
	}
	s.cliTokens = clitoken.New(pool)
	if rec := nearby(s, http.MethodPost, "/api/me/assistant-keys", `{"name":"laptop","days":365,"rights":["mcp"]}`, nil, device); rec.Code != http.StatusCreated {
		t.Fatalf("an assistant's key = %d %s", rec.Code, rec.Body)
	}
	if rec := nearby(s, http.MethodPut, "/api/home/https", `{"only":true}`, overTLS, secure); rec.Code != http.StatusOK || !decode[SetHomeHttps200JSONResponse](t, rec).Only {
		t.Fatalf("HTTPS only = %d %s", rec.Code, rec.Body)
	}

	for _, path := range []string{"/api/me", "/auth/providers", "/api/home/https", "/mcp", "/metrics"} {
		if rec := nearby(s, http.MethodGet, path, "", nil, other); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "https_only") ||
			!strings.Contains(rec.Body.String(), secureOrigin) {
			t.Errorf("GET %s over plain HTTP = %d %s, want https_only and the address", path, rec.Code, rec.Body)
		}
	}
	if rec := nearby(s, http.MethodPost, "/auth/passcode", `{"passcode":"246810"}`, nil); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "https_only") {
		t.Errorf("the passcode over plain HTTP = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/healthz", "/iglu.crt"} {
		if rec := nearby(s, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s over plain HTTP = %d, want 200", path, rec.Code)
		}
	}
	// What crossed the network in the clear is worth nothing any more.
	copied := *other //nolint:gosec // G124: what a browser would send
	copied.Name = "__Host-iglu"
	if rec := nearby(s, http.MethodGet, "/api/me", "", overTLS, &copied); rec.Code != http.StatusUnauthorized {
		t.Errorf("a session from before over HTTPS = %d, want 401", rec.Code)
	}
	var keys int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM cli_tokens WHERE revoked_at IS NULL`).Scan(&keys); err != nil || keys != 0 {
		t.Errorf("%d keys from before still work, %v", keys, err)
	}
	if rec := nearby(s, http.MethodGet, "/api/me", "", overTLS, secure); rec.Code != http.StatusOK {
		t.Errorf("this device = %d, want 200", rec.Code)
	}

	if rec := nearby(s, http.MethodPut, "/api/home/https", `{"only":false}`, overTLS, secure); rec.Code != http.StatusOK {
		t.Fatalf("plain HTTP again = %d", rec.Code)
	}
	if rec := nearby(s, http.MethodGet, "/auth/providers", "", nil); rec.Code != http.StatusOK {
		t.Errorf("plain HTTP once allowed = %d, want 200", rec.Code)
	}
	var kept int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'home.https'`).Scan(&kept); err != nil || kept != 3 {
		t.Errorf("%d audit events, %v, want 3", kept, err)
	}
}

// Without HTTPS on every port and name of a host, HSTS would close them.
func TestAHomeAsksNoBrowserForHTTPSForever(t *testing.T) {
	s, _ := homeServer(t)
	if got := nearby(s, http.MethodGet, "/healthz", "", overTLS).Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("HSTS at home = %q", got)
	}
}

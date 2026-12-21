package datasources

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fake listens on loopback and answers each connection with reply once it
// has read want bytes (none: it answers at once, as MySQL greets first).
func fake(t *testing.T, want int, reply []byte) Target {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.ReadFull(c, make([]byte, want))
			_, _ = c.Write(reply)
			_ = c.Close()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	return Target{Host: "127.0.0.1", Port: port}
}

var loopback = Prober{Allowed: func(a netip.Addr, _ bool) bool { return a.IsLoopback() }, Timeout: 2 * time.Second}

func TestEachTypeAnswersItsOwnHandshake(t *testing.T) {
	smbAnswer := append([]byte{0, 0, 0, 64}, []byte("\xfeSMB")...)
	for _, c := range []struct {
		typ    string
		target Target
		ok     bool
		detail string
	}{
		{"postgres", fake(t, 8, []byte("S")), true, "Answered"},
		{"postgres", fake(t, 8, []byte("N")), false, "does not offer TLS"},
		{"postgres", fake(t, 8, []byte("HTTP/1.1 400")), false, "did not answer like Postgres"},
		{"mysql", fake(t, 0, []byte{0x4a, 0, 0, 0, 10, '8', '.', '4', 0}), true, "Answered"},
		{"mysql", fake(t, 0, []byte{0x17, 0, 0, 0, 0xff, 0x6a, 0x04}), false, "MySQL refused"},
		{"mssql", fake(t, 26, []byte{0x04, 0x01, 0, 0x2b, 0, 0, 1, 0}), true, "Answered"},
		{"mssql", fake(t, 26, []byte("SSH-2.0-OpenSSH")), false, "did not answer like SQL Server"},
		{"smb", fake(t, 4+64+36+4, smbAnswer), true, "Answered"},
		{"smb", fake(t, 4+64+36+4, []byte{0, 0, 0, 64, 0xff, 'S', 'M', 'B'}), false, "SMB 3"},
		{"oracle", fake(t, 0, nil), true, "Answered"},
	} {
		got := loopback.Test(context.Background(), Source{Type: c.typ, Targets: []Target{c.target}})
		if len(got) != 1 || got[0].OK != c.ok || !strings.Contains(got[0].Detail, c.detail) || got[0].Check != map[string]string{"oracle": "TCP connect"}[c.typ]+checks[c.typ] {
			t.Errorf("%s: %+v, want ok=%v with %q", c.typ, got, c.ok, c.detail)
		}
	}
}

func TestATestReachesOnlyAllowedAddresses(t *testing.T) {
	target := fake(t, 8, []byte("S"))
	p := Prober{Allowed: func(netip.Addr, bool) bool { return false }, Timeout: time.Second}
	got := p.Test(context.Background(), Source{Type: "postgres", Targets: []Target{target}})
	if got[0].OK || !strings.Contains(got[0].Detail, "outside the data networks") {
		t.Errorf("a disallowed address %+v", got)
	}
	// A name is checked on the address it resolves to, not the name.
	got = p.Test(context.Background(), Source{Type: "postgres", Targets: []Target{{Host: "localhost", Port: target.Port}}})
	if got[0].OK || !strings.Contains(got[0].Detail, "outside the data networks") {
		t.Errorf("a name resolving to a disallowed address %+v", got)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if got := loopback.Test(context.Background(), Source{Type: "postgres", Targets: []Target{{Host: "127.0.0.1", Port: port}}}); !strings.Contains(got[0].Detail, "Refused") {
		t.Errorf("nothing listening %+v", got)
	}
}

func TestS3AndHTTPSAreCheckedOverTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead && r.URL.Path == "/research" {
			w.WriteHeader(http.StatusForbidden) // exists; no credentials sent
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	p := loopback
	p.Roots = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	target := Target{Host: "127.0.0.1", Port: port}
	for _, c := range []struct {
		src    Source
		ok     bool
		detail string
	}{
		{Source{Type: "s3", Config: Config{Bucket: "research"}, Targets: []Target{target}}, true, "Answered"},
		{Source{Type: "s3", Config: Config{Bucket: "missing"}, Targets: []Target{target}}, false, "bucket does not exist"},
		{Source{Type: "http_api", Targets: []Target{target}}, true, "Answered"},
	} {
		if got := p.Test(context.Background(), c.src); got[0].OK != c.ok || !strings.Contains(got[0].Detail, c.detail) {
			t.Errorf("%s %s: %+v", c.src.Type, c.src.Config.Bucket, got)
		}
	}
	untrusted := loopback // the system CAs do not trust the test server
	if got := untrusted.Test(context.Background(), Source{Type: "http_api", Targets: []Target{target}}); got[0].OK || !strings.Contains(got[0].Detail, "TLS handshake failed") {
		t.Errorf("an untrusted certificate %+v", got)
	}
}

// The Postgres check against the real server the tests use.
func TestPostgresAnswersSSLRequest(t *testing.T) {
	u, err := url.Parse(os.Getenv("IGLU_TEST_DATABASE_URL"))
	if err != nil || u.Host == "" {
		t.Skip("IGLU_TEST_DATABASE_URL is not set")
	}
	port, _ := strconv.Atoi(cmpText(u.Port(), "5432"))
	got := loopback.Test(context.Background(), Source{Type: "postgres", Targets: []Target{{Host: u.Hostname(), Port: port}}})
	// The development Postgres has no TLS, so it answers N: still Postgres.
	if !got[0].OK && !strings.Contains(got[0].Detail, "does not offer TLS") {
		t.Errorf("a real Postgres %+v", got)
	}
}

func cmpText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func TestSignInUsesTheServiceCredential(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/research":
			if strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIA1/") && r.Header.Get("X-Amz-Security-Token") == "" {
				return
			}
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/v1":
			if r.Header.Get("Authorization") == "Bearer tok" || r.Header.Get("X-Api-Key") == "tok" {
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	p := loopback
	p.Roots = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	target := []Target{{Host: "127.0.0.1", Port: port}}
	bucket := Source{Type: "s3", Config: Config{Endpoint: srv.URL, Bucket: "research", Region: "eu-west-2"}, Targets: target}
	api := Source{Type: "http_api", Config: Config{BaseURLs: []string{srv.URL + "/v1"}, AuthStyle: "bearer"}, Targets: target}
	keyed := api
	keyed.Config.AuthStyle, keyed.Config.Header = "header", "X-Api-Key"
	for _, c := range []struct {
		what   string
		src    Source
		cred   Issue
		ok     bool
		detail string
	}{
		{"s3 signed", bucket, Issue{AccessKeyID: "AKIA1", SecretKey: "s"}, true, "Signed in"},
		{"s3 wrong key", bucket, Issue{AccessKeyID: "AKIA2", SecretKey: "s"}, false, "refused"},
		{"api bearer", api, Issue{Token: "tok"}, true, "Signed in"},
		{"api header", keyed, Issue{Token: "tok"}, true, "Signed in"},
		{"api wrong token", api, Issue{Token: "nope"}, false, "refused"},
	} {
		if got := p.SignIn(context.Background(), c.src, c.cred); got.OK != c.ok || got.Skipped || !strings.Contains(got.Detail, c.detail) {
			t.Errorf("%s: %+v", c.what, got)
		}
	}
	if got := p.SignIn(context.Background(), Source{Type: "mssql", Targets: target}, Issue{Password: "x"}); !got.Skipped || got.OK {
		t.Errorf("a type Iglu cannot sign in to from the server: %+v", got)
	}
	if got := loopback.SignIn(context.Background(), api, Issue{Token: "tok"}); got.OK || !strings.Contains(got.Detail, "TLS") {
		t.Errorf("an untrusted certificate: %+v", got)
	}
	blocked := Prober{Allowed: func(netip.Addr, bool) bool { return false }, Timeout: time.Second}
	if got := blocked.SignIn(context.Background(), api, Issue{Token: "tok"}); got.OK {
		t.Errorf("an address outside the data networks: %+v", got)
	}
}

// Signing in to the real Postgres the tests use, which has no TLS.
func TestSignInToPostgres(t *testing.T) {
	u, err := url.Parse(os.Getenv("IGLU_TEST_DATABASE_URL"))
	if err != nil || u.Host == "" {
		t.Skip("IGLU_TEST_DATABASE_URL is not set")
	}
	port, _ := strconv.Atoi(cmpText(u.Port(), "5432"))
	pw, _ := u.User.Password()
	src := Source{Type: "postgres", Config: Config{Host: u.Hostname(), Port: port, Database: strings.TrimPrefix(u.Path, "/"), SSLMode: "disable"},
		Targets: []Target{{Host: u.Hostname(), Port: port}}}
	if got := loopback.SignIn(context.Background(), src, Issue{Username: u.User.Username(), Password: pw}); !got.OK {
		t.Errorf("the right password: %+v", got)
	}
	if got := loopback.SignIn(context.Background(), src, Issue{Username: u.User.Username(), Password: "wrong' x"}); got.OK || !strings.Contains(got.Detail, "refused") {
		t.Errorf("a wrong password: %+v", got)
	}
}

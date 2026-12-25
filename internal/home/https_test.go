package home

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// device is a browser that trusts the certificate of a home.
func device(t *testing.T, s *Service) *x509.CertPool {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(s.HTTPS().Certificate()) {
		t.Fatal("there is no certificate to install")
	}
	return roots
}

func cover(t *testing.T, s *Service, host string) {
	t.Helper()
	if err := s.Cover(t.Context(), host); err != nil {
		t.Fatal(err)
	}
	if err := s.LoadHTTPS(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// reach connects to a home as a device does that has the address in its bar.
func reach(t *testing.T, s *Service, roots *x509.CertPool, host string) error {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = tls.Server(c, s.TLS()).HandshakeContext(t.Context())
			_ = c.Close()
		}
	}()
	c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: roots, ServerName: host, MinVersion: tls.VersionTLS12})
	if err == nil {
		_ = c.Close()
	}
	return err
}

func TestAHomeVouchesForItselfAndNobodyElse(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	if err := f.LoadHTTPS(t.Context()); err != nil {
		t.Fatal(err)
	}
	if now := f.HTTPS(); now.Certificate() != nil || now.Covers("nas") {
		t.Fatal("a home has a certificate before anybody asked for one")
	}
	if err := reach(t, f.Service, nil, "nas"); err == nil {
		t.Error("a home without a certificate speaks HTTPS")
	}

	if err := f.Cover(t.Context(), ""); err == nil {
		t.Error("a request without a host made an authority for every name")
	}

	cover(t, f.Service, "nas")
	roots := device(t, f.Service)
	for _, host := range []string{"nas", "iglu.local", "iglu.home.arpa", "127.0.0.1"} {
		if err := reach(t, f.Service, roots, host); err != nil {
			t.Errorf("a device that trusts the certificate cannot open https://%s: %v", host, err)
		}
	}
	for _, host := range []string{"bank.example", "nas.example"} {
		if err := reach(t, f.Service, roots, host); err == nil {
			t.Errorf("the certificate of a home vouches for %s", host)
		}
	}
	ca := f.HTTPS().ca.Certificate()
	if !ca.PermittedDNSDomainsCritical || !slices.Equal(ca.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}) {
		t.Errorf("the authority is not limited to servers of a home: %v, %v", ca.PermittedDNSDomainsCritical, ca.ExtKeyUsage)
	}
	if !strings.HasPrefix(ca.Subject.CommonName, "Iglu at home ") {
		t.Errorf("a device lists the certificate as %q", ca.Subject.CommonName)
	}
}

func TestAnotherAddressKeepsTheCertificateWhereItCan(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	cover(t, f.Service, "nas")
	first := string(f.HTTPS().Certificate())

	// Behind Docker, Iglu does not see the address that a device used.
	if f.HTTPS().Covers("192.168.1.10") {
		t.Error("an address that nobody used yet is covered")
	}
	cover(t, f.Service, "192.168.1.10")
	if !f.HTTPS().Covers("192.168.1.10") || !f.HTTPS().Covers("nas") || string(f.HTTPS().Certificate()) != first {
		t.Error("an address in the home network needed a new certificate, or lost the old name")
	}
	leaf, err := f.HTTPS().leaf("", nil)
	if err != nil || leaf.Leaf.VerifyHostname("192.168.1.10") != nil {
		t.Errorf("no certificate for the address: %v", err)
	}

	// One that the authority may not vouch for needs another authority.
	cover(t, f.Service, "iglu.example.net")
	if string(f.HTTPS().Certificate()) == first {
		t.Fatal("the authority vouches for a name that it is not limited to")
	}
	roots := device(t, f.Service)
	for _, host := range []string{"iglu.example.net", "nas"} {
		if err := reach(t, f.Service, roots, host); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}

func TestHTTPSAtHomeOutlivesARestart(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	cover(t, f.Service, "nas")
	if f.HTTPS().Only() {
		t.Error("plain HTTP is refused before anybody asked for that")
	}
	if err := f.OnlyHTTPS(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	again := New(f.pool, f.keys)
	if err := again.LoadHTTPS(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !again.HTTPS().Only() || !again.HTTPS().Covers("nas") {
		t.Error("a restart forgot HTTPS")
	}
	if err := reach(t, again, device(t, f.Service), "nas"); err != nil {
		t.Errorf("after a restart: %v", err)
	}
	var sealed []byte
	if err := f.pool.QueryRow(t.Context(), "SELECT https_key_enc FROM installation").Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := x509.ParseECPrivateKey(sealed); err == nil || len(sealed) == 0 {
		t.Error("the key is not sealed")
	}
}

func TestOnePortAnswersHTTPSAndPlainHTTP(t *testing.T) {
	f := newFixture(t)
	f.atHome(t, nil)
	cover(t, f.Service, "nas")
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := f.Listener(inner)
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_, _ = w.Write([]byte(map[bool]string{true: "secure ", false: "plain "}[r.TLS != nil] + string(body)))
	})}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()

	silent, err := net.Dial("tcp", inner.Addr().String()) // which browsers open ahead
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()

	browser := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: device(t, f.Service), MinVersion: tls.VersionTLS12}}}
	for scheme, want := range map[string]string{"http": "plain hello", "https": "secure hello"} {
		res, err := browser.Post(scheme+"://"+inner.Addr().String(), "text/plain", strings.NewReader("hello"))
		if err != nil {
			t.Errorf("%s: %v", scheme, err)
			continue
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if string(body) != want {
			t.Errorf("%s answers %q, want %q", scheme, body, want)
		}
	}
	if err := srv.Close(); err != nil {
		t.Error(err)
	}
	if err := <-served; !errors.Is(err, http.ErrServerClosed) {
		t.Errorf("Serve = %v", err)
	}
	if _, err := ln.Accept(); err == nil {
		t.Error("a closed listener accepts")
	}
}

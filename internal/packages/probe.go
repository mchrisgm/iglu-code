package packages

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// ProbeResult is what test connection found (§9.1).
type ProbeResult struct {
	URL       string // the index address asked for
	Reachable bool   // an HTTP answer came back
	Status    int
	Latency   time.Duration
	Error     string
	TLS       *ProbeTLS // nil over plain http, or when no TLS handshake began
}

// ProbeTLS is the registry's certificate and whether Iglu trusts it.
type ProbeTLS struct {
	Version, Cipher, Subject, Issuer string
	NotAfter                         time.Time
	Verified                         bool
	Problem                          string // why it is not trusted
}

// probeTimeout bounds one test, handshake and answer together.
const probeTimeout = 10 * time.Second

// probeIndex is the cheap address each package manager's index answers.
var probeIndex = map[string]string{
	"pip": "pip/", "npm": "-/ping", "conda": "noarch/repodata.json", "cargo": "config.json",
	"cran": "src/contrib/PACKAGES", "openvsx": "api/-/search?size=1",
}

func probeURL(r Registry) string {
	return strings.TrimRight(r.URL, "/") + "/" + probeIndex[r.Ecosystem]
}

// Probe asks a registry's index for its known address, from Iglu (the
// igloos' gateway), without credentials and without following a redirect.
// It trusts the system's CAs plus bundlePEM, as an igloo would. A host the
// registry marks trusted is asked even when its certificate is not trusted,
// as its tools are told to; any other is not.
func Probe(ctx context.Context, r Registry, bundlePEM string) ProbeResult {
	res := ProbeResult{URL: probeURL(r)}
	roots, err := x509.SystemCertPool()
	if err != nil {
		roots = x509.NewCertPool()
	}
	roots.AppendCertsFromPEM([]byte(bundlePEM))
	// A dial the transport abandons may still finish after Do returns.
	var mu sync.Mutex
	var seen *ProbeTLS
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		// The certificate is checked below instead, so the details are
		// reported even when it is not trusted.
		InsecureSkipVerify: true, //nolint:gosec // G402: verified in VerifyConnection
		VerifyConnection: func(cs tls.ConnectionState) error {
			t := describeTLS(cs, roots)
			mu.Lock()
			seen = t
			mu.Unlock()
			if !t.Verified && !r.TrustedHost {
				return errors.New("the registry's certificate is not trusted: " + t.Problem)
			}
			return nil
		},
	}
	client := &http.Client{Transport: metrics.Transport{Next: transport, System: metrics.To(metrics.Registry)}, Timeout: probeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, res.URL, nil)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("User-Agent", "Iglu test connection")
	start := time.Now()
	resp, err := client.Do(req) //nolint:gosec // G107: the registry's own address, set by a catalogue admin
	res.Latency = time.Since(start)
	mu.Lock()
	res.TLS = seen
	mu.Unlock()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	_ = resp.Body.Close() // only the status matters
	res.Reachable, res.Status = true, resp.StatusCode
	return res
}

func describeTLS(cs tls.ConnectionState, roots *x509.CertPool) *ProbeTLS {
	t := &ProbeTLS{Version: tls.VersionName(cs.Version), Cipher: tls.CipherSuiteName(cs.CipherSuite)}
	if len(cs.PeerCertificates) == 0 {
		t.Problem = "the registry sent no certificate"
		return t
	}
	leaf := cs.PeerCertificates[0]
	t.Subject, t.Issuer, t.NotAfter = leaf.Subject.String(), leaf.Issuer.String(), leaf.NotAfter
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: cs.ServerName, Roots: roots, Intermediates: inter}); err != nil {
		t.Problem = fmt.Sprint(err)
		return t
	}
	t.Verified = true
	return t
}

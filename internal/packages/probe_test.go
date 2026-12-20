package packages

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeFetchesTheEcosystemsIndexAndReportsTLS(t *testing.T) {
	var asked string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path
		if r.Header.Get("Authorization") != "" {
			t.Error("a probe sent credentials")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
	npm := Registry{Ecosystem: "npm", URL: srv.URL + "/repository/npm/"}
	ctx := context.Background()

	// Signed by a CA only the bundle knows: trusted with it.
	got := Probe(ctx, npm, ca)
	if !got.Reachable || got.Status != http.StatusOK || asked != "/repository/npm/-/ping" || got.URL != srv.URL+"/repository/npm/-/ping" {
		t.Errorf("with the bundle: %+v, asked %s", got, asked)
	}
	if got.TLS == nil || !got.TLS.Verified || got.TLS.Version != "TLS 1.3" || got.TLS.Subject == "" || got.TLS.NotAfter.IsZero() {
		t.Errorf("TLS details: %+v", got.TLS)
	}

	// Without it, the certificate is not trusted and nothing is asked.
	asked = ""
	got = Probe(ctx, npm, "")
	if got.Reachable || got.TLS == nil || got.TLS.Verified || got.TLS.Problem == "" || asked != "" || !strings.Contains(got.Error, "certificate") {
		t.Errorf("without the bundle: %+v, asked %q", got, asked)
	}
	// A trusted host goes ahead, as its tools would, and says the check failed.
	npm.TrustedHost = true
	if got = Probe(ctx, npm, ""); !got.Reachable || got.TLS.Verified || asked != "/repository/npm/-/ping" {
		t.Errorf("a trusted host: %+v", got)
	}
}

func TestProbeDoesNotFollowRedirectsAndReportsFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()
	pip := Registry{Ecosystem: "pip", URL: srv.URL + "/simple/", TrustedHost: true}
	if got := Probe(context.Background(), pip, ""); !got.Reachable || got.Status != http.StatusFound || got.URL != srv.URL+"/simple/pip/" || got.TLS != nil {
		t.Errorf("a redirect: %+v", got)
	}
	srv.Close()
	if got := Probe(context.Background(), pip, ""); got.Reachable || got.Error == "" {
		t.Errorf("nothing listening: %+v", got)
	}
}

func TestProbePathsPerEcosystem(t *testing.T) {
	for eco, want := range map[string]string{
		"pip": "https://r.example/simple/pip/", "npm": "https://r.example/simple/-/ping", "cargo": "https://r.example/simple/config.json",
		"cran": "https://r.example/simple/src/contrib/PACKAGES", "conda": "https://r.example/simple/noarch/repodata.json",
		"maven": "https://r.example/simple/", "openvsx": "https://r.example/simple/api/-/search?size=1",
	} {
		if got := probeURL(Registry{Ecosystem: eco, URL: "https://r.example/simple"}); got != want {
			t.Errorf("%s: %s, want %s", eco, got, want)
		}
	}
}

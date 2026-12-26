package proxmox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// authority makes a certificate authority, as a Proxmox installation does.
func authority(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Proxmox Virtual Environment"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	return sign(t, c, c, key, key), key
}

func sign(t *testing.T, c, by *x509.Certificate, key, byKey *ecdsa.PrivateKey) *x509.Certificate {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, c, by, &key.PublicKey, byKey)
	if err != nil {
		t.Fatal(err)
	}
	out, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func inPEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

// homeProxmox is a server with a certificate for the address ip, signed by an
// authority that no browser knows. asked gets what each request carried.
func homeProxmox(t *testing.T, ip string, asked func(*http.Request)) (string, *x509.Certificate) {
	t.Helper()
	ca, caKey := authority(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := sign(t, &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "pve.lan"}, DNSNames: []string{"pve", "pve.lan"}, IPAddresses: []net.IP{net.ParseIP(ip)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, ca, key, caKey)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked != nil {
			asked(r)
		}
		var data any
		switch path := r.URL.Path; {
		case r.Header.Get("Authorization") != "PVEAPIToken=iglu@pve!iglu=s3cret":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case path == "/api2/json/version":
			data = map[string]string{"version": "9.3.1", "release": "9.3"}
		case path == "/api2/json/nodes/pve/certificates/info":
			data = []map[string]string{{"filename": "pve-root-ca.pem", "pem": inPEM(ca)}, {"filename": "pve-ssl.pem", "pem": inPEM(leaf)}}
		case path == "/api2/json/cluster/resources" && r.URL.Query().Get("type") == "node":
			data = []Resource{{Type: "node", Node: "pve", Status: "online"}}
		case path == "/api2/json/cluster/resources":
			data = []Resource{{Type: "storage", Node: "pve", Storage: "local", PluginType: "dir", Status: "available", Disk: 1 << 30, MaxDisk: 4 << 30},
				{Type: "storage", Node: "pve", Storage: "tank", PluginType: "zfspool", Status: "available", Disk: 1 << 30, MaxDisk: 9 << 30},
				{Type: "storage", Node: "pve2", Storage: "tank", PluginType: "zfspool", Status: "available", Disk: 5 << 30, MaxDisk: 9 << 30}}
		default:
			t.Errorf("asked for %s", r.URL)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.Raw}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	srv.Config.ErrorLog = nil
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, ca
}

func TestALookAtANewServerAsksForItsCertificateToBeTrustedFirst(t *testing.T) {
	asked := 0
	url, ca := homeProxmox(t, "127.0.0.1", func(*http.Request) { asked++ })
	cfg := Config{URL: url, TokenID: "iglu@pve!iglu", Secret: "s3cret", VerifyTLS: true} //nolint:gosec // a test token

	_, err := Look(t.Context(), cfg, "")
	var unknown *UntrustedError
	if !errors.As(err, &unknown) {
		t.Fatalf("a certificate nobody knows: %v", err)
	}
	if len(unknown.Fingerprint) != 95 || !slices.Contains(unknown.Names, "pve.lan") || !slices.Contains(unknown.Names, "127.0.0.1") || unknown.Issuer != "Proxmox Virtual Environment" || unknown.Expires.IsZero() {
		t.Errorf("what is shown of it: %+v", unknown)
	}
	if _, err := Look(t.Context(), cfg, "AA"+unknown.Fingerprint[2:]); !errors.As(err, &unknown) {
		t.Errorf("another fingerprint was trusted: %v", err)
	}
	if asked != 0 {
		t.Errorf("the token went to a server that is not trusted, %d times", asked)
	}

	found, err := Look(t.Context(), cfg, unknown.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	// The authority outlives the certificate, which Proxmox renews by itself.
	if found.CA != inPEM(ca) {
		t.Errorf("trusted from now on: %q", found.CA)
	}
	if found.Version != "9.3.1" || !slices.Equal(found.Nodes, []string{"pve"}) {
		t.Errorf("found %+v", found)
	}
	if want := []Storage{{Name: "tank", Kind: "zfspool", Fits: true, Free: 4 << 30, Size: 9 << 30}, {Name: "local", Kind: "dir", Free: 3 << 30, Size: 4 << 30}}; !slices.Equal(found.Storages, want) {
		t.Errorf("storages = %+v, want %+v", found.Storages, want)
	}

	// With what it returned, the client that Iglu runs on needs no question.
	cfg.CA = found.CA
	if again, err := Look(t.Context(), cfg, ""); err != nil || again.CA != found.CA {
		t.Errorf("a second look: %+v, %v", again, err)
	}
	client, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckStorage(t.Context(), client, "tank"); err != nil {
		t.Error(err)
	}
}

func TestALookSaysWhatIsWrong(t *testing.T) {
	url, _ := homeProxmox(t, "127.0.0.1", nil)
	cfg := Config{URL: url, TokenID: "iglu@pve!iglu", Secret: "wrong", VerifyTLS: true} //nolint:gosec // a test token
	_, err := Look(t.Context(), cfg, "")
	var unknown *UntrustedError
	if !errors.As(err, &unknown) {
		t.Fatal(err)
	}
	var pe *Error
	if _, err := Look(t.Context(), cfg, unknown.Fingerprint); !errors.As(err, &pe) || pe.Kind != Denied {
		t.Errorf("a wrong secret: %v", err)
	}
	// Nobody can trust a certificate for another address: it says which it is for.
	url, _ = homeProxmox(t, "192.168.1.10", nil)
	cfg.URL = url
	var other *OtherNameError
	if _, err := Look(t.Context(), cfg, ""); !errors.As(err, &other) || !slices.Contains(other.Names, "192.168.1.10") {
		t.Errorf("a certificate for another address: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg.URL = "https://" + ln.Addr().String()
	_ = ln.Close()
	if _, err := Look(t.Context(), cfg, ""); !errors.As(err, &pe) || pe.Kind != Unavailable {
		t.Errorf("nobody there: %v", err)
	}
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "hello") }))
	defer plain.Close()
	cfg.URL = "https://" + plain.Listener.Addr().String()
	if _, err := Look(t.Context(), cfg, ""); !errors.As(err, &pe) || pe.Kind != Unavailable {
		t.Errorf("something without HTTPS: %v", err)
	}
}

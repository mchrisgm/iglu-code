package hostd

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// certs runs scripts/install-hostd.sh to make a CA, Iglu's client
// certificate and one node's, as an admin would.
func certs(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "pki")
	for _, args := range [][]string{{"ca", dir}, {"node", dir, "pve1", "127.0.0.1"}} {
		cmd := exec.Command("../../scripts/install-hostd.sh", args...) //nolint:gosec // the repository's own script
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("install-hostd.sh %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func TestOnlyIglusClientCertificateGetsIn(t *testing.T) {
	ctx := context.Background()
	pki := certs(t)
	other := certs(t)
	conf, err := TLSConfig(filepath.Join(pki, "ca.crt"), filepath.Join(pki, "pve1.crt"), filepath.Join(pki, "pve1.key"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(server(t).Handler())
	srv.TLS = conf
	srv.StartTLS()
	defer srv.Close()

	ca := x509.NewCertPool()
	pem, err := os.ReadFile(filepath.Join(pki, "ca.crt")) //nolint:gosec // test file
	if err != nil || !ca.AppendCertsFromPEM(pem) {
		t.Fatal(err)
	}
	pair := func(dir, name string) tls.Certificate {
		c, err := tls.LoadX509KeyPair(filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key"))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	addr := srv.Listener.Addr().String()
	if mounts, err := hostapi.NewClient(addr, ca, pair(pki, "iglu")).ListMounts(ctx); err != nil || len(mounts) != 2 {
		t.Fatalf("Iglu's certificate: %v, %v", mounts, err)
	}
	for name, cert := range map[string]tls.Certificate{
		"no certificate":            {},
		"a node's certificate":      pair(pki, "pve1"),
		"a certificate of other CA": pair(other, "iglu"),
	} {
		if _, err := hostapi.NewClient(addr, ca, cert).ListMounts(ctx); err == nil {
			t.Errorf("%s got in", name)
		}
	}
}

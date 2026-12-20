package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestRotateSwapsTheTokensAndShutsTheOldControlTokenOut(t *testing.T) {
	ctx := context.Background()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := &Server{Iglu: netip.MustParseAddr("127.0.0.1"), ControlHash: agentapi.Hash(control), Dir: dir, Root: dir, Now: time.Now, Started: time.Now()}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	addr, pin := netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0])
	old := agentapi.NewClient(addr, pin, control)

	if err := old.Rotate(ctx, agentapi.Credentials{Token: "short", Control: "short"}); err == nil {
		t.Error("short tokens were taken")
	}
	next := agentapi.Credentials{Token: "agent-token-0123456789abcdefghijklmnop", Control: "new-control-0123456789abcdefghijklmnop"}
	if err := old.Rotate(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Status(ctx); err == nil {
		t.Error("the old control token still gets in")
	}
	if _, err := agentapi.NewClient(addr, pin, next.Control).Status(ctx); err != nil {
		t.Errorf("the new control token: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "token")); string(got) != next.Token { //nolint:gosec // the test's own directory
		t.Errorf("token file %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "control.sha256")); !bytes.Equal(got, agentapi.Hash(next.Control)) { //nolint:gosec // the test's own directory
		t.Error("the control hash was not kept")
	}
	if hash, ok, err := Enrolled(dir); err != nil || !ok || !bytes.Equal(hash, agentapi.Hash(next.Control)) {
		t.Errorf("a restart would not read the new hash: %v %v", ok, err)
	}
}

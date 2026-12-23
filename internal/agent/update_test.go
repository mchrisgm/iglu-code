package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/release/releasetest"
)

// The agent takes a signed agent from Iglu and leaves, refuses any other,
// and does not leave in the middle of something.
func TestTheAgentReplacesItself(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "iglu-agent")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, file, key := releasetest.Signed(t, release.Agent, "v1.3.0", []byte("new"))

	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	left := make(chan struct{}, 1)
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Dir: dir, Root: dir, Now: time.Now, Started: time.Now(), Version: "v1.2.0",
		Update: Updater{
			Program: release.Program{Name: release.Agent, Version: "v1.2.0", Path: path, Key: key,
				Run: func(context.Context, string, ...string) ([]byte, error) { return []byte("v1.3.0\n"), nil }},
			Fetch: func(_ context.Context, sum string) (io.ReadCloser, error) {
				if sum != file.SHA256 {
					t.Errorf("fetched %s", sum)
				}
				return os.Open(next) //nolint:gosec // the test's own file
			},
			Leave: func() { left <- struct{}{} },
		}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)

	if st, err := c.Status(t.Context()); err != nil || st.Protocol != agentapi.Protocol {
		t.Fatalf("the status says protocol %d: %v", st.Protocol, err)
	}
	forged := file
	forged.Version = "v1.4.0"
	var refused *agentapi.Refused
	if err := c.Update(t.Context(), forged); !errors.As(err, &refused) || !strings.Contains(refused.Message, "signature") {
		t.Errorf("a forged update: %v", err)
	}
	s.changing.RLock() // a clone runs
	if err := c.Update(t.Context(), file); !errors.As(err, &refused) || refused.Status != 409 {
		t.Errorf("an update during a clone: %v", err)
	}
	s.changing.RUnlock()
	if now, _ := os.ReadFile(path); string(now) != "old" || len(left) != 0 { //nolint:gosec // the test's own file
		t.Fatalf("%q is in place after two refusals", now)
	}
	if err := c.Update(t.Context(), file); err != nil {
		t.Fatal(err)
	}
	<-left
	if now, _ := os.ReadFile(path); string(now) != "new" { //nolint:gosec // the test's own file
		t.Errorf("%q is in place after the update", now)
	}
}

func TestCutShort(t *testing.T) {
	for call, want := range map[string]bool{
		"POST /clone": true, "POST /patch": true, "GET /work-archive": true, "POST /jobs/x/cancel": true,
		"GET /status": false, "POST /heartbeat": false, "POST /tunnel": false, "POST /ssh/session": false, "POST /agent/update": false, "GET /logs/stream": false,
	} {
		method, path, _ := strings.Cut(call, " ")
		if got := cutShort(httptest.NewRequest(method, path, nil)); got != want {
			t.Errorf("cutShort(%s) = %v", call, got)
		}
	}
}

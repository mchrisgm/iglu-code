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
	const wheel = "jupyterlab_iglu-0.4.0-py3-none-any.whl"
	files, key := releasetest.Release(t, "v1.3.0", map[string]string{release.Agent: "new", "iglu.vsix": "vsix", "igluaddin.tar.gz": "addin", wheel: "wheel", "other.vsix": "other"})
	up, others := agentapi.Update{}, []release.File{}
	for _, f := range files {
		switch f.Program {
		case release.Agent:
			up.File = f
		case "other.vsix":
			others = append(others, f)
		}
	}
	for _, f := range files.With(up.File) {
		if f.Program != "other.vsix" {
			up.Clients = append(up.Clients, f)
		}
	}
	for _, made := range []string{"opt/iglu/venv", "runtimes/r/4.6.2/bin/R"} {
		if err := os.MkdirAll(filepath.Join(dir, made), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	var ran []string
	var vsix error
	clients := filepath.Join(dir, "clients")

	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	left := make(chan struct{}, 1)
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Dir: dir, Root: dir, Now: time.Now, Started: time.Now(), Version: "v1.2.0",
		Files: Files{Root: dir},
		Dev: func(_ context.Context, _ string, argv []string) ([]byte, error) {
			ran = append(ran, strings.Join(argv[4:], " "))
			return []byte("no space"), vsix
		},
		Runtimes: Runtimes{Root: filepath.Join(dir, "runtimes"), RAddin: filepath.Join(clients, "igluaddin.tar.gz"),
			Run: func(_ context.Context, _ string, argv []string, _ ...string) ([]byte, error) {
				ran = append(ran, strings.Join(argv, " "))
				return nil, nil
			}},
		Update: Updater{
			Program: release.Program{Name: release.Agent, Version: "v1.2.0", Path: path, Key: key, Units: t.TempDir(),
				Run: func(context.Context, string, ...string) ([]byte, error) { return []byte("v1.3.0\n"), nil }},
			Fetch: func(_ context.Context, sum string) (io.ReadCloser, error) {
				return os.Open(files.Path(sum)) //nolint:gosec // the test's own file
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
	forged := up
	forged.Version = "v1.4.0"
	stray := up
	stray.Clients = others
	var refused *agentapi.Refused
	if err := c.Update(t.Context(), forged); !errors.As(err, &refused) || !strings.Contains(refused.Message, "signature") {
		t.Errorf("a forged update: %v", err)
	}
	if err := c.Update(t.Context(), stray); !errors.As(err, &refused) || !strings.Contains(refused.Message, "other.vsix") {
		t.Errorf("an update with a file that is no extension of Iglu's: %v", err)
	}
	if len(ran) != 0 {
		t.Errorf("a refused update ran %q", ran)
	}
	vsix = errors.New("exit status 1")
	if err := c.Update(t.Context(), up); !errors.As(err, &refused) || refused.Status != 424 || !strings.Contains(refused.Message, "no space") {
		t.Errorf("an extension that cannot be installed: %v", err)
	}
	vsix, ran = nil, nil
	s.changing.RLock() // a clone runs
	if err := c.Update(t.Context(), up); !errors.As(err, &refused) || refused.Status != 409 {
		t.Errorf("an update during a clone: %v", err)
	}
	s.changing.RUnlock()
	if now, _ := os.ReadFile(path); string(now) != "old" || len(left) != 0 { //nolint:gosec // the test's own file
		t.Fatalf("%q is in place after the refusals", now)
	}
	if err := c.Update(t.Context(), up); err != nil {
		t.Fatal(err)
	}
	if len(ran) != 4 || ran[0] != "--install-extension "+clients+"/iglu.vsix --force" || !strings.Contains(ran[2], "install.packages") || !strings.HasSuffix(ran[3], "--reinstall "+clients+"/"+wheel) {
		t.Errorf("the extensions were installed with %q", ran)
	}
	if addin, _ := os.ReadFile(clients + "/igluaddin.tar.gz"); string(addin) != "addin" { //nolint:gosec // the test's own file
		t.Errorf("an R version that comes later gets the addin %q", addin)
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

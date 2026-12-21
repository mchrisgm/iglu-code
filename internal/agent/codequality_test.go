package agent

import (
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

func TestTheFirmsChecksAreWrittenForTheDispatcher(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "code-quality")
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, CodeQuality: dir}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
	ctx := context.Background()

	if s.hooksHash() != "" {
		t.Error("a hash before anything was written")
	}
	req := agentapi.HooksRequest{Mode: "enforce", PreCommitConfig: "repos: []\n", RuffTOML: "line-length = 100\n", Prettierrc: "{}\n", Fixes: "ruff check: ruff check --fix .\n"}
	if err := c.ApplyHooks(ctx, req); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"pre-commit-config.yaml": req.PreCommitConfig, "ruff.toml": req.RuffTOML, "prettierrc.json": req.Prettierrc, "fixes": req.Fixes, "mode": "enforce\n"} {
		got, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s mode %v", name, fi.Mode())
		}
	}
	st, err := c.Status(ctx)
	if err != nil || st.HooksHash != agentapi.HooksHash(req) {
		t.Errorf("status hash %q, %v", st.HooksHash, err)
	}
	if err := c.ApplyHooks(ctx, agentapi.HooksRequest{Mode: "block"}); err == nil {
		t.Error("a mode Iglu doesn't have was accepted")
	}
}

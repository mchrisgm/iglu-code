package agent

import (
	"context"
	"crypto/tls"
	"maps"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"syscall"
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
	req := agentapi.HooksRequest{ //nolint:gosec // G101: no credential, the field is named SecretRules
		Mode: "enforce", PreCommitConfig: "entry: ruff --config " + dir + "/ruff.toml\n", RuffTOML: "line-length = 100\n", Prettierrc: "{}\n", Fixes: "ruff check: ruff check --fix .\n",
		SecretMode: "block", SecretRules: "[extend]\nuseDefault = true\n"}
	sent := req
	sent.PreCommitConfig = "entry: ruff --config " + agentapi.CodeQualityDir + "/ruff.toml\n" // elsewhere in a Windows igloo, as in this test
	if err := c.ApplyHooks(ctx, sent); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"pre-commit-config.yaml": req.PreCommitConfig, "ruff.toml": req.RuffTOML, "prettierrc.json": req.Prettierrc, "fixes": req.Fixes, "mode": "enforce\n",
		"secret-mode": "block\n", "gitleaks.toml": req.SecretRules} {
		got, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v", name, got, err)
		}
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s mode %v", name, fi.Mode())
		}
	}
	st, err := c.Status(ctx)
	if err != nil || st.HooksHash != agentapi.HooksHash(sent) {
		t.Errorf("status hash %q, %v", st.HooksHash, err)
	}
	if err := c.ApplyHooks(ctx, agentapi.HooksRequest{Mode: "block", SecretMode: "off"}); err == nil {
		t.Error("a mode Iglu doesn't have was accepted")
	}
	if err := c.ApplyHooks(ctx, agentapi.HooksRequest{Mode: "off", SecretMode: "enforce"}); err == nil {
		t.Error("a secret-scanning mode Iglu doesn't have was accepted")
	}
}

func TestBlockedCommitsAreCountedByDay(t *testing.T) {
	spool := t.TempDir()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s := &Server{HooksSpool: spool, Now: func() time.Time { return now }}
	if s.hookBlocks() != nil {
		t.Error("blocks with no spool file")
	}
	lines := "2026-12-01T10:00:00Z\n" + // older than the report's window
		"2026-12-14T10:00:00Z\n" + // the first day of the window
		"2026-12-20T08:00:00Z\n2026-12-20T23:59:59Z\nnot a time\n\n" +
		"2026-12-21T08:30:00Z\n"
	if err := os.WriteFile(filepath.Join(spool, "blocks"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	got := s.hookBlocks()
	want := map[string]int{"2026-12-14": 1, "2026-12-20": 2, "2026-12-21": 1}
	if !maps.Equal(got, want) {
		t.Errorf("blocks = %v, want %v", got, want)
	}
}

func TestSecretFindingsAreReportedWithoutTheSecret(t *testing.T) {
	spool := t.TempDir()
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s := &Server{HooksSpool: spool, Now: func() time.Time { return now }}
	lines := `{"id":"old","at":"2026-12-01T10:00:00Z","hook":"pre-commit","outcome":"blocked","repo":"r","rule":"x","file":"a","line":1}
not json
{"id":"","at":"2026-12-20T10:00:00Z"}
{"id":"1-2-0","at":"2026-12-20T10:00:00Z","hook":"pre-push","outcome":"warned","repo":"https://git.example/firm/app.git","rule":"firm-token","file":"app.py","line":3,"commit":"abc"}
`
	if err := os.WriteFile(filepath.Join(spool, "secrets"), []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	got := s.secretEvents()
	want := []agentapi.SecretEvent{{ID: "1-2-0", At: "2026-12-20T10:00:00Z", Hook: "pre-push", Outcome: "warned", Repo: "https://git.example/firm/app.git",
		Rule: "firm-token", File: "app.py", Line: 3, Commit: "abc"}}
	if !slices.Equal(got, want) {
		t.Errorf("events = %+v", got)
	}
}

// mustReturn fails the test, instead of blocking the run, when f does not return.
func mustReturn(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still blocked after 5 s")
	}
}

// dev can replace the spool files (#328): status must not wait on a pipe or
// read a device for ever.
func TestAPipeOrLinkInTheSpoolDoesNotHangStatus(t *testing.T) {
	spool := t.TempDir()
	s := &Server{HooksSpool: spool, Now: time.Now}
	if err := syscall.Mkfifo(filepath.Join(spool, "blocks"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/dev/urandom", filepath.Join(spool, "secrets")); err != nil {
		t.Fatal(err)
	}
	mustReturn(t, func() {
		if got := s.hookBlocks(); got != nil {
			t.Errorf("blocks from a pipe: %v", got)
		}
		if got := s.secretEvents(); got != nil {
			t.Errorf("findings from a device: %v", got)
		}
	})
}

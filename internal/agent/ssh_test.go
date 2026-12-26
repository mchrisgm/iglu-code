package agent

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// testServer is the address of the server that opens the sessions.
var testServer = netip.MustParseAddr("10.77.0.4")

func testSSH(t *testing.T, sshd bool) (*SSH, *systemd) {
	t.Helper()
	sd := &systemd{running: map[string]bool{}}
	s := &SSH{Root: t.TempDir(), State: t.TempDir(), Now: time.Now, Systemctl: sd.run}
	if sshd {
		if _, err := replace(filepath.Join(s.Root, sshdBinary), []byte("sshd"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return s, sd
}

func sessionPublicKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return string(ssh.MarshalAuthorizedKey(key))
}

func TestTheSSHServerExistsOnlyWhileALocalEditorMayConnect(t *testing.T) {
	ctx := context.Background()
	s, sd := testSSH(t, true)
	on := agentapi.Config{SSH: true, Proxy: "http://10.77.0.2:3128", NoProxy: "localhost,10.77.0.2"}
	if err := s.apply(ctx, on); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(s.Root, sshdConfig))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"AllowUsers dev", "AuthenticationMethods publickey", "PasswordAuthentication no", "PermitRootLogin no",
		"DisableForwarding yes", "AuthorizedKeysFile /run/iglu-ssh/authorized_keys", "SetEnv http_proxy=http://10.77.0.2:3128 "} {
		if !strings.Contains(string(config), "\n"+line) {
			t.Errorf("sshd's config has no line %q:\n%s", line, config)
		}
	}
	if !sd.running[sshUnit] {
		t.Fatal("the SSH server does not run")
	}
	if fi, err := os.Stat(filepath.Join(s.State, sshHostKey)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("host key = %v, %v", fi, err)
	}

	// The same settings again restart nothing: open sessions stay.
	sd.calls = nil
	if err := s.apply(ctx, on); err != nil || strings.Contains(strings.Join(sd.calls, "\n"), "restart") {
		t.Fatalf("again = %v, calls %q", err, sd.calls)
	}

	if _, err := s.session(ctx, sessionPublicKey(t), testServer); err != nil {
		t.Fatal(err)
	}
	if err := s.apply(ctx, agentapi.Config{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{sshdConfig, sshKeysFile, filepath.Join(unitDir, sshUnit)} {
		if _, err := os.Stat(filepath.Join(s.Root, p)); !os.IsNotExist(err) {
			t.Errorf("%s is still there after the switch went off: %v", p, err)
		}
	}
	if sd.running[sshUnit] {
		t.Error("the SSH server still runs")
	}
}

func TestASessionKeyWorksForAMinuteAndPinsTheHost(t *testing.T) {
	ctx := context.Background()
	s, _ := testSSH(t, true)
	at := time.Date(2026, 12, 22, 19, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return at }
	key := sessionPublicKey(t)
	if _, err := s.session(ctx, key, testServer); err == nil {
		t.Fatal("a key was taken while the SSH server is off")
	}
	if err := s.apply(ctx, agentapi.Config{SSH: true}); err != nil {
		t.Fatal(err)
	}
	first, err := s.session(ctx, key, testServer)
	if err != nil {
		t.Fatal(err)
	}
	read := func() string {
		b, err := os.ReadFile(filepath.Join(s.Root, sshKeysFile))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got, want := read(), `restrict,pty,from="10.77.0.4",expiry-time="20261222190100Z" `+key; got != want {
		t.Fatalf("authorized_keys = %q, want %q", got, want)
	}
	at = at.Add(30 * time.Second)
	second, err := s.session(ctx, sessionPublicKey(t), testServer)
	if err != nil || second.HostKey != first.HostKey || !strings.HasPrefix(first.HostKey, "ssh-ed25519 ") {
		t.Fatalf("host keys %q and %q, %v", first.HostKey, second.HostKey, err)
	}
	if n := strings.Count(read(), "\n"); n != 2 {
		t.Fatalf("%d keys, want 2", n)
	}
	at = at.Add(45 * time.Second) // the first has run out, the second has not
	if err := s.writeKeys(); err != nil {
		t.Fatal(err)
	}
	if got := read(); strings.Contains(got, strings.TrimSpace(key)) || strings.Count(got, "\n") != 1 {
		t.Fatalf("after a minute = %q", got)
	}

	for _, bad := range []string{"", "nonsense", `command="id" ` + key, key + key, "ssh-rsa AAAA"} {
		if _, err := s.session(ctx, bad, testServer); err == nil {
			t.Errorf("the key %q was taken", bad)
		}
	}
}

// A template from before the gateway has no sshd: its igloos still start, and
// a session is told why it cannot be had.
func TestATemplateWithoutAnSSHServerSaysSo(t *testing.T) {
	ctx := context.Background()
	st, sd := testSSH(t, false)
	if err := st.apply(ctx, agentapi.Config{SSH: true}); err != nil || len(sd.calls) > 0 {
		t.Fatalf("apply = %v, calls %q", err, sd.calls)
	}
	rec := httptest.NewRecorder()
	body := strings.NewReader(`{"public_key":"` + strings.TrimSpace(sessionPublicKey(t)) + `"}`)
	(&Server{SSH: st}).sshSession(rec, httptest.NewRequest(http.MethodPost, "/ssh/session", body))
	if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "template has no SSH server") {
		t.Fatalf("answer = %d %s", rec.Code, rec.Body)
	}
}

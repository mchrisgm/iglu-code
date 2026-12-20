package agent

import (
	"context"
	"crypto/tls"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"net/http/httptest"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestLogStreamReadsAnAllowedUnitAndMasksSecrets(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	journal := strings.Join([]string{
		`{"__REALTIME_TIMESTAMP":"1797760800000000","PRIORITY":"3","MESSAGE":"connect failed: password=hunter2xx; token s3cr3t-value"}`,
		`{"__REALTIME_TIMESTAMP":"1797760801000000","PRIORITY":"6","MESSAGE":[104,105,7]}`,
		`{"__REALTIME_TIMESTAMP":"1797760802000000","PRIORITY":"4","MESSAGE":null}`,
		`{"PRIORITY":"6","MESSAGE":"key AKIAABCDEFGHIJKLMNOP and postgres://dev:pa55word@db/x and it's"}`,
		`not json`,
	}, "\n") + "\n"
	s := &Server{
		Iglu: netip.MustParseAddr("127.0.0.1"), ControlHash: agentapi.Hash(control), Now: time.Now,
		Journal: func(_ context.Context, args []string) (io.ReadCloser, error) {
			asked = args
			return io.NopCloser(strings.NewReader(journal)), nil
		},
	}
	s.Files, _ = testFiles(t)
	secrets := filepath.Join(s.Files.Root, agentapi.SecretsFile)
	if err := os.MkdirAll(filepath.Dir(secrets), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secrets, []byte("# header\nexport API_TOKEN='s3cr3t-value'\nexport QUOTED='it'\\''s'\nexport SHORT='ab'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)

	var got []agentapi.LogLine
	since := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	if err := c.LogStream(context.Background(), "code-server", since, true, func(l agentapi.LogLine) error { got = append(got, l); return nil }); err != nil {
		t.Fatal(err)
	}
	if want := []string{"--no-pager", "--output=json", "--unit=code-server.service", "--since=@1797760800", "--follow"}; strings.Join(asked, " ") != strings.Join(want, " ") {
		t.Errorf("journalctl %v, want %v", asked, want)
	}
	if len(got) != 4 {
		t.Fatalf("lines = %+v", got)
	}
	if got[0].Level != "ERROR" || got[0].Unit != "code-server" || !got[0].TS.Equal(since) || got[0].Msg != "connect failed: password=[masked]; token [masked]" {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].Msg != "hi\a" || got[2].Level != "WARN" || !strings.Contains(got[2].Msg, "too long") {
		t.Errorf("byte and null messages = %+v %+v", got[1], got[2])
	}
	if got[3].Msg != "key [masked] and postgres://dev:[masked]@db/x and [masked]" {
		t.Errorf("patterns = %q", got[3].Msg)
	}

	if err := c.LogStream(context.Background(), "sshd", time.Time{}, false, func(agentapi.LogLine) error { return nil }); err == nil {
		t.Error("a unit outside the allowlist was read")
	}
	_ = c.LogStream(context.Background(), "iglu-job-nightly", time.Time{}, false, func(agentapi.LogLine) error { return nil })
	if strings.Join(asked, " ") != "--no-pager --output=json --unit=iglu-job-nightly.service --lines=200" {
		t.Errorf("backlog journalctl %v", asked)
	}
}

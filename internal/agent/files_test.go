package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestTheViewerReadsTheHomeAndNothingOutsideIt(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	outside := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(home, "work", "risk"), 0o700))
	must(os.WriteFile(filepath.Join(home, ".bash_history"), []byte("curl evil.example\n"), 0o600))
	must(os.WriteFile(filepath.Join(home, "work", "risk", "model.py"), []byte("print('hi')\n"), 0o600))
	must(os.WriteFile(filepath.Join(home, "work", "blob.bin"), []byte{0, 1, 2, 3}, 0o600))
	must(os.WriteFile(filepath.Join(home, "work", "big.txt"), []byte(strings.Repeat("é", agentapi.MaxFileBytes)), 0o600))
	must(os.WriteFile(filepath.Join(outside, "secret"), []byte("not yours"), 0o600))
	must(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(home, "work", "escape")))
	must(os.Symlink(outside, filepath.Join(home, "work", "escape-dir")))

	cert, err := Certificate(t.TempDir())
	must(err)
	s := &Server{Iglu: netip.MustParseAddr("127.0.0.1"), ControlHash: agentapi.Hash(control), Now: time.Now, Git: Git{WorkDir: filepath.Join(home, "work")}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)

	top, err := c.Files(ctx, "")
	must(err)
	if top.Path != "." || len(top.Entries) != 2 || top.Entries[0].Name != ".bash_history" || top.Entries[1].Kind != "dir" {
		t.Errorf("home %+v", top)
	}
	work, err := c.Files(ctx, "work")
	must(err)
	kinds := map[string]string{}
	for _, e := range work.Entries {
		kinds[e.Name] = e.Kind
	}
	if kinds["escape"] != "link" || kinds["escape-dir"] != "link" || kinds["risk"] != "dir" || kinds["blob.bin"] != "file" {
		t.Errorf("work %v", kinds)
	}
	if f, err := c.File(ctx, "work/risk/model.py"); err != nil || f.Text != "print('hi')\n" || f.Binary || f.Truncated {
		t.Errorf("model.py %+v %v", f, err)
	}
	if f, err := c.File(ctx, "work/blob.bin"); err != nil || !f.Binary || f.Text != "" {
		t.Errorf("blob %+v %v", f, err)
	}
	if f, err := c.File(ctx, "work/big.txt"); err != nil || !f.Truncated || f.Binary || len(f.Text) > agentapi.MaxFileBytes {
		t.Errorf("big: truncated %v binary %v, %d bytes, %v", f.Truncated, f.Binary, len(f.Text), err)
	}
	// "..", absolute paths and links out of the home are all refused.
	for _, p := range []string{"../" + filepath.Base(outside) + "/secret", "work/escape", "work/escape-dir/secret", outside + "/secret"} {
		f, err := c.File(ctx, p)
		var refused *agentapi.Refused
		if err == nil && strings.Contains(f.Text, "not yours") {
			t.Errorf("%s read %q from outside the home", p, f.Text)
		} else if err != nil && !errors.As(err, &refused) {
			t.Errorf("%s: %v", p, err)
		}
	}
	if _, err := c.Files(ctx, "work/escape-dir"); err == nil {
		t.Error("a link to a folder outside the home was listed")
	}
	var refused *agentapi.Refused
	if _, err := c.File(ctx, "nothing-here"); !errors.As(err, &refused) || refused.Status != 404 {
		t.Errorf("missing file = %v", err)
	}
}

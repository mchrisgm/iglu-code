package agent

import (
	"archive/tar"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func TestStagingSendsWorkFilesAndNothingOutsideIt(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	work := filepath.Join(home, "work")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(work, "out"), 0o700))
	must(os.WriteFile(filepath.Join(work, "out", "a.csv"), []byte("x,y\n1,2\n"), 0o600))
	must(os.WriteFile(filepath.Join(work, "b.txt"), []byte("hello"), 0o600))
	must(os.WriteFile(filepath.Join(home, ".bash_history"), []byte("secret"), 0o600))
	must(os.Symlink(filepath.Join(home, ".bash_history"), filepath.Join(work, "history")))

	cert, err := Certificate(t.TempDir())
	must(err)
	s := &Server{Iglu: netip.MustParseAddr("127.0.0.1"), ControlHash: agentapi.Hash(control), Now: time.Now, Git: Git{WorkDir: work}, Work: Work{Dir: work}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)

	top, err := c.WorkFiles(ctx, "")
	must(err)
	if len(top.Entries) != 3 || top.Entries[0].Name != "b.txt" || top.Entries[1].Kind != "link" || top.Entries[2].Kind != "dir" {
		t.Errorf("work %+v", top.Entries)
	}
	if up, err := c.WorkFiles(ctx, "../"); err != nil || len(up.Entries) != 3 { // path.Clean keeps it in the work folder
		t.Errorf("a parent path = %+v %v", up, err)
	}

	stream, err := c.StageFiles(ctx, agentapi.StageRequest{Paths: []string{"out/a.csv", "b.txt"}, MaxBytes: 1 << 20})
	must(err)
	got := map[string]string{}
	tr := tar.NewReader(stream)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		must(err)
		body, _ := io.ReadAll(tr)
		got[h.Name] = string(body)
	}
	_ = stream.Close()
	if len(got) != 2 || got["out/a.csv"] != "x,y\n1,2\n" || got["b.txt"] != "hello" {
		t.Errorf("staged %v", got)
	}

	for name, req := range map[string]agentapi.StageRequest{
		"a link":       {Paths: []string{"history"}, MaxBytes: 1 << 20},
		"a folder":     {Paths: []string{"out"}, MaxBytes: 1 << 20},
		"outside":      {Paths: []string{"../.bash_history"}, MaxBytes: 1 << 20},
		"over the cap": {Paths: []string{"b.txt"}, MaxBytes: 4},
		"twice":        {Paths: []string{"b.txt", "./b.txt"}, MaxBytes: 1 << 20},
	} {
		if stream, err := c.StageFiles(ctx, req); err == nil {
			_ = stream.Close()
			t.Errorf("%s was staged", name)
		}
	}
}

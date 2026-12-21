package agent

import (
	"archive/tar"
	"bytes"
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
)

func serveWork(t *testing.T, dir string) *agentapi.Client {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own := func() (int, int, error) { return os.Getuid(), os.Getgid(), nil }
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, Work: Work{Dir: dir, Owner: own}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
}

func putFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func TestWorkArchiveMovesTheFolderToAnotherIgloo(t *testing.T) {
	src := t.TempDir()
	putFile(t, filepath.Join(src, "notes.md"), "hello", 0o644)
	putFile(t, filepath.Join(src, "repo", "run.sh"), "#!/bin/sh\necho hi\n", 0o755)
	if err := os.Symlink("repo/run.sh", filepath.Join(src, "run")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "work") // the new igloo has no work folder yet
	ctx := context.Background()

	tarball, size, err := serveWork(t, src).WorkArchive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tarball.Close() }()
	if size != int64(len("hello")+len("#!/bin/sh\necho hi\n")) {
		t.Errorf("size = %d", size)
	}
	got, err := serveWork(t, dst).RestoreWork(ctx, tarball)
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 2 || got.Bytes != size {
		t.Errorf("restored %+v, want 2 files of %d bytes", got, size)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "notes.md")); string(b) != "hello" { //nolint:gosec // a test folder
		t.Errorf("notes.md = %q", b)
	}
	if info, err := os.Stat(filepath.Join(dst, "repo", "run.sh")); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("run.sh: %v %v", info, err)
	}
	if link, err := os.Readlink(filepath.Join(dst, "run")); err != nil || link != "repo/run.sh" {
		t.Errorf("run -> %q, %v", link, err)
	}
}

func TestWorkArchiveOfNoFolderIsEmpty(t *testing.T) {
	tarball, size, err := serveWork(t, filepath.Join(t.TempDir(), "none")).WorkArchive(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tarball.Close() }()
	if _, err := tar.NewReader(tarball).Next(); size != 0 || err != io.EOF {
		t.Errorf("size %d, first entry %v; want an empty archive", size, err)
	}
}

type entry struct {
	hdr  tar.Header
	body string
}

func tarOf(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		e.hdr.Size = int64(len(e.body))
		if e.hdr.Mode == 0 {
			e.hdr.Mode = 0o644
		}
		if err := tw.WriteHeader(&e.hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func file(name, body string) entry {
	return entry{hdr: tar.Header{Name: name, Typeflag: tar.TypeReg}, body: body}
}

func TestRestoreRefusesUnsafeArchives(t *testing.T) {
	outside := t.TempDir()
	for _, tc := range []struct {
		name    string
		entries []entry
		want    string
	}{
		{"parent", []entry{file("../escape", "x")}, "leaves the work folder"},
		{"absolute", []entry{file("/etc/escape", "x")}, "leaves the work folder"},
		{"through a link", []entry{
			{hdr: tar.Header{Name: "out", Typeflag: tar.TypeSymlink, Linkname: outside}},
			file("out/escape", "x"),
		}, "passes through a link"},
		{"over a link", []entry{
			{hdr: tar.Header{Name: "out", Typeflag: tar.TypeSymlink, Linkname: filepath.Join(outside, "escape")}},
			file("out", "x"),
		}, "exists"},
		{"twice", []entry{file("a", "1"), file("a", "2")}, "exists"},
		{"hard link", []entry{{hdr: tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"}}}, "only folders, files and symbolic links"},
		{"device", []entry{{hdr: tar.Header{Name: "d", Typeflag: tar.TypeChar}}}, "only folders, files and symbolic links"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			_, err := untar(tarOf(t, tc.entries...), root, os.Getuid(), os.Getgid())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("untar = %v, want %q", err, tc.want)
			}
			if _, err := os.Lstat(filepath.Join(outside, "escape")); err == nil {
				t.Error("a file was written outside the work folder")
			}
		})
	}
}

// ownFolder checks ~/work before untar opens it: dev can swap it between (#332).
func TestRestoreWritesNothingThroughAWorkFolderSwappedForALink(t *testing.T) {
	outside, work := t.TempDir(), filepath.Join(t.TempDir(), "work")
	plant(t, outside, work)
	if _, err := untar(tarOf(t, file("escape", "x")), work, os.Getuid(), os.Getgid()); err == nil {
		t.Error("untar opened a link out of the home")
	}
	if _, err := os.Lstat(filepath.Join(outside, "escape")); err == nil {
		t.Error("a file was written outside the work folder")
	}
}

func TestRestoreRefusalReachesIgloo(t *testing.T) {
	_, err := serveWork(t, t.TempDir()).RestoreWork(context.Background(), tarOf(t, file("../escape", "x")))
	var refused *agentapi.Refused
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "leaves the work folder") {
		t.Errorf("RestoreWork = %v, want a refusal", err)
	}
}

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
	"syscall"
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
	putFile(t, filepath.Join(src, "repo", "caf\xe9"), "", 0o644) // not UTF-8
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
	if got.Files != 3 || got.Bytes != size {
		t.Errorf("restored %+v, want 3 files of %d bytes", got, size)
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

// An export leaves out what a tool can fetch again (spec §25.3), wherever it
// is, and neither its bytes nor its links count.
func TestWorkArchiveLeavesOutFoldersByName(t *testing.T) {
	work := t.TempDir()
	putFile(t, filepath.Join(work, "app", "node_modules", "left-pad", "index.js"), "module.exports", 0o644)
	putFile(t, filepath.Join(work, "app", "main.js"), "hi", 0o644)
	putFile(t, filepath.Join(work, "docs", ".venv"), "a file of that name", 0o644)
	tarball, size, err := serveWork(t, work).WorkArchive(t.Context(), "node_modules", ".venv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tarball.Close() }()
	var names []string
	for tr := tar.NewReader(tarball); ; {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	if got := strings.Join(names, " "); got != "app/ app/main.js docs/ docs/.venv" || size != int64(len("hi")+len("a file of that name")) {
		t.Errorf("sent %d bytes: %s", size, got)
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

// onWrite runs f once, when the archive's bytes first hold marker: the walk
// has listed that entry's folder and not yet reached what comes after it.
type onWrite struct {
	*httptest.ResponseRecorder
	marker string
	f      func()
}

func (o *onWrite) Write(b []byte) (int, error) {
	if o.f != nil && bytes.Contains(b, []byte(o.marker)) {
		o.f()
		o.f = nil
	}
	return o.ResponseRecorder.Write(b)
}

// archiveWhile archives work, running f when marker's header is written, and
// returns the entries' names and whether the stream was cut.
func archiveWhile(work, marker string, f func()) (names []string, raw []byte, cut bool) {
	w := &onWrite{httptest.NewRecorder(), marker, f}
	func() {
		defer func() { cut = recover() != nil }()
		(&Server{Work: Work{Dir: work}}).archive(w, httptest.NewRequest("GET", "/work", nil))
	}()
	raw = w.Body.Bytes()
	for tr := tar.NewReader(bytes.NewReader(raw)); ; {
		h, err := tr.Next()
		if err != nil {
			return names, raw, cut
		}
		names = append(names, h.Name)
	}
}

// The old igloo keeps running during a move: a file or folder that goes away
// mid-copy must not take everything after it along (#334).
func TestWorkArchiveSkipsWhatVanishesAndKeepsTheRest(t *testing.T) {
	work := t.TempDir()
	for _, name := range []string{"api/a", "api/index.lock", "api/tmp/x", "web/index.html"} {
		putFile(t, filepath.Join(work, name), "x", 0o644)
	}
	names, _, cut := archiveWhile(work, "api/a", func() {
		if err := errors.Join(os.Remove(filepath.Join(work, "api", "index.lock")), os.RemoveAll(filepath.Join(work, "api", "tmp"))); err != nil {
			t.Error(err)
		}
	})
	if cut || strings.Join(names, " ") != "api/ api/a web/ web/index.html" {
		t.Errorf("cut %v, archived %v", cut, names)
	}
}

// dev can swap a folder the walk has listed for a link: the files then
// opened under it must not be the link target's (#335).
func TestWorkArchiveReadsNothingThroughASwappedFolder(t *testing.T) {
	work, outside := filepath.Join(t.TempDir(), "work"), t.TempDir()
	putFile(t, filepath.Join(work, "a", "0decoy"), "x", 0o644)
	putFile(t, filepath.Join(work, "a", "agent.key"), "", 0o644)
	putFile(t, filepath.Join(outside, "agent.key"), "root-only-secret", 0o600)
	_, raw, cut := archiveWhile(work, "a/0decoy", func() {
		if err := os.Rename(filepath.Join(work, "a"), filepath.Join(work, "b")); err != nil {
			t.Error(err)
		}
		plant(t, outside, filepath.Join(work, "a"))
	})
	if bytes.Contains(raw, []byte("root-only-secret")) {
		t.Error("a file outside the work folder was archived")
	}
	if !cut {
		t.Error("the stream looks complete")
	}
}

// A work folder that is itself a link out of the home is refused (#335).
// dev can swap a file for a pipe between the walk seeing it and the copy
// opening it: the archive must end with an error, not wait for a writer.
func TestWorkArchiveDoesNotWaitOnAFileSwappedForAPipe(t *testing.T) {
	work := t.TempDir()
	putFile(t, filepath.Join(work, "seen"), "x", 0o644)
	if err := syscall.Mkfifo(filepath.Join(work, "pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(work)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	seen, err := root.Lstat("seen")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- addToTar(tar.NewWriter(io.Discard), root, "pipe", seen) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a pipe was archived as a file")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the archive waits on a pipe")
	}
}

func TestWorkArchiveOfALinkedWorkFolderIsRefused(t *testing.T) {
	work, outside := filepath.Join(t.TempDir(), "work"), t.TempDir()
	putFile(t, filepath.Join(outside, "token"), "root's", 0o600)
	plant(t, outside, work)
	if tarball, _, err := serveWork(t, work).WorkArchive(t.Context()); err == nil {
		_ = tarball.Close()
		t.Error("a linked work folder passed for an empty one")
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

func TestRestoreStopsAtTheMostEntries(t *testing.T) {
	old := maxEntries
	maxEntries = 2
	t.Cleanup(func() { maxEntries = old })
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, name := range []string{"a", "b", "c"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "work")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := untar(&buf, dir, os.Getuid(), os.Getgid())
	if err == nil || !strings.Contains(err.Error(), "more than 2 files, folders") || got.Files != 2 {
		t.Errorf("untar = %+v, %v; want a refusal after 2 files", got, err)
	}
}

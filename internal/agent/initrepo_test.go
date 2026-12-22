package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

type tarEntry struct {
	name, body string
	kind       byte
}

func starterTar(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: e.kind}
		if e.kind == tar.TypeXGlobalHeader { // as git archive writes it
			h = &tar.Header{Name: e.name, Typeflag: e.kind, PAXRecords: map[string]string{"comment": "0123abc"}}
		}
		if e.kind == tar.TypeSymlink {
			h.Linkname, h.Size = "/etc/passwd", 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// swapStarter, when set, runs during the starter download.
var swapStarter func()

// serveInit runs an agent whose git is the real git, as the test's user,
// with an empty clone of a local bare repository in work/app.
func serveInit(t *testing.T, archive *[]byte) (*agentapi.Client, string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	bare, work := filepath.Join(t.TempDir(), "app.git"), t.TempDir()
	gitIn := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil { //nolint:gosec // the test's own commands
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitIn(t.TempDir(), "init", "-q", "--bare", bare)
	gitIn(work, "clone", "-q", bare, "app")
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	swapStarter = nil
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now,
		Git: Git{WorkDir: work, Owner: func() (int, int, error) { return os.Getuid(), os.Getgid(), nil },
			Run: func(ctx context.Context, argv, env []string, _ io.Writer) ([]byte, error) {
				cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // the agent's own argv
				cmd.Env = append(env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
				return cmd.CombinedOutput()
			}},
		Starter: func(context.Context) ([]byte, error) {
			if swapStarter != nil {
				swapStarter()
			}
			return *archive, nil
		},
	}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control), bare, work
}

func initReq() agentapi.InitRepoRequest {
	return agentapi.InitRepoRequest{Dir: "app", Branch: "main", Values: map[string]string{"project": "Risk Tools", "package": "risk_tools"},
		AuthorName: "Alice Smith", AuthorEmail: "alice@firm.example", Message: "Start from the Python package starter"}
}

func TestInitRepoCommitsTheRenderedStarterAsThePersonAndPushes(t *testing.T) {
	archive := starterTar(t,
		tarEntry{name: "pax_global_header", kind: tar.TypeXGlobalHeader},
		tarEntry{name: "README.md", body: "# {{project}}\n{{unknown}}\n", kind: tar.TypeReg},
		tarEntry{name: "src/{{package}}/__init__.py", body: `"""{{project}}."""` + "\n", kind: tar.TypeReg},
		tarEntry{name: "notebooks/", kind: tar.TypeDir},
	)
	c, bare, work := serveInit(t, &archive)
	if err := c.InitRepo(context.Background(), initReq()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(work, "app", "src", "risk_tools", "__init__.py")); string(b) != `"""Risk Tools."""`+"\n" { //nolint:gosec // the test's own folder
		t.Errorf("the package file = %q", b)
	}
	out, err := exec.Command("git", "-C", bare, "log", "main", "--format=%an <%ae> %s", "--name-only").CombinedOutput() //nolint:gosec // test
	if err != nil {
		t.Fatalf("the bare repository has no main: %v\n%s", err, out)
	}
	got := string(out)
	for _, want := range []string{"Alice Smith <alice@firm.example> Start from the Python package starter", "README.md", "src/risk_tools/__init__.py"} {
		if !strings.Contains(got, want) {
			t.Errorf("pushed log %q lacks %q", got, want)
		}
	}
	readme, _ := exec.Command("git", "-C", bare, "show", "main:README.md").Output() //nolint:gosec // test
	if string(readme) != "# Risk Tools\n{{unknown}}\n" {
		t.Errorf("README = %q", readme)
	}

	// A repository that already has commits is left alone.
	if err := c.InitRepo(context.Background(), initReq()); err == nil || !strings.Contains(err.Error(), "already has commits") {
		t.Errorf("a second init = %v", err)
	}
}

// dev can swap the repository for a link while git and the download run (#332).
func TestInitRepoWritesNothingThroughAFolderSwappedForALink(t *testing.T) {
	archive := starterTar(t, tarEntry{name: "LICENSE", body: "x", kind: tar.TypeReg})
	c, _, work := serveInit(t, &archive)
	outside, app := t.TempDir(), filepath.Join(work, "app")
	swapStarter = func() {
		if err := os.Rename(app, app+"-moved"); err != nil {
			t.Error(err)
		}
		plant(t, outside, app)
	}
	_ = c.InitRepo(context.Background(), initReq()) // the commit may fail: the folder moved
	if _, err := os.Lstat(filepath.Join(outside, "LICENSE")); err == nil {
		t.Error("the starter was written outside the repository")
	}
}

func TestInitRepoRefusesStartersThatLeadOutside(t *testing.T) {
	for name, entry := range map[string]tarEntry{
		"parent folder":       {name: "../escape.txt", body: "x", kind: tar.TypeReg},
		"absolute":            {name: "/tmp/escape.txt", body: "x", kind: tar.TypeReg},
		"symlink":             {name: "link", kind: tar.TypeSymlink},
		"git folder":          {name: ".git/hooks/post-commit", body: "x", kind: tar.TypeReg},
		"placeholder escapes": {name: "{{project}}/x", body: "x", kind: tar.TypeReg},
	} {
		t.Run(name, func(t *testing.T) {
			archive := starterTar(t, entry)
			c, _, work := serveInit(t, &archive)
			req := initReq()
			if name == "placeholder escapes" {
				req.Values["project"] = ".."
			}
			err := c.InitRepo(context.Background(), req)
			if err == nil {
				t.Fatal("the starter was accepted")
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(work), "escape.txt")); err == nil {
				t.Error("a file was written outside the repository")
			}
		})
	}
	if err := (agentapi.InitRepoRequest{Dir: "app", Branch: "main", AuthorName: "A", AuthorEmail: "a@b", Message: "m", Values: map[string]string{"p": "a/b"}}).Check(); err == nil {
		t.Error("a value with a slash was accepted")
	}
}

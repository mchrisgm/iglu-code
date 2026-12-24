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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// gitRun records the git commands the agent runs; it makes the folder a
// clone would, or fails with fail.
type gitRun struct {
	argv, env []string
	fail      string
	// calls is every command; refuse fails those with a git subcommand;
	// prints is what a clone prints while it waits on wait.
	calls  [][]string
	refuse string
	prints []string
	wait   chan struct{}
	// real, when set, runs them instead.
	real func(ctx context.Context, argv, env []string, watch io.Writer) ([]byte, error)
}

func (g *gitRun) run(ctx context.Context, argv, env []string, watch io.Writer) ([]byte, error) {
	if g.real != nil {
		return g.real(ctx, argv, env, watch)
	}
	g.argv, g.env = argv, env
	g.calls = append(g.calls, argv)
	// Only the clone is watched.
	if watch != nil {
		for _, p := range g.prints {
			_, _ = io.WriteString(watch, p)
		}
		if g.wait != nil {
			<-g.wait
		}
	}
	if len(argv) > 3 && argv[1] == "-C" {
		if argv[3] == g.refuse {
			return []byte("error: pathspec did not match\n"), errors.New("exit status 1")
		}
		return nil, nil
	}
	if g.fail != "" {
		return []byte("Cloning into 'x'...\n" + g.fail + "\n"), errors.New("exit status 128")
	}
	return nil, os.MkdirAll(argv[len(argv)-1], 0o750) //nolint:gosec // G703: the test's own folder
}

func serveGit(t *testing.T) (*agentapi.Client, *gitRun, string) {
	t.Helper()
	return serveGitWith(t, Files{})
}

func serveGitWith(t *testing.T, files Files) (*agentapi.Client, *gitRun, string) {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := &gitRun{}
	work := t.TempDir()
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, Files: files, Git: Git{WorkDir: work, Run: g.run}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control), g, work
}

func TestCloneRunsGitWithTheTokenOnlyInItsEnvironment(t *testing.T) {
	c, g, work := serveGit(t)
	req := agentapi.CloneRequest{URL: "https://dev.azure.com/firm/Q/_git/risk", Dir: "risk", Branch: "develop", Shallow: true, Authorization: "bearer s3cret"}
	got, err := c.Clone(context.Background(), req)
	if err != nil || got.Dir != "risk" {
		t.Fatalf("Clone = %+v, %v", got, err)
	}
	dest := filepath.Join(work, "risk")
	if want := []string{"git", "clone", "--progress", "--depth", "1", "--branch", "develop", "--", req.URL, dest}; !slices.Equal(g.argv, want) {
		t.Errorf("argv = %q, want %q", g.argv, want)
	}
	if strings.Contains(strings.Join(g.argv, " "), "s3cret") {
		t.Error("the token is on the command line")
	}
	// The header goes to that host only, and git never prompts.
	for _, want := range []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.https://dev.azure.com/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: bearer s3cret"} {
		if !slices.Contains(g.env, want) {
			t.Errorf("env %q lacks %q", g.env, want)
		}
	}

	// The same folder again is refused before git runs.
	g.argv = nil
	if _, err := c.Clone(context.Background(), req); err == nil || !strings.Contains(err.Error(), "already") || g.argv != nil {
		t.Errorf("a second clone into risk = %v (git ran: %v)", err, g.argv)
	}
}

func TestCloneGoesThroughTheEgressProxy(t *testing.T) {
	env := filepath.Join(t.TempDir(), "proxy.env")
	if _, err := (Files{ProxyEnv: env, AptProxy: env + ".apt"}).proxy(agentapi.Config{Proxy: "http://10.77.0.2:3128", NoProxy: "localhost"}); err != nil {
		t.Fatal(err)
	}
	c, g, _ := serveGitWith(t, Files{ProxyEnv: env})
	if _, err := c.Clone(context.Background(), agentapi.CloneRequest{URL: "https://github.com/firm/app.git", Dir: "app"}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"https_proxy=http://10.77.0.2:3128", "HTTPS_PROXY=http://10.77.0.2:3128", "no_proxy=localhost"} {
		if !slices.Contains(g.env, want) {
			t.Errorf("env %q lacks %q", g.env, want)
		}
	}
	if slices.ContainsFunc(g.env, func(e string) bool { return strings.HasPrefix(e, "#") }) {
		t.Errorf("env %q holds the file's comment", g.env)
	}
}

func TestCloneReportsGitsLastLineAndRefusesBadRequests(t *testing.T) {
	c, g, _ := serveGit(t)
	g.fail = "fatal: repository 'https://github.com/firm/gone.git/' not found"
	_, err := c.Clone(context.Background(), agentapi.CloneRequest{URL: "https://github.com/firm/gone.git", Dir: "gone"})
	var refused *agentapi.Refused
	if !errors.As(err, &refused) || refused.Message != "fatal: repository 'https://github.com/firm/gone.git/' not found" {
		t.Errorf("Clone of a missing repository = %v", err)
	}
	g.argv = nil
	if _, err := c.Clone(context.Background(), agentapi.CloneRequest{URL: "https://github.com/firm/app.git", Dir: "../etc"}); err == nil || g.argv != nil {
		t.Errorf("a folder outside the work folder = %v (git ran: %v)", err, g.argv)
	}
}

func TestCloneReportsGitsProgressAndChecksOutARef(t *testing.T) {
	c, g, work := serveGit(t)
	// Git ends each update with \r. A remote's own message is not git's
	// count, and only digits are read.
	g.prints = []string{"Cloning into 'x'...\nReceiving objects:  12% (1/8)\rReceiving obj", "ects:  42% (3/8), 1.00 MiB\r",
		"remote: Receiving objects:  99%\r", "Receiving objects: 999%\r", "Receiving objects: " + strings.Repeat("9", 500) + "%\r"}
	g.wait = make(chan struct{})
	g.refuse = "checkout"
	done := make(chan error)
	req := agentapi.CloneRequest{URL: "https://github.com/firm/app.git", Dir: "app", Shallow: true, Ref: "refs/pull/7/head"}
	go func() {
		_, err := c.Clone(context.Background(), req)
		done <- err
	}()
	var got int
	for i := 0; i < 200 && got != 42; i++ {
		got, _ = c.CloneProgress(context.Background(), "app")
		time.Sleep(5 * time.Millisecond)
	}
	if got != 42 {
		t.Errorf("progress = %d, want 42", got)
	}
	close(g.wait)
	// The first checkout fails, so the ref is fetched, and then it fails too:
	// the half-made folder goes.
	if err := <-done; err == nil || !strings.Contains(err.Error(), "pathspec") {
		t.Errorf("a ref that cannot be checked out = %v", err)
	}
	dest := filepath.Join(work, "app")
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was left: %v", err)
	}
	want := [][]string{
		{"git", "clone", "--progress", "--depth", "1", "--", req.URL, dest},
		{"git", "-C", dest, "checkout", "--detach", req.Ref, "--"},
		{"git", "-C", dest, "fetch", "--depth", "1", "--", "origin", req.Ref},
		{"git", "-C", dest, "checkout", "--detach", "FETCH_HEAD", "--"},
	}
	if !slices.EqualFunc(g.calls, want, slices.Equal) {
		t.Errorf("git ran %q, want %q", g.calls, want)
	}
	if _, err := c.CloneProgress(context.Background(), "app"); err == nil {
		t.Error("a finished clone still reports progress")
	}
}

// dev owns ~/work and can put a link in its place while git runs.
func TestAFailedCloneRemovesOnlyWhatItMade(t *testing.T) {
	c, g, work := serveGit(t)
	system := t.TempDir()
	putFile(t, filepath.Join(system, "iglu", "sites.json"), "the agent's own", 0o600)
	g.real = func(_ context.Context, argv, _ []string, _ io.Writer) ([]byte, error) {
		if argv[1] == "clone" {
			return nil, errors.Join(os.MkdirAll(filepath.Join(work, "iglu", ".git"), 0o750), os.Rename(work, work+"-moved"), os.Symlink(system, work))
		}
		return []byte("error: pathspec did not match\n"), errors.New("exit status 1")
	}
	t.Cleanup(func() { _ = os.RemoveAll(work + "-moved") })
	if _, err := c.Clone(t.Context(), agentapi.CloneRequest{URL: "https://github.com/firm/iglu.git", Dir: "iglu", Ref: "nowhere"}); err == nil {
		t.Fatal("the clone went through")
	}
	if _, err := os.Stat(filepath.Join(system, "iglu", "sites.json")); err != nil {
		t.Errorf("the agent removed a system folder: %v", err)
	}
}

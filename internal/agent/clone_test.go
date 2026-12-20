package agent

import (
	"context"
	"crypto/tls"
	"errors"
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
}

func (g *gitRun) run(_ context.Context, argv, env []string) ([]byte, error) {
	g.argv, g.env = argv, env
	if g.fail != "" {
		return []byte("Cloning into 'x'...\n" + g.fail + "\n"), errors.New("exit status 128")
	}
	return nil, os.MkdirAll(argv[len(argv)-1], 0o750)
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
	if want := []string{"git", "clone", "--depth", "1", "--branch", "develop", "--", req.URL, dest}; !slices.Equal(g.argv, want) {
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

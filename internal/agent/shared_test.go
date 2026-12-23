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

// sharing is an agent whose work folder is served over the control channel.
func sharing(t *testing.T) (work string, c *agentapi.Client) {
	t.Helper()
	work = filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now, Git: Git{WorkDir: work, Run: localGit}, Work: Work{Dir: work}}
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return work, agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
}

func put(t *testing.T, name, text string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(name), 0o700), os.WriteFile(name, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func TestASharedViewShowsTheWorkFolderOnly(t *testing.T) {
	ctx := context.Background()
	work, c := sharing(t)
	put(t, filepath.Join(work, "risk", "model.py"), "print('hi')\n")
	put(t, filepath.Join(work, "..", ".bash_history"), "not yours")
	put(t, filepath.Join(work, "secret", "token"), "not yours")
	for link, to := range map[string]string{"up": "..", "file": "../.bash_history", "risk/inside": "../secret"} {
		if err := os.Symlink(to, filepath.Join(work, link)); err != nil {
			t.Fatal(err)
		}
	}

	top, err := c.SharedFiles(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range top.Entries {
		names = append(names, e.Name+" "+e.Kind)
	}
	if want := []string{"file link", "risk dir", "secret dir", "up link"}; !slices.Equal(names, want) {
		t.Errorf("the top holds %q, want %q", names, want)
	}
	if f, err := c.SharedFile(ctx, "risk/model.py"); err != nil || f.Text != "print('hi')\n" || f.Path != "risk/model.py" {
		t.Errorf("model.py = %+v, %v", f, err)
	}
	// Nothing outside, and no link, not even one that stays inside: a hidden
	// name must not be reached by another.
	for _, p := range []string{"../.bash_history", "/etc/passwd", "file", "up/.bash_history", "risk/inside/token", "risk/../../.bash_history", "@drives/x"} {
		f, err := c.SharedFile(ctx, p)
		var refused *agentapi.Refused
		if !errors.As(err, &refused) {
			t.Errorf("%s = %+v, %v", p, f, err)
		}
	}
	for _, p := range []string{"up", "risk/inside", "@drives"} {
		if l, err := c.SharedFiles(ctx, p); err == nil {
			t.Errorf("%s was listed: %+v", p, l)
		}
	}
	// What a guest opens in JupyterLab is asked about the same way.
	for p, link := range map[string]bool{"up": true, "file": true, "risk/inside/token": true, "risk": false, "risk/model.py": false, "risk/new.py": false} {
		if _, err := c.SharedFiles(ctx, p); agentapi.IsLink(err) != link {
			t.Errorf("%s: a link %v, want %v (%v)", p, !link, link, err)
		}
	}
}

func TestASharedFileIsCapped(t *testing.T) {
	work, c := sharing(t)
	put(t, filepath.Join(work, "exact.txt"), strings.Repeat("a", agentapi.MaxSharedBytes))
	put(t, filepath.Join(work, "over.txt"), strings.Repeat("\x01", agentapi.MaxSharedBytes+1)) // the longest in JSON
	put(t, filepath.Join(work, "blob"), "\x00\x01")
	for name, want := range map[string]agentapi.FileContent{"exact.txt": {}, "over.txt": {Truncated: true}, "blob": {Binary: true}} {
		f, err := c.SharedFile(context.Background(), name)
		if err != nil || f.Truncated != want.Truncated || f.Binary != want.Binary || len(f.Text) > agentapi.MaxSharedBytes || !f.Binary && len(f.Text) != agentapi.MaxSharedBytes {
			t.Errorf("%s: truncated %v, binary %v, %d bytes, %v", name, f.Truncated, f.Binary, len(f.Text), err)
		}
	}
}

func TestTheSharedLogIsTheLastTwentyCommits(t *testing.T) {
	ctx := context.Background()
	work, c := sharing(t)
	repo := filepath.Join(work, "risk")
	put(t, filepath.Join(work, "plain", "a.txt"), "")
	put(t, filepath.Join(repo, "a.txt"), "")
	gitIn(t, repo, "init", "-q")
	if l, err := c.SharedLog(ctx, "risk"); err != nil || len(l.Commits) != 0 {
		t.Errorf("a repository without commits = %+v, %v", l, err)
	}
	for i := range 21 {
		gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "Change "+string(rune('a'+i))+"\n\nThe body is not shown.")
	}
	l, err := c.SharedLog(ctx, "risk")
	if err != nil || len(l.Commits) != 20 {
		t.Fatalf("%d commits, %v", len(l.Commits), err)
	}
	if first := l.Commits[0]; first.Subject != "Change u" || first.Author != "T" || len(first.Hash) != 40 || time.Since(first.At) > time.Hour {
		t.Errorf("first %+v", first)
	}
	// A home kept in git is not what the folder below it shares.
	home := filepath.Dir(work)
	gitIn(t, home, "init", "-q")
	gitIn(t, home, "commit", "-q", "--allow-empty", "-m", "not yours")
	if err := os.MkdirAll(filepath.Join(work, "broken", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if l, err := c.SharedLog(ctx, "broken"); err != nil || len(l.Commits) != 0 {
		t.Errorf("an empty .git = %+v, %v", l, err)
	}
	put(t, filepath.Join(work, "elsewhere", ".git"), "gitdir: ../../.git\n")
	if err := os.Symlink("risk", filepath.Join(work, "alias")); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"plain", "missing", "", "..", "alias", "elsewhere"} {
		var refused *agentapi.Refused
		if l, err := c.SharedLog(ctx, p); !errors.As(err, &refused) {
			t.Errorf("%q = %+v, %v", p, l, err)
		}
	}
}

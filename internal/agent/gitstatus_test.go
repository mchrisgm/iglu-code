package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// localGit runs git as the test's own user.
func localGit(ctx context.Context, argv, env []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // test commands
	cmd.Env = env
	return cmd.CombinedOutput()
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.invalid"}, args...)...) //nolint:gosec // test commands
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRepoStatusSaysWhatWouldBeLost(t *testing.T) {
	work := t.TempDir()
	origin, clean, dirty := filepath.Join(t.TempDir(), "origin"), filepath.Join(work, "clean"), filepath.Join(work, "dirty")
	gitIn(t, work, "init", "-q", "-b", "main", origin)
	gitIn(t, origin, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, work, "clone", "-q", origin, clean)
	gitIn(t, work, "clone", "-q", origin, dirty)
	gitIn(t, dirty, "switch", "-q", "-c", "feature")
	gitIn(t, dirty, "commit", "-q", "--allow-empty", "-m", "not pushed")
	if err := os.WriteFile(filepath.Join(dirty, "notes.txt"), []byte("draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(work, "not-a-repo"), 0o750); err != nil {
		t.Fatal(err)
	}

	got := Git{WorkDir: work, Run: localGit}.status(context.Background())
	want := []agentapi.RepoStatus{
		{Dir: "clean", Branch: "main", Upstream: true},
		// feature has no upstream: its one commit is on no remote.
		{Dir: "dirty", Branch: "feature", Changed: 1, Unpushed: 1},
	}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("status = %+v, want like %+v", got, want)
	}
	if !got[1].Dirty() || got[0].Dirty() {
		t.Errorf("Dirty: clean %v, dirty %v", got[0].Dirty(), got[1].Dirty())
	}
}

func TestRepoStatusOfNoWorkFolderIsEmpty(t *testing.T) {
	if got := (Git{WorkDir: filepath.Join(t.TempDir(), "none"), Run: localGit}).status(context.Background()); len(got) != 0 {
		t.Errorf("status = %+v", got)
	}
}

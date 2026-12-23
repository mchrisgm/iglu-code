package agent

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// localGit runs git as the test's own user.
func localGit(ctx context.Context, argv, env []string, _ io.Writer) ([]byte, error) {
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

	got, unread := Git{WorkDir: work, Run: localGit}.status(context.Background())
	want := []agentapi.RepoStatus{
		{Dir: "clean", Branch: "main", Upstream: true},
		// feature has no upstream: its one commit is on no remote.
		{Dir: "dirty", Branch: "feature", Changed: 1, Unpushed: 1, Files: []string{"notes.txt"}},
	}
	if !reflect.DeepEqual(got, want) || unread != 0 {
		t.Errorf("status = %+v and %d unread, want like %+v", got, unread, want)
	}
	if !got[1].Dirty() || got[0].Dirty() {
		t.Errorf("Dirty: clean %v, dirty %v", got[0].Dirty(), got[1].Dirty())
	}
}

func TestRepoStatusOfNoWorkFolderIsEmpty(t *testing.T) {
	if got, unread := (Git{WorkDir: filepath.Join(t.TempDir(), "none"), Run: localGit}).status(context.Background()); len(got) != 0 || unread != 0 {
		t.Errorf("status = %+v", got)
	}
}

func TestParseStatusNamesChangedFilesUpToALimit(t *testing.T) {
	out := "# branch.oid abc\n# branch.head main\n" +
		"1 .M N... 100644 100644 100644 aaa bbb src/a file.go\n" +
		"2 R. N... 100644 100644 100644 aaa bbb R100 new.go\told.go\n" +
		"u UU N... 100644 100644 100644 100644 aaa bbb ccc both.go\n" +
		"? draft.md\n"
	r := parseStatus("app", []byte(out))
	if want := []string{"src/a file.go", "new.go", "both.go", "draft.md"}; r.Changed != 4 || !reflect.DeepEqual(r.Files, want) {
		t.Errorf("parsed %+v, want files %v", r, want)
	}
	var many strings.Builder
	for i := range maxFiles + 5 {
		fmt.Fprintf(&many, "? f%d\n", i)
	}
	if r := parseStatus("app", []byte(many.String())); r.Changed != maxFiles+5 || len(r.Files) != maxFiles {
		t.Errorf("%d changed, %d named", r.Changed, len(r.Files))
	}
}

func TestRepoStatusFindsWorkThatTheCurrentBranchHides(t *testing.T) {
	work := t.TempDir()
	origin, repo := filepath.Join(t.TempDir(), "origin"), filepath.Join(work, "app")
	gitIn(t, work, "init", "-q", "-b", "main", origin)
	gitIn(t, origin, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, origin, "branch", "fix")
	gitIn(t, work, "clone", "-q", origin, repo)
	now := func() agentapi.RepoStatus {
		t.Helper()
		got, unread := Git{WorkDir: work, Run: localGit}.status(context.Background())
		if len(got) != 1 || unread != 0 {
			t.Fatalf("status = %+v and %d unread", got, unread)
		}
		return got[0]
	}
	gitIn(t, repo, "switch", "-q", "fix")
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "not pushed")
	if r := now(); r.Unpushed != 1 || r.Elsewhere != 0 {
		t.Errorf("ahead of its upstream = %+v", r)
	}
	// The branch was merged and deleted at the provider, with one commit left.
	gitIn(t, origin, "branch", "-D", "fix")
	gitIn(t, repo, "fetch", "-q", "--prune")
	if r := now(); r.Unpushed != 1 || r.Elsewhere != 0 {
		t.Errorf("with its upstream gone = %+v", r)
	}
	gitIn(t, repo, "switch", "-q", "main")
	if r := now(); r.Unpushed != 0 || r.Elsewhere != 1 || !r.Dirty() {
		t.Errorf("work on another branch = %+v", r)
	}
	gitIn(t, repo, "branch", "-D", "fix")
	if r := now(); r.Dirty() {
		t.Errorf("nothing left = %+v", r)
	}
	if err := os.WriteFile(filepath.Join(repo, "notes.txt"), []byte("draft"), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", "notes.txt")
	gitIn(t, repo, "stash", "-q")
	if r := now(); r.Changed != 0 || r.Elsewhere == 0 {
		t.Errorf("stashed work = %+v", r)
	}
	// One git cannot read is counted, not passed over.
	if err := os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("nonsense"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, unread := (Git{WorkDir: work, Run: localGit}).status(context.Background()); len(got) != 0 || unread != 1 {
		t.Errorf("a broken repository = %+v and %d unread", got, unread)
	}
	// A new repository without a commit has nothing to lose.
	empty := t.TempDir()
	gitIn(t, empty, "init", "-q", filepath.Join(empty, "new"))
	if got, unread := (Git{WorkDir: empty, Run: localGit}).status(context.Background()); len(got) != 1 || unread != 0 || got[0].Dirty() {
		t.Errorf("a repository without commits = %+v and %d unread", got, unread)
	}
}

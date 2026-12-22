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

	got := Git{WorkDir: work, Run: localGit}.status(context.Background())
	want := []agentapi.RepoStatus{
		{Dir: "clean", Branch: "main", Upstream: true},
		// feature has no upstream: its one commit is on no remote.
		{Dir: "dirty", Branch: "feature", Changed: 1, Unpushed: 1, Files: []string{"notes.txt"}},
	}
	if !reflect.DeepEqual(got, want) {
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

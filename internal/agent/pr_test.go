package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

func gitSays(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput() //nolint:gosec // test commands
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestAPullRequestIsCheckedOutAndUpdated runs the real git against a
// repository on disk that stands in for the provider's.
func TestAPullRequestIsCheckedOutAndUpdated(t *testing.T) {
	c, g, work := serveGit(t)
	ctx := context.Background()
	origin := filepath.Join(t.TempDir(), "origin")
	gitIn(t, work, "init", "-q", "-b", "main", origin)
	write := func(dir, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(dir, name, text string) string {
		t.Helper()
		write(dir, name, text)
		gitIn(t, dir, "add", name)
		gitIn(t, dir, "commit", "-q", "-m", name+" "+text)
		return gitSays(t, dir, "rev-parse", "HEAD")
	}
	commit(origin, "app.py", "one")
	gitIn(t, origin, "switch", "-q", "-c", "fix/#7@home")
	first := commit(origin, "app.py", "two")
	gitIn(t, origin, "update-ref", "refs/pull/7/head", first)
	gitIn(t, origin, "switch", "-q", "main")

	const url = "https://git.example.invalid/firm/app.git"
	g.real = func(ctx context.Context, argv, env []string, watch io.Writer) ([]byte, error) {
		return localGit(ctx, argv, append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=url."+origin+".insteadOf", "GIT_CONFIG_VALUE_0="+url), watch)
	}
	req := agentapi.CloneRequest{URL: url, Dir: "app", PR: &agentapi.PullRequest{Number: 7, Ref: "refs/pull/7/head", PushTo: "fix/#7@home"}}
	got, err := c.Clone(ctx, req)
	if err != nil || got.Head != first {
		t.Fatalf("clone = %+v, %v; want head %s", got, err, first)
	}
	repo := filepath.Join(work, "app")
	if b := gitSays(t, repo, "branch", "--show-current"); b != "pr-7" {
		t.Errorf("on branch %q", b)
	}
	// A plain push goes to the pull request's branch.
	mine := commit(repo, "mine.py", "a fix")
	gitIn(t, repo, "-c", "url."+origin+".insteadOf="+url, "push", "-q")
	if at := gitSays(t, origin, "rev-parse", "fix/#7@home"); at != mine {
		t.Errorf("after a push the branch is at %s, want %s", at, mine)
	}

	// Someone else moves the pull request on, by a rebase.
	gitIn(t, origin, "switch", "-q", "fix/#7@home")
	gitIn(t, origin, "reset", "-q", "--hard", "main")
	next := commit(origin, "app.py", "three")
	gitIn(t, origin, "update-ref", "refs/pull/7/head", next)
	gitIn(t, origin, "switch", "-q", "main")
	refused := func(what string, status int) {
		t.Helper()
		_, err := c.UpdatePR(ctx, agentapi.PRUpdate{CloneRequest: req})
		var r *agentapi.Refused
		if !errors.As(err, &r) || r.Status != status {
			t.Errorf("%s: %v, want %d", what, err, status)
		}
	}
	write(repo, "app.py", "half done")
	refused("a changed file", 409)
	gitIn(t, repo, "commit", "-q", "-am", "not pushed")
	refused("a commit that is not pushed", 409)
	// The commit stays in the way from another branch too.
	gitIn(t, repo, "switch", "-q", "main")
	refused("a commit that is not pushed, seen from main", 409)
	write(repo, "keep.txt", "not in git")
	// Hooks that come with the pull request, as husky's do, would run its new
	// code with the reviewer's token at hand.
	gitIn(t, repo, "config", "core.hooksPath", repo)
	if err := os.WriteFile(filepath.Join(repo, "post-checkout"), []byte("#!/bin/sh\ntouch hooked\n"), 0o700); err != nil { //nolint:gosec // G306: a hook has to be executable
		t.Fatal(err)
	}
	got, err = c.UpdatePR(ctx, agentapi.PRUpdate{CloneRequest: req, Discard: true})
	if err != nil || got.Head != next || gitSays(t, repo, "rev-parse", "HEAD") != next || gitSays(t, repo, "branch", "--show-current") != "pr-7" {
		t.Fatalf("discarding update = %+v, %v; want head %s", got, err, next)
	}
	if _, err := os.Stat(filepath.Join(repo, "hooked")); err == nil {
		t.Error("the update ran the repository's hook")
	}
	gitIn(t, repo, "config", "--unset", "core.hooksPath")
	for _, name := range []string{"post-checkout", "keep.txt"} { // files git does not know stay
		if err := os.Remove(filepath.Join(repo, name)); err != nil {
			t.Error(err)
		}
	}
	if _, err := c.UpdatePR(ctx, agentapi.PRUpdate{CloneRequest: req}); err != nil {
		t.Errorf("an update with nothing to lose = %v", err)
	}
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	refused("a folder that is gone", 404)

	// One from a fork has no branch here to push to.
	fork := req
	fork.PR = &agentapi.PullRequest{Number: 7, Ref: "refs/pull/7/head"}
	if _, err := c.Clone(ctx, fork); err != nil {
		t.Fatal(err)
	}
	commit(repo, "mine.py", "a fix")
	if st, _ := (Git{WorkDir: work, Run: g.real}).status(ctx); len(st) != 1 || st[0].Upstream || st[0].Unpushed != 1 {
		t.Errorf("a fork's pull request = %+v", st)
	}
	// One that cannot be fetched leaves no half-made folder.
	gone := req
	gone.Dir, gone.PR = "gone", &agentapi.PullRequest{Number: 8, Ref: "refs/pull/8/head"}
	if _, err := c.Clone(ctx, gone); err == nil {
		t.Error("a pull request that is not there was cloned")
	}
	if _, err := os.Stat(filepath.Join(work, "gone")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder was left: %v", err)
	}
}

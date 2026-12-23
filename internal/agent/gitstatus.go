package agent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// maxRepos bounds how many repositories one status reports, and
// statusTimeout how long it may spend asking git about them.
// shortcut: past 50 repositories or 10 seconds the rest are only counted as
// unread; enough for the few clones an igloo holds.
const (
	maxRepos      = 50
	statusTimeout = 10 * time.Second
)

// status reports each git repository directly under the work folder, and how
// many it could not. git takes no optional locks, so asking never changes a
// repository.
func (g Git) status(ctx context.Context) (repos []agentapi.RepoStatus, unread int) {
	repos = []agentapi.RepoStatus{}
	entries, err := os.ReadDir(g.WorkDir)
	if errors.Is(err, os.ErrNotExist) {
		return repos, 0
	} else if err != nil {
		return repos, 1
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	env := append(g.env(), "GIT_OPTIONAL_LOCKS=0")
	for _, e := range entries {
		dir := filepath.Join(g.WorkDir, e.Name())
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		if len(repos) == maxRepos {
			unread++
			continue
		}
		r, err := g.statusOf(ctx, dir, env)
		if err != nil {
			slog.Warn("git status failed", "dir", e.Name(), "error", err.Error())
			unread++
			continue
		}
		repos = append(repos, r)
	}
	return repos, unread
}

func (g Git) statusOf(ctx context.Context, dir string, env []string) (agentapi.RepoStatus, error) {
	out, err := g.Run(ctx, []string{"git", "-C", dir, "status", "--porcelain=v2", "--branch"}, env, nil)
	if err != nil {
		return agentapi.RepoStatus{}, err
	}
	r := parseStatus(filepath.Base(dir), out)
	revs := []string{"--branches", "--glob=" + exactly("refs/stash")}
	if !bytes.Contains(out, []byte("# branch.oid (initial)")) { // else it has no HEAD yet
		revs = append(revs, "HEAD")
	}
	all, err := g.onNoRemote(ctx, dir, env, revs...)
	if err != nil || all == 0 {
		return r, err
	}
	// A branch whose upstream is gone has one, and no count of commits ahead.
	if !bytes.Contains(out, []byte("# branch.ab ")) && len(revs) == 3 {
		if r.Unpushed, err = g.onNoRemote(ctx, dir, env, "HEAD"); err != nil {
			return r, err
		}
	}
	r.Elsewhere = max(0, all-r.Unpushed)
	return r, nil
}

// maxFiles is how many changed files a repository's status names; Changed
// still counts them all.
const maxFiles = 20

// pathFields is how many space-separated fields come before the path in
// each kind of porcelain v2 entry: ordinary, renamed or copied, unmerged,
// untracked.
var pathFields = map[byte]int{'1': 8, '2': 9, 'u': 10, '?': 1}

// parseStatus reads git status --porcelain=v2 --branch.
func parseStatus(dir string, out []byte) agentapi.RepoStatus {
	r := agentapi.RepoStatus{Dir: dir}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			r.Branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.upstream "):
			r.Upstream = true
		case strings.HasPrefix(line, "# branch.ab +"):
			ahead, _, _ := strings.Cut(strings.TrimPrefix(line, "# branch.ab +"), " ")
			r.Unpushed, _ = strconv.Atoi(ahead)
		case strings.HasPrefix(line, "#"), line == "":
		default:
			r.Changed++
			if n, ok := pathFields[line[0]]; ok && len(r.Files) < maxFiles {
				if f := strings.SplitN(line, " ", n+1); len(f) == n+1 {
					path, _, _ := strings.Cut(f[n], "\t") // a rename's original path follows a tab
					r.Files = append(r.Files, path)
				}
			}
		}
	}
	return r
}

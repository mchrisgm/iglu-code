package agent

import (
	"bufio"
	"bytes"
	"context"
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
// shortcut: past 50 repositories or 10 seconds the rest go unreported;
// enough for the few clones an igloo holds.
const (
	maxRepos      = 50
	statusTimeout = 10 * time.Second
)

// status reports each git repository directly under the work folder.
// git takes no optional locks, so asking never changes a repository.
func (g Git) status(ctx context.Context) []agentapi.RepoStatus {
	repos := []agentapi.RepoStatus{}
	entries, err := os.ReadDir(g.WorkDir)
	if err != nil {
		return repos
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + filepath.Dir(g.WorkDir),
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0"}
	for _, e := range entries {
		dir := filepath.Join(g.WorkDir, e.Name())
		if !e.IsDir() || len(repos) == maxRepos {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
			continue
		}
		out, err := g.Run(ctx, []string{"git", "-C", dir, "status", "--porcelain=v2", "--branch"}, env)
		if err != nil {
			slog.Warn("git status failed", "dir", e.Name(), "error", err.Error())
			continue
		}
		r := parseStatus(e.Name(), out)
		if !r.Upstream {
			// Commits that are on no remote at all; an empty repository has none.
			if out, err := g.Run(ctx, []string{"git", "-C", dir, "rev-list", "--count", "HEAD", "--not", "--remotes"}, env); err == nil {
				r.Unpushed, _ = strconv.Atoi(strings.TrimSpace(string(out)))
			}
		}
		repos = append(repos, r)
	}
	return repos
}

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
		}
	}
	return r
}

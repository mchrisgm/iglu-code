package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// gitEnv is the environment of a git command that talks to req's repository.
// The token is a header for that host alone, so it is in no command line, no
// file and no remote URL.
func (s *Server) gitEnv(req agentapi.CloneRequest) []string {
	env := append(s.Git.env(), s.Files.proxyEnv()...)
	if req.Authorization != "" {
		u, _ := url.Parse(req.URL) // Check parsed it
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+u.Scheme+"://"+u.Host+"/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: "+req.Authorization)
	}
	return env
}

func (g Git) env() []string {
	return []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + filepath.Dir(g.WorkDir), "GIT_TERMINAL_PROMPT=0"}
}

// pullRequest fetches a pull request and checks it out on a branch of its
// own, over whatever is there (spec §11.2). A push from it goes to the pull
// request's branch. It returns git's last output and the commit.
func (s *Server) pullRequest(ctx context.Context, dest string, req agentapi.CloneRequest, env []string) (out []byte, head string, err error) {
	branch, remote := req.PR.Branch(), "refs/remotes/pull/"+strconv.Itoa(req.PR.Number)
	steps := [][]string{
		{"fetch", "--no-tags", "--", req.URL, "+" + req.PR.Ref + ":" + remote},
		{"checkout", "--force", "--no-track", "-B", branch, remote, "--"},
	}
	if to := req.PR.PushTo; to != "" {
		steps = append(steps,
			// The fetch above reads one address, so origin's copy is told.
			[]string{"update-ref", "refs/remotes/origin/" + to, remote},
			[]string{"config", "branch." + branch + ".remote", "origin"},
			[]string{"config", "branch." + branch + ".merge", "refs/heads/" + to},
			[]string{"config", "push.default", "upstream"})
	}
	steps = append(steps, []string{"rev-parse", "HEAD"})
	for _, step := range steps {
		// No hooks: they may be the pull request's own, and env has the person's token.
		if out, err = s.Git.Run(ctx, append([]string{"git", "-C", dest, "-c", "core.hooksPath=/dev/null"}, step...), env, nil); err != nil {
			return out, "", err
		}
	}
	return out, strings.TrimSpace(string(out)), nil
}

// updatePR brings a pull request's clone to its newest commit.
func (s *Server) updatePR(w http.ResponseWriter, r *http.Request) {
	var req agentapi.PRUpdate
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.PR == nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := req.Check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dest := filepath.Join(s.Git.WorkDir, req.Dir)
	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		http.Error(w, "the folder "+req.Dir+" holds no repository any more", http.StatusNotFound)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), agentapi.CloneTimeout)
	defer cancel()
	if !req.Discard {
		lost, err := s.Git.lostByReset(ctx, dest, req.PR.Branch())
		if err != nil {
			http.Error(w, "git could not say what the update would lose", http.StatusUnprocessableEntity)
			return
		}
		if lost != "" {
			http.Error(w, "the update would lose "+lost, http.StatusConflict)
			return
		}
	}
	out, head, err := s.pullRequest(ctx, dest, req.CloneRequest, s.gitEnv(req.CloneRequest))
	if err != nil {
		reason := lastLine(out, req.Authorization)
		slog.Warn("a pull request was not updated", "dir", req.Dir, "error", err.Error(), "git", reason)
		http.Error(w, reason, http.StatusUnprocessableEntity)
		return
	}
	slog.Info("updated a pull request", "dir", req.Dir, "number", req.PR.Number)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentapi.Cloned{Dir: req.Dir, Head: head, Pins: s.clonedPins(req.Dir)})
}

// lostByReset says what checking a branch out anew would lose: files changed
// in the folder, and the branch's commits that are on no remote.
func (g Git) lostByReset(ctx context.Context, dest, branch string) (string, error) {
	env := append(g.env(), "GIT_OPTIONAL_LOCKS=0")
	out, err := g.Run(ctx, []string{"git", "-C", dest, "status", "--porcelain=v2"}, env, nil)
	if err != nil {
		return "", err
	}
	commits, err := g.onNoRemote(ctx, dest, env, "--branches="+exactly(branch))
	if err != nil {
		return "", err
	}
	if r := parseStatus("", out); r.Changed > 0 || commits > 0 {
		return fmt.Sprintf("%d changed files and %d commits that are not pushed", r.Changed, commits), nil
	}
	return "", nil
}

// exactly is a pattern for one ref name: git adds /* to one without a
// wildcard, and takes a pattern that matches nothing as no commits.
func exactly(ref string) string {
	return ref[:len(ref)-1] + "[" + ref[len(ref)-1:] + "]"
}

// onNoRemote counts the commits revs reach that no remote branch does.
func (g Git) onNoRemote(ctx context.Context, dest string, env []string, revs ...string) (int, error) {
	out, err := g.Run(ctx, append(append([]string{"git", "-C", dest, "rev-list", "--count"}, revs...), "--not", "--remotes"), env, nil)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

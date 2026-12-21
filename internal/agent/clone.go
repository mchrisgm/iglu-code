package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Git is how the agent clones repositories (spec §10).
type Git struct {
	// WorkDir is the dev user's work folder; every clone goes in it.
	WorkDir string
	// Run runs git (argv[0]) with exactly env, as the dev user, and returns
	// what it printed.
	Run func(ctx context.Context, argv, env []string) ([]byte, error)
	// Owner is the uid and gid that own the files init-repo writes.
	Owner func() (uid, gid int, err error)
}

// DefaultGit clones into /home/dev/work as the dev user.
func DefaultGit() Git {
	work := "/home/dev/work"
	return Git{WorkDir: work, Owner: DevOwner, Run: func(ctx context.Context, argv, env []string) ([]byte, error) {
		dev, err := user.Lookup("dev")
		if err != nil {
			return nil, err
		}
		uid, _ := strconv.ParseUint(dev.Uid, 10, 32)
		gid, _ := strconv.ParseUint(dev.Gid, 10, 32)
		if err := ownFolder(work, int(uid), int(gid)); err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built by clone from a checked request
		cmd.Env, cmd.Dir = env, work
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}}
		return cmd.CombinedOutput()
	}}
}

// clone runs git clone for a checked request. The token travels in git's
// environment as a header for the repository's host alone, so it is in no
// command line, no file and no remote URL.
func (s *Server) clone(w http.ResponseWriter, r *http.Request) {
	var req agentapi.CloneRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := req.Check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	dest := filepath.Join(s.Git.WorkDir, req.Dir)
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		http.Error(w, "a folder named "+req.Dir+" already exists", http.StatusConflict)
		return
	}
	argv := []string{"git", "clone"}
	if req.Shallow {
		argv = append(argv, "--depth", "1")
	}
	if req.Branch != "" {
		argv = append(argv, "--branch", req.Branch)
	}
	argv = append(argv, "--", req.URL, dest)
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + filepath.Dir(s.Git.WorkDir), "GIT_TERMINAL_PROMPT=0"}
	env = append(env, s.Files.proxyEnv()...)
	if req.Authorization != "" {
		u, _ := url.Parse(req.URL) // Check parsed it
		env = append(env, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http."+u.Scheme+"://"+u.Host+"/.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: "+req.Authorization)
	}
	ctx, cancel := context.WithTimeout(r.Context(), agentapi.CloneTimeout)
	defer cancel()
	out, err := s.Git.Run(ctx, argv, env)
	if err != nil {
		reason := lastLine(out, req.Authorization)
		slog.Warn("a clone failed", "dir", req.Dir, "error", err.Error(), "git", reason)
		http.Error(w, reason, http.StatusUnprocessableEntity)
		return
	}
	slog.Info("cloned", "dir", req.Dir)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentapi.Cloned{Dir: req.Dir, Pins: s.clonedPins(req.Dir)})
}

// lastLine is git's last line of output, which says why it failed, never
// holding the token.
func lastLine(out []byte, secret string) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if secret != "" {
		line = strings.ReplaceAll(line, secret, "…")
	}
	if line == "" {
		return "git failed without saying why"
	}
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// clonedPins reads a fresh clone's pins, through the work folder's root.
func (s *Server) clonedPins(name string) map[string]string {
	work, err := openBelow(filepath.Dir(s.Git.WorkDir), s.Git.WorkDir)
	if err != nil {
		return map[string]string{}
	}
	defer func() { _ = work.Close() }()
	if pins := repoPins(work, name); pins != nil {
		return pins
	}
	return map[string]string{}
}

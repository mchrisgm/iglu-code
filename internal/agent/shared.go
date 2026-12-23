package agent

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// openShared opens the work folder for the view its owner shares (spec
// §12.14): no path leaves it, and none goes through a link.
func (s *Server) openShared(w http.ResponseWriter, asked string) (*os.Root, string, bool) {
	rel := path.Clean("/" + asked)[1:]
	if rel == "" {
		rel = "."
	}
	root, err := openBelow(filepath.Dir(s.Work.Dir), s.Work.Dir)
	if err != nil {
		http.Error(w, "the work folder cannot be opened", http.StatusNotFound)
		return nil, "", false
	}
	if err := agentapi.NoLinks(root, rel); err != nil {
		_ = root.Close()
		answerView(w, nil, err)
		return nil, "", false
	}
	return root, rel, true
}

// sharedFiles is GET /shared/files: one folder.
func (s *Server) sharedFiles(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openShared(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	out, err := agentapi.ViewDir(root, rel)
	answerView(w, out, err)
}

// sharedFile is GET /shared/file: the start of one regular file.
func (s *Server) sharedFile(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openShared(w, r.URL.Query().Get("path"))
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	out, err := agentapi.ViewFile(root, rel, agentapi.MaxSharedBytes)
	answerView(w, out, err)
}

// sharedLog is GET /shared/log: the last commits of the repository in a
// folder directly under the work folder. git would find a repository further
// up too, such as one that keeps the home's dotfiles.
func (s *Server) sharedLog(w http.ResponseWriter, r *http.Request) {
	root, dir, ok := s.openShared(w, r.URL.Query().Get("dir"))
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	if info, err := root.Lstat(filepath.Join(dir, ".git")); err != nil || !info.IsDir() || dir == "." || strings.Contains(dir, "/") {
		http.Error(w, "that folder is not a git repository", http.StatusNotFound)
		return
	}
	repo := "--git-dir=" + filepath.Join(s.Work.Dir, dir, ".git")
	env := append(s.Git.env(), "GIT_OPTIONAL_LOCKS=0")
	if _, err := s.Git.Run(r.Context(), []string{"git", repo, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"}, env, nil); err != nil {
		answerView(w, agentapi.Log{Commits: []agentapi.Commit{}}, nil) // no commit yet
		return
	}
	out, err := s.Git.Run(r.Context(), []string{"git", repo, "log", "-" + strconv.Itoa(agentapi.MaxCommits), "--no-color", "--no-show-signature", "--format=" + agentapi.LogFormat}, env, nil)
	if err != nil {
		http.Error(w, "git could not read that repository", http.StatusBadRequest)
		return
	}
	answerView(w, agentapi.Log{Commits: agentapi.ParseLog(out)}, nil)
}

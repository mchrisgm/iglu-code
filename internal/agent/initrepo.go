package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// DefaultStarter downloads the igloo's starter from GET /internal/starter
// at iglu with the token from the agent's state folder (spec §10.1).
func DefaultStarter(iglu, state string, hc *http.Client) func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) {
		token, err := os.ReadFile(filepath.Join(state, "token")) //nolint:gosec // the agent's own state folder
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, iglu+"/internal/starter", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(io.LimitReader(resp.Body, agentapi.StarterMaxBytes+1))
		switch {
		case err != nil:
			return nil, err
		case resp.StatusCode != http.StatusOK:
			var e struct{ Message string }
			_ = json.Unmarshal(body, &e)
			return nil, fmt.Errorf("the starter was refused: %s", e.Message)
		case len(body) > agentapi.StarterMaxBytes:
			return nil, errors.New("the starter is larger than 20 MB")
		}
		return body, nil
	}
}

// DevOwner is the dev user's uid and gid, which own what init-repo writes.
func DevOwner() (int, int, error) {
	dev, err := user.Lookup("dev")
	if err != nil {
		return 0, 0, err
	}
	uid, err := strconv.Atoi(dev.Uid)
	if err != nil {
		return 0, 0, err
	}
	gid, err := strconv.Atoi(dev.Gid)
	return uid, gid, err
}

// initRepo writes a starter into an empty clone, commits it as the person
// and pushes it, git asking the credential broker as for any push (spec
// §10.1). Files are written through an os.Root, so nothing in the starter
// or in the folder can lead outside the repository.
func (s *Server) initRepo(w http.ResponseWriter, r *http.Request) {
	var req agentapi.InitRepoRequest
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
	if info, err := os.Lstat(dest); err != nil || !info.IsDir() {
		http.Error(w, "the repository is not cloned in "+req.Dir, http.StatusConflict)
		return
	}
	// Opened now, through the home: dev can swap dest for a link while git
	// and the download run, and the starter must not follow it (#332).
	root, err := openBelow(filepath.Dir(s.Git.WorkDir), dest)
	if err != nil {
		http.Error(w, "the repository in "+req.Dir+" cannot be opened", http.StatusConflict)
		return
	}
	defer func() { _ = root.Close() }()
	ctx, cancel := context.WithTimeout(r.Context(), agentapi.CloneTimeout)
	defer cancel()
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + filepath.Dir(s.Git.WorkDir), "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=" + req.AuthorName, "GIT_AUTHOR_EMAIL=" + req.AuthorEmail, "GIT_COMMITTER_NAME=" + req.AuthorName, "GIT_COMMITTER_EMAIL=" + req.AuthorEmail}
	env = append(env, s.Files.proxyEnv()...)
	git := func(args ...string) ([]byte, error) {
		return s.Git.Run(ctx, append([]string{"git", "-C", dest}, args...), env, nil)
	}
	if _, err := git("rev-parse", "--verify", "-q", "HEAD"); err == nil {
		http.Error(w, "the repository already has commits, so the starter is not added", http.StatusConflict)
		return
	}
	if s.Starter == nil {
		http.Error(w, "this agent cannot download starters", http.StatusServiceUnavailable)
		return
	}
	archive, err := s.Starter(ctx)
	if err == nil {
		err = s.unpackStarter(root, archive, req.Values)
	}
	if err != nil {
		slog.Warn("a starter was not written", "event", "agent.starter_failed", "dir", req.Dir, "error", err.Error())
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	for _, step := range [][]string{
		{"symbolic-ref", "HEAD", "refs/heads/" + req.Branch},
		{"add", "-A"},
		{"commit", "-q", "-m", req.Message},
		{"push", "-q", "origin", "refs/heads/" + req.Branch},
	} {
		if out, err := git(step...); err != nil {
			reason := lastLine(out, "")
			slog.Warn("the starter commit failed", "event", "agent.starter_failed", "dir", req.Dir, "step", step[0], "git", reason)
			http.Error(w, "git "+step[0]+": "+reason, http.StatusUnprocessableEntity)
			return
		}
	}
	slog.Info("starter committed and pushed", "event", "agent.starter_pushed", "dir", req.Dir)
	w.WriteHeader(http.StatusNoContent)
}

// unpackStarter writes the gzipped tar's files and folders under root,
// rendering placeholders in names and in text contents. Only plain files
// and folders are taken; anything else, a name leading out of root or into
// .git, an existing file, or a starter past the limits is refused.
func (s *Server) unpackStarter(root *os.Root, archive []byte, values map[string]string) error {
	uid, gid, err := s.Git.Owner()
	if err != nil {
		return err
	}
	zr, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return errors.New("the starter is not a gzipped tar")
	}
	tr := tar.NewReader(zr)
	var total int64
	for files := 0; ; files++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("the starter is not a readable tar")
		}
		if files >= agentapi.StarterMaxFiles {
			return fmt.Errorf("the starter has more than %d files", agentapi.StarterMaxFiles)
		}
		name := path.Clean(strings.TrimPrefix(agentapi.Render(h.Name, values), "./"))
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) || name == ".git" || strings.HasPrefix(name, ".git/") {
			return fmt.Errorf("the starter names a path that cannot be used: %s", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader: // git archive's commit id, not a file
			continue
		case tar.TypeDir:
			if err := mkdirOwned(root, name, uid, gid); err != nil {
				return err
			}
			continue
		case tar.TypeReg:
		default:
			return fmt.Errorf("the starter holds something other than files and folders: %s", h.Name)
		}
		total += h.Size
		if h.Size < 0 || total > agentapi.StarterMaxBytes {
			return errors.New("the starter is larger than 20 MB unpacked")
		}
		body, err := io.ReadAll(io.LimitReader(tr, h.Size))
		if err != nil {
			return errors.New("the starter is not a readable tar")
		}
		if !bytes.ContainsRune(body, 0) {
			body = []byte(agentapi.Render(string(body), values))
		}
		if dir := path.Dir(name); dir != "." {
			if err := mkdirOwned(root, dir, uid, gid); err != nil {
				return err
			}
		}
		mode := os.FileMode(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return fmt.Errorf("the starter's %s cannot be written: %w", name, err)
		}
		_, err = f.Write(body)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = lchown(root, name, uid, gid)
		}
		if err != nil {
			return fmt.Errorf("the starter's %s cannot be written: %w", name, err)
		}
	}
}

// mkdirOwned makes dir and its missing parents under root, owned by the
// dev user.
func mkdirOwned(root *os.Root, dir string, uid, gid int) error {
	parts := strings.Split(dir, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		err := root.Mkdir(p, 0o755)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err == nil {
			err = lchown(root, p, uid, gid)
		}
		if err != nil {
			return fmt.Errorf("the starter's folder %s cannot be made: %w", p, err)
		}
	}
	return nil
}

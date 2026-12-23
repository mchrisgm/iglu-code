package agent

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// home is the dev user's home, the root of the read-only viewer: the work
// folder's parent, so dotfiles are in reach for an investigation.
func (s *Server) home() string { return filepath.Dir(s.Git.WorkDir) }

// openDrives opens the attached drives' folder, which confines a path to the
// drives as openBelow confines it to the home.
func (s *Server) openDrives() (*os.Root, error) {
	return os.OpenRoot(filepath.Join(s.Files.Root, hostapi.DriveMount))
}

// openHome opens the home as an os.Root, which refuses any path that leaves
// it, through ".." or a symbolic link (spec §15.2: read-only, nothing else).
func (s *Server) openHome(w http.ResponseWriter, r *http.Request) (*os.Root, string, bool) {
	rel := path.Clean("/" + r.URL.Query().Get("path"))[1:]
	if rel == "" {
		rel = "."
	}
	if drive, ok := agentapi.DrivePath(rel); ok {
		root, err := s.openDrives()
		if err != nil {
			http.Error(w, "no drive is attached", http.StatusNotFound)
			return nil, "", false
		}
		return root, drive, true
	}
	home := s.home()
	base := home
	if r.URL.Query().Get("root") == "work" { // the Downloads panel's view (spec §16.2)
		home, base = filepath.Dir(s.Work.Dir), s.Work.Dir
	}
	root, err := openBelow(home, base)
	if err != nil {
		http.Error(w, "the home folder cannot be opened", http.StatusNotFound)
		return nil, "", false
	}
	return root, rel, true
}

// files is GET /files: one folder.
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openHome(w, r)
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	out, err := agentapi.ViewDir(root, rel)
	out.Path = named(r, out.Path)
	answerView(w, out, err)
}

// file is GET /file: the start of one regular file.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openHome(w, r)
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	out, err := agentapi.ViewFile(root, rel, agentapi.MaxFileBytes)
	out.Path = named(r, out.Path)
	answerView(w, out, err)
}

// named gives a drive's answer back the path it was asked by.
func named(r *http.Request, rel string) string {
	if asked := path.Clean("/" + r.URL.Query().Get("path"))[1:]; asked != "" {
		if _, ok := agentapi.DrivePath(asked); ok {
			return asked
		}
	}
	return rel
}

func answerView(w http.ResponseWriter, out any, err error) {
	if refused, ok := errors.AsType[*agentapi.Refused](err); ok {
		http.Error(w, refused.Message, refused.Status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func refuseFile(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "there is no such file or folder", http.StatusNotFound)
	case errors.Is(err, fs.ErrPermission):
		http.Error(w, "the agent may not read it", http.StatusForbidden)
	default:
		// os.Root's escape refusal and "not a directory" land here.
		http.Error(w, "that path cannot be read", http.StatusBadRequest)
	}
}

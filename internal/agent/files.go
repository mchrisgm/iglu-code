package agent

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// home is the dev user's home, the root of the read-only viewer: the work
// folder's parent, so dotfiles are in reach for an investigation.
func (s *Server) home() string { return filepath.Dir(s.Git.WorkDir) }

// openHome opens the home as an os.Root, which refuses any path that leaves
// it, through ".." or a symbolic link (spec §15.2: read-only, nothing else).
func (s *Server) openHome(w http.ResponseWriter, r *http.Request) (*os.Root, string, bool) {
	rel := path.Clean("/" + r.URL.Query().Get("path"))[1:]
	if rel == "" {
		rel = "."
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

// files is GET /files: one folder, symbolic links listed and not followed.
func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openHome(w, r)
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(rel)
	if err != nil {
		refuseFile(w, err)
		return
	}
	defer func() { _ = dir.Close() }()
	entries, err := dir.ReadDir(agentapi.MaxEntries + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		refuseFile(w, err)
		return
	}
	out := agentapi.Listing{Path: rel, Entries: []agentapi.FileEntry{}}
	if len(entries) > agentapi.MaxEntries {
		entries, out.Truncated = entries[:agentapi.MaxEntries], true
	}
	for _, e := range entries {
		f := agentapi.FileEntry{Name: e.Name(), Kind: "other"}
		switch t := e.Type(); {
		case t.IsDir():
			f.Kind = "dir"
		case t&fs.ModeSymlink != 0:
			f.Kind = "link"
		case t.IsRegular():
			f.Kind = "file"
		}
		if info, err := e.Info(); err == nil {
			f.Size, f.Modified = info.Size(), info.ModTime().UTC()
		}
		out.Entries = append(out.Entries, f)
	}
	slices.SortFunc(out.Entries, func(a, b agentapi.FileEntry) int { return cmp.Compare(a.Name, b.Name) })
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// file is GET /file: the first MaxFileBytes of a regular file, as text when
// it is UTF-8 without NUL bytes, otherwise only that it is binary.
func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	root, rel, ok := s.openHome(w, r)
	if !ok {
		return
	}
	defer func() { _ = root.Close() }()
	info, err := root.Lstat(rel)
	if err != nil {
		refuseFile(w, err)
		return
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "only regular files can be read", http.StatusBadRequest)
		return
	}
	f, err := root.Open(rel)
	if err != nil {
		refuseFile(w, err)
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, agentapi.MaxFileBytes))
	if err != nil {
		refuseFile(w, err)
		return
	}
	out := agentapi.FileContent{Path: rel, Size: info.Size(), Modified: info.ModTime().UTC(), Truncated: info.Size() > int64(len(data))}
	if out.Truncated { // a cut may split a character
		for i := 1; i < utf8.UTFMax && len(data) > 0 && !utf8.Valid(data); i++ {
			data = data[:len(data)-1]
		}
	}
	if utf8.Valid(data) && !slices.Contains(data, 0) {
		out.Text = string(data)
	} else {
		out.Binary = true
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

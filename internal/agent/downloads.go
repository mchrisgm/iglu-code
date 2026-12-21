package agent

import (
	"archive/tar"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// stage is POST /downloads/stage: the chosen regular files of the work
// folder as a tar, for a download request (spec §16.2). An os.Root at the
// work folder refuses any path that leaves it, through ".." or a link, the
// same confinement as the file viewer (§12.14).
func (s *Server) stage(w http.ResponseWriter, r *http.Request) {
	var req agentapi.StageRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || len(req.Paths) == 0 || len(req.Paths) > agentapi.MaxStagedFiles || req.MaxBytes <= 0 {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	root, err := openBelow(filepath.Dir(s.Work.Dir), s.Work.Dir)
	if err != nil {
		http.Error(w, "the work folder cannot be opened", http.StatusNotFound)
		return
	}
	defer func() { _ = root.Close() }()
	sizes := make([]int64, len(req.Paths))
	var total int64
	seen := map[string]bool{}
	for i, p := range req.Paths {
		name := path.Clean("/" + p)[1:]
		if name == "" || seen[name] {
			http.Error(w, "each file is named once", http.StatusBadRequest)
			return
		}
		seen[name], req.Paths[i] = true, name
		info, err := root.Lstat(name)
		if err != nil {
			refuseFile(w, err)
			return
		}
		if !info.Mode().IsRegular() {
			http.Error(w, name+" is not a file. Choose files, not folders or links.", http.StatusUnprocessableEntity)
			return
		}
		sizes[i], total = info.Size(), total+info.Size()
	}
	if total > req.MaxBytes {
		http.Error(w, fmt.Sprintf("The files come to more than %d MB.", req.MaxBytes>>20), agentapi.SnapshotTooLarge)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	tw := tar.NewWriter(w)
	for i, name := range req.Paths {
		if err := copyIn(tw, root, name, sizes[i]); err != nil {
			slog.Error("download files could not be staged", "event", "agent.stage_failed", "error", err.Error())
			panic(http.ErrAbortHandler) // the status is sent: a cut stream is how Iglu learns
		}
	}
	if err := tw.Close(); err != nil {
		panic(http.ErrAbortHandler)
	}
}

package agent

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
)

// runSetup is POST /run-setup (spec §11.1): it starts one step of a clone's
// own file, as a job is started. The command comes from the bytes whose
// SHA-256 was compared, so nothing can change it in between.
func (s *Server) runSetup(w http.ResponseWriter, r *http.Request) {
	var req agentapi.SetupStep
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
	if !slices.Contains(repoconfig.Files, req.File) {
		http.Error(w, "setup steps are read from .iglu.yml or devcontainer.json only", http.StatusBadRequest)
		return
	}
	step, err := s.setupStep(req)
	if err == nil {
		err = s.Jobs.start(agentapi.JobStart{ID: req.ID, Argv: step.Run, Workdir: agentapi.JobWork + "/" + req.Dir,
			TimeoutSeconds: step.TimeoutMinutes * 60, MemoryBytes: req.MemoryBytes})
	}
	if no, ok := errors.AsType[*agentapi.Refused](err); ok {
		http.Error(w, no.Message, no.Status)
		return
	}
	if err != nil {
		slog.Error("a setup step was not started", "run_id", req.ID, "error", err.Error())
		http.Error(w, "the setup step was not started", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setupStep(req agentapi.SetupStep) (repoconfig.Step, error) {
	no := func(message string) (repoconfig.Step, error) {
		return repoconfig.Step{}, &agentapi.Refused{Status: http.StatusConflict, Message: message}
	}
	where := path.Join(req.Dir, req.File)
	data, err := s.readWork(where, repoconfig.MaxBytes)
	if err != nil {
		return no("there is no " + where + " in the work folder")
	}
	if repoconfig.Digest(data) != req.SHA256 {
		return no(where + " is not the file Iglu checked")
	}
	read := repoconfig.Parse(req.File, data)
	if len(read.Errors) > 0 || req.Step >= len(read.Config.Setup) {
		return no(where + " has no such step") // Iglu, or this agent, is older than the other
	}
	return read.Config.Setup[req.Step], nil
}

// readWork reads a file of the work folder, up to one byte past most,
// whatever dev has put in its place.
func (s *Server) readWork(name string, most int64) ([]byte, error) {
	work, err := openBelow(filepath.Join(s.Files.Root, devHome), filepath.Join(s.Files.Root, agentapi.JobWork))
	if err != nil {
		return nil, err
	}
	defer func() { _ = work.Close() }()
	f, err := regular(work.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, most+1))
}

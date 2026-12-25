package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// This file has what an assistant needs that works as the igloo's owner
// (extension spec §53). Its commands run as jobs do, each in a unit of its
// own as dev; its files are written as dev could write them.

// DefaultAssisted runs the commands of assistants, and has log record them
// while command audit is on. m runs them in a Windows igloo, and is nil in a Linux one.
func DefaultAssisted(state string, log *Commands, m Machine) *Jobs {
	j := WindowsJobs("", state, nil, m)
	j.State, j.Keep = filepath.Join(state, "commands.json"), true
	j.Report = func(_ context.Context, e agentapi.JobEvent) (int, error) {
		j.mu.Lock()
		r := j.runs[e.Run]
		j.mu.Unlock()
		if e.Event == agentapi.JobEnded && r != nil {
			code := 128 + int(syscall.SIGTERM) // it was stopped
			if e.ExitCode != nil {
				code = *e.ExitCode
			}
			log.ran(r.StartedAt, onDisk("/", r.Workdir), agentapi.CommandLine(r.Argv), code)
		}
		return http.StatusNoContent, nil
	}
	return j
}

// startCommand is POST /commands/start.
func (s *Server) startCommand(w http.ResponseWriter, r *http.Request) { startRun(w, r, s.Assisted) }

// stopCommand is POST /commands/{id}/cancel.
func (s *Server) stopCommand(w http.ResponseWriter, r *http.Request) {
	s.Assisted.cancel(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// commandState is GET /commands/{id}.
func (s *Server) commandState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	from, err := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
	if err != nil || from < 0 {
		http.Error(w, "from is a number of bytes", http.StatusBadRequest)
		return
	}
	s.Assisted.mu.Lock()
	run, ok := s.Assisted.runs[id]
	out := agentapi.CommandState{Running: true}
	if ok && run.Ended != nil { // looked at before the output, which is then all there
		out = agentapi.CommandState{Result: run.Ended.Result, ExitCode: run.Ended.ExitCode, Reason: run.Ended.Reason}
	}
	s.Assisted.mu.Unlock()
	if !ok {
		http.Error(w, "there is no such command", http.StatusNotFound)
		return
	}
	f, err := s.Assisted.openLog(id)
	if err != nil { // dev may remove it
		http.Error(w, "the output of that command is gone", http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	text, at, err := lastOf(f, from, agentapi.MaxCommandOutput)
	if err != nil {
		http.Error(w, "the output cannot be read", http.StatusInternalServerError)
		return
	}
	if out.Running && len(text) < agentapi.MaxCommandOutput/2 { // half a line could hold half a secret
		text = text[:strings.LastIndexByte(text, '\n')+1]
	}
	out.Next, out.LeftOut = at+int64(len(text)), max(0, at-from)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		lines[i] = line[strings.LastIndexByte(line, '\r')+1:] // a progress bar writes over itself
	}
	out.Output = masker(s.secretValues())(strings.Join(lines, "\n"))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// changeFile is POST /file.
func (s *Server) changeFile(w http.ResponseWriter, r *http.Request) {
	var req agentapi.FileChange
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*agentapi.MaxChangedFile)) // JSON can take six bytes for one
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := req.Check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := changeIn(s.Files.Root, req)
	if err != nil {
		if _, ok := errors.AsType[*agentapi.Refused](err); !ok {
			slog.Error("a file was not changed", "error", err.Error())
			err = &agentapi.Refused{Status: http.StatusInternalServerError, Message: "the file was not changed"}
		}
	}
	answerView(w, out, err)
}

func refuseChange(status int, format string, a ...any) error {
	return &agentapi.Refused{Status: status, Message: fmt.Sprintf(format, a...)}
}

// notChanged says in the system's own words why a file was not changed, such as a full
// disk, or in Windows a program that has it open.
func notChanged(name string, err error) error {
	why := err
	if no, ok := errors.AsType[*fs.PathError](err); ok { // os.Root's, for a name with a colon in Windows
		why = no.Err
	}
	if no, ok := errors.AsType[syscall.Errno](err); ok {
		why = no
	}
	return refuseChange(http.StatusConflict, "%s was not changed: %s", name, why)
}

// changeIn makes a change to a file of dev's. The agent is root, so it checks
// what the kernel would check for dev: the folder and the file must be dev's.
// All of a Windows igloo's home is its user's.
func changeIn(root string, c agentapi.FileChange) (agentapi.FileChanged, error) {
	uid, gid, err := homeOwner(root)
	if err != nil {
		return agentapi.FileChanged{}, err
	}
	home, err := openHome(root)
	if err != nil {
		return agentapi.FileChanged{}, err
	}
	defer func() { _ = home.Close() }()
	folder, err := devFolder(home, path.Dir(c.Path), c.Old == "", uid, gid)
	if err != nil {
		return agentapi.FileChanged{}, err
	}
	defer func() { _ = folder.Close() }()

	name, text, mode, replaced := path.Base(c.Path), c.New, fs.FileMode(0o644), 0
	info, err := folder.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if c.Old != "" {
			return agentapi.FileChanged{}, refuseChange(http.StatusNotFound, "there is no file %s", c.Path)
		}
	case err != nil:
		return agentapi.FileChanged{}, notChanged(c.Path, err)
	case info.Mode()&fs.ModeSymlink != 0:
		return agentapi.FileChanged{}, refuseChange(http.StatusConflict, "%s is a link; change the file it leads to", c.Path)
	case !info.Mode().IsRegular():
		return agentapi.FileChanged{}, refuseChange(http.StatusConflict, "%s is not a file", c.Path)
	default:
		if owner, _, ok := ownerOf(info); !ok || owner != uid {
			return agentapi.FileChanged{}, refuseChange(http.StatusForbidden, "%s belongs to the system, not to dev", c.Path)
		}
		mode = info.Mode().Perm()
	}
	if c.Old != "" {
		have, err := textIn(folder, name)
		if err != nil {
			return agentapi.FileChanged{}, err
		}
		replaced = strings.Count(have, c.Old)
		switch {
		case replaced == 0:
			return agentapi.FileChanged{}, refuseChange(http.StatusConflict, "the old text is not in %s; read the file again", c.Path)
		case replaced > 1 && !c.All:
			return agentapi.FileChanged{}, refuseChange(http.StatusConflict, "the old text is in %s %d times; give more of the text around it, or replace all", c.Path, replaced)
		}
		if text = strings.ReplaceAll(have, c.Old, c.New); len(text) > 2*agentapi.MaxChangedFile {
			return agentapi.FileChanged{}, refuseChange(http.StatusRequestEntityTooLarge, "%s would be over 1 MB", c.Path)
		}
	}
	if err := putIn(folder, name, []byte(text), mode, uid, gid); err != nil {
		return agentapi.FileChanged{}, notChanged(c.Path, err)
	}
	return agentapi.FileChanged{Path: c.Path, Size: int64(len(text)), Replaced: replaced}, nil
}

func textIn(folder *os.Root, name string) (string, error) {
	f, err := regular(folder.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, agentapi.MaxChangedFile+1))
	switch {
	case err != nil:
		return "", err
	case len(raw) > agentapi.MaxChangedFile:
		return "", refuseChange(http.StatusRequestEntityTooLarge, "the file is over 512 KB; change it with a command")
	case !utf8.Valid(raw):
		return "", refuseChange(http.StatusConflict, "the file is not text")
	}
	return string(raw), nil
}

// devFolder opens a folder of dev's below home, and with missing makes the
// folders on the way that are not there. Links are followed only inside home.
func devFolder(home *os.Root, dir string, missing bool, uid, gid int) (*os.Root, error) {
	at, err := home.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) && missing && dir != "." {
		above, err := devFolder(home, path.Dir(dir), true, uid, gid)
		if err != nil {
			return nil, err
		}
		defer func() { _ = above.Close() }()
		name := path.Base(dir)
		if err := above.Mkdir(name, 0o755); err != nil { //nolint:gosec // dev's own folder, as mkdir makes it
			return nil, refuseChange(http.StatusConflict, "the folder %s cannot be made", dir)
		}
		if err := lchown(above, name, uid, gid); err != nil {
			return nil, err
		}
		return above.OpenRoot(name)
	}
	if err != nil {
		return nil, refuseChange(http.StatusNotFound, "there is no folder %s in the home folder", dir)
	}
	info, err := at.Stat(".")
	if err == nil {
		if owner, _, ok := ownerOf(info); ok && owner == uid {
			return at, nil
		}
		err = refuseChange(http.StatusForbidden, "the folder %s belongs to the system, not to dev", dir)
	}
	_ = at.Close()
	return nil, err
}

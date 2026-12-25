package agent

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// editorState is what Iglu last sent for in-igloo clients, and when one of
// them last said someone is working (spec §12.20).
type editorState struct {
	sync.Mutex
	info *agentapi.EditorInfo
	kept time.Time
}

func (s *Server) setEditor(w http.ResponseWriter, r *http.Request) {
	var info agentapi.EditorInfo
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&info); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	s.editor.Lock()
	s.editor.info = &info
	s.editor.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// editorHash names the editor information held, for GET /status.
func (s *Server) editorHash() string {
	s.editor.Lock()
	defer s.editor.Unlock()
	if s.editor.info == nil {
		return ""
	}
	return agentapi.EditorHash(*s.editor.info)
}

// keptWorking is when an editor last said someone is working, for GET /status.
func (s *Server) keptWorking() *time.Time {
	s.editor.Lock()
	defer s.editor.Unlock()
	if s.editor.kept.IsZero() {
		return nil
	}
	t := s.editor.kept
	return &t
}

// Socket returns the routes of the local socket for in-igloo clients
// (spec §12.20). Everything on it reads, a connection test included, except
// Keep working, which only counts as activity, and a tutorial step, which
// only records progress. Actions with side effects go through Iglu deep
// links in the browser, never through here.
func (s *Server) Socket() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/igloo", func(w http.ResponseWriter, _ *http.Request) {
		s.editor.Lock()
		info := s.editor.info
		s.editor.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if info == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"not_ready","message":"Iglu has not told this igloo about itself yet."}` + "\n"))
			return
		}
		out := *info
		out.Fallbacks = s.fallbacks()
		out.Ports = s.hostablePorts()
		if s.patching.Load() > 0 {
			out.Status = "patching"
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	// The owner's editor asks this every few seconds (deploy/template/collab/room.js).
	mux.HandleFunc("GET /v1/collab", func(w http.ResponseWriter, r *http.Request) {
		window, _ := strconv.ParseInt(r.URL.Query().Get("window"), 10, 64)
		answer(w, map[string]any{"share": s.Guests.shares(window, s.Now())})
	})
	mux.HandleFunc("POST /v1/data-credential", s.dataCredential)
	mux.HandleFunc("POST /v1/data-test", s.socketDataTest)
	mux.HandleFunc("POST /v1/tutorial-event", s.tutorialEvent)
	mux.HandleFunc("POST /v1/keep-working", func(w http.ResponseWriter, _ *http.Request) {
		s.editor.Lock()
		s.editor.kept = s.Now()
		s.editor.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// hostablePorts are the ports a site could be hosted on that something
// listens on now, with the process, as the web's Hosting tab lists them
// (spec §12.20). They are read live, so they never wait for Iglu.
func (s *Server) hostablePorts() []agentapi.EditorPort {
	out := []agentapi.EditorPort{}
	if s.Windows != nil {
		return out // no sites are hosted from a Windows igloo
	}
	for _, l := range s.listeners() { // sorted by port; one row for each
		if agentapi.Hostable(l.Port) && (len(out) == 0 || out[len(out)-1].Port != l.Port) {
			out = append(out, agentapi.EditorPort{Port: l.Port, Process: l.Process})
		} else if n := len(out); n > 0 && out[n-1].Port == l.Port && out[n-1].Process == "" {
			out[n-1].Process = l.Process
		}
	}
	return out
}

// ListenSocket makes the socket at path, mode 0660 and group gid, so only
// root and that group (dev) can connect. A socket left from an earlier run
// is replaced.
func ListenSocket(path string, gid int) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // the folder is listed by everyone; the socket's mode guards it
		return nil, err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chown(path, -1, gid); err != nil {
		_ = l.Close()
		return nil, err
	}
	if err := os.Chmod(path, 0o660); err != nil { //nolint:gosec // spec §12.20: the dev group reads the socket
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// pinNote is a line Git.overrides writes in .mise.local.toml.
var pinNote = regexp.MustCompile(`^# (\S+) (\S+) is pinned; (\S+) is used\.$`)

// fallbacks reads back what the agent itself wrote for each repository whose
// pin is not allowed (spec §12.22): .mise.local.toml, and for R, .NET and Rust the
// selection under Runtimes.Pins.
func (s *Server) fallbacks() []agentapi.EditorFallback {
	var out []agentapi.EditorFallback
	root, err := openBelow(filepath.Dir(s.Git.WorkDir), s.Git.WorkDir)
	if err != nil {
		return out // no work folder yet
	}
	defer func() { _ = root.Close() }()
	for _, dir := range names(root) {
		if !agentapi.ValidDir(dir) {
			continue
		}
		if repo, err := root.OpenRoot(dir); err == nil {
			if text, ok := readSmall(repo, ".mise.local.toml"); ok && strings.HasPrefix(text, "# Written by Iglu") {
				for _, line := range strings.Split(text, "\n") {
					if m := pinNote.FindStringSubmatch(line); m != nil {
						out = append(out, agentapi.EditorFallback{Dir: dir, Lang: m[1], Pinned: m[2], Used: m[3]})
					}
				}
			}
			_ = repo.Close()
		}
		for _, lang := range []string{"dotnet", "r", "rust"} {
			raw, err := os.ReadFile(filepath.Join(s.Runtimes.Pins, dir, lang)) //nolint:gosec // the agent's own file
			if f := strings.Split(string(raw), "\n"); err == nil && len(f) > 1 && f[1] != "" {
				out = append(out, agentapi.EditorFallback{Dir: dir, Lang: lang, Pinned: f[1], Used: f[0]})
			}
		}
	}
	return out
}

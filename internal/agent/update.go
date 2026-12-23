package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// Updater is how the agent replaces itself (spec §15.4).
type Updater struct {
	release.Program
	// Fetch downloads a program from Iglu by its SHA-256.
	Fetch func(ctx context.Context, sum string) (io.ReadCloser, error)
	// Leave ends this agent once it has answered; systemd starts the new one.
	Leave func()
}

// cutShort says whether a restart of the agent would spoil a call, such as a
// clone or a security upgrade. Tunnels and SSH connections stay open as long as
// somebody works, and connect again by themselves.
func cutShort(r *http.Request) bool {
	switch r.URL.Path {
	case "/work-archive":
		return true
	case "/agent/update", "/heartbeat", "/tunnel", "/collab/connect", "/ssh/session":
		return false
	}
	return r.Method == http.MethodPost
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	var up agentapi.Update
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&up); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	f := up.File
	err := s.Update.Check(f) // before anything is fetched
	if err == nil {
		err = s.Update.checkClients(f, up.Clients)
	}
	if err != nil {
		s.refuseUpdate(w, f, err)
		return
	}
	if !s.changing.TryLock() {
		http.Error(w, "the agent is busy with something a restart would cut short", http.StatusConflict)
		return
	}
	leaving := false
	defer func() {
		if !leaving { // else nothing more may start here
			s.changing.Unlock()
		}
	}()
	// First, for with a new agent in place this update is not tried again.
	if err := s.installClients(r.Context(), up.Clients); err != nil {
		slog.Error("the editor extensions were not updated", "event", "agent.clients_failed", "version", f.Version, "error", err.Error())
		http.Error(w, "the editor extensions could not be installed: "+err.Error(), http.StatusFailedDependency)
		return
	}
	body, err := s.Update.Fetch(r.Context(), f.SHA256)
	if err != nil {
		http.Error(w, "the new agent cannot be fetched: "+err.Error(), http.StatusFailedDependency)
		return
	}
	defer func() { _ = body.Close() }()
	if err := s.Update.Install(r.Context(), f, body, fmt.Sprintf("127.0.0.1:%d", agentapi.Port)); err != nil {
		s.refuseUpdate(w, f, err)
		return
	}
	slog.Info("a new agent is in place; it starts now", "event", "agent.updated", "from", s.Version, "to", f.Version)
	leaving = true
	w.WriteHeader(http.StatusNoContent)
	s.Update.Leave()
}

func (s *Server) refuseUpdate(w http.ResponseWriter, f release.File, err error) {
	slog.Error("a new agent was not taken", "event", "agent.update_refused", "version", f.Version, "error", err.Error())
	var refused *release.Refused
	if errors.As(err, &refused) {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	// A 4xx, for only their text reaches the admin.
	http.Error(w, "the new agent could not be put in place: "+err.Error(), http.StatusFailedDependency)
}

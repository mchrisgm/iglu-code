package agent

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// rotate is POST /rotate (spec §12.3: tokens are rotated on every resume).
// It keeps the new agent token, then the new control token's hash, and from
// its answer on accepts only the new control token. Iglu sends it over the
// channel the old token authenticated.
func (s *Server) rotate(w http.ResponseWriter, r *http.Request) {
	var creds agentapi.Credentials
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&creds); err != nil || len(creds.Token) < 32 || len(creds.Control) < 32 {
		http.Error(w, "both tokens are needed", http.StatusBadRequest)
		return
	}
	s.control.Lock()
	defer s.control.Unlock()
	if s.Dir == "" {
		http.Error(w, "the agent has no state directory", http.StatusInternalServerError)
		return
	}
	hash := agentapi.Hash(creds.Control)
	// The same order as enrolment: a crash between the two leaves the old
	// control hash, so Iglu's retry with the old token still gets in.
	if err := writeFile(filepath.Join(s.Dir, "token"), []byte(creds.Token)); err != nil {
		slog.Error("the new agent token was not saved", "err", err)
		http.Error(w, "not saved", http.StatusInternalServerError)
		return
	}
	if err := writeFile(filepath.Join(s.Dir, "control.sha256"), hash); err != nil {
		slog.Error("the new control hash was not saved", "err", err)
		http.Error(w, "not saved", http.StatusInternalServerError)
		return
	}
	s.ControlHash = hash
	slog.Info("the agent's tokens were rotated")
	w.WriteHeader(http.StatusNoContent)
}

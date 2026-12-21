package agent

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// prevControlFile holds the control hash from before the last rotation.
const prevControlFile = "control.prev.sha256"

// rotate is POST /rotate (spec §12.3: tokens are rotated on every resume).
// It keeps the new agent token, then the new control token's hash. The old
// control token works until the new one is used, so an answer Iglu never had
// does not lock it out. Iglu sends it over the channel the old token
// authenticated.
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
	// With an old hash still held, this call was made with it (the current
	// one would have ended it), so it is the one Iglu has: keep it.
	if s.prevHash == nil {
		if err := writeFile(filepath.Join(s.Dir, prevControlFile), s.ControlHash); err != nil {
			slog.Error("the old control hash was not kept", "err", err)
			http.Error(w, "not saved", http.StatusInternalServerError)
			return
		}
		s.prevHash = s.ControlHash
	}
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

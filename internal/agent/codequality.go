package agent

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Code-quality files in the CodeQuality folder (spec §12.21). The commit
// hook dispatcher (deploy/template/iglu-hooks/pre-commit) reads them.
const (
	hooksConfig  = "pre-commit-config.yaml"
	hooksMode    = "mode"
	hooksFixes   = "fixes"
	hooksHashTag = "hash"
)

func (s *Server) applyHooks(w http.ResponseWriter, r *http.Request) {
	var req agentapi.HooksRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<18))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || !slices.Contains(agentapi.CodeQualityModes, req.Mode) {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := s.writeHooks(req); err != nil {
		slog.Error("the code-quality checks were not written", "error", err.Error())
		http.Error(w, "the code-quality checks were not written", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeHooks replaces the firm's checks. The mode goes last but one, so a
// dispatcher reading midway sees the old mode with new files at worst; the
// hash goes last, so a failed write is sent again.
func (s *Server) writeHooks(req agentapi.HooksRequest) error {
	if err := os.MkdirAll(s.CodeQuality, 0o755); err != nil { //nolint:gosec // read by every user's commit hook
		return err
	}
	for _, f := range []struct{ name, text string }{
		{hooksConfig, req.PreCommitConfig}, {"ruff.toml", req.RuffTOML}, {"prettierrc.json", req.Prettierrc},
		{hooksFixes, req.Fixes}, {hooksMode, req.Mode + "\n"}, {hooksHashTag, agentapi.HooksHash(req) + "\n"},
	} {
		if err := writeReplace(filepath.Join(s.CodeQuality, f.name), f.text); err != nil {
			return err
		}
	}
	return nil
}

// hooksHash is the hash of the checks last written, for GET /status.
func (s *Server) hooksHash() string {
	if s.CodeQuality == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(s.CodeQuality, hooksHashTag)) //nolint:gosec // the agent's own folder
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

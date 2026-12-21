package agent

import (
	"bufio"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	if err := dec.Decode(&req); err != nil || !slices.Contains(agentapi.CodeQualityModes, req.Mode) || !slices.Contains(agentapi.SecretModes, req.SecretMode) {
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
		{hooksFixes, req.Fixes}, {"gitleaks.toml", req.SecretRules},
		{hooksMode, req.Mode + "\n"}, {"secret-mode", req.SecretMode + "\n"}, {hooksHashTag, agentapi.HooksHash(req) + "\n"},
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

// hookBlocksTail is how much of the end of the spool is read: far more than
// HookBlockDays of blocks, and a bound on a file the dev user can write.
const hookBlocksTail = 64 << 10

// hookBlocks counts the blocked commits noted in the spool by UTC day, for
// the last HookBlockDays days (spec §12.21 weekly report). Lines that are
// not timestamps are skipped: the dev user can write the file.
func (s *Server) hookBlocks() map[string]int {
	if s.HooksSpool == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(s.HooksSpool, "blocks")) //nolint:gosec // a fixed file in the spool
	if err != nil {
		return nil
	}
	defer f.Close() //nolint:errcheck // read only
	if fi, err := f.Stat(); err == nil && fi.Size() > hookBlocksTail {
		if _, err := f.Seek(-hookBlocksTail, io.SeekEnd); err != nil {
			return nil
		}
	}
	oldest := s.Now().UTC().AddDate(0, 0, -(agentapi.HookBlockDays - 1)).Format(time.DateOnly)
	out := map[string]int{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(lines.Text()))
		if day := at.UTC().Format(time.DateOnly); err == nil && day >= oldest {
			out[day]++
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

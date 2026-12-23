package hostd

import (
	"encoding/json"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/scripts"
)

// storageEncryptionCheck says whether the named storages and the drive folder
// are encrypted (spec §18). It runs the script operators run by hand, which
// is part of this program, so the two never differ.
func (s *Server) storageEncryptionCheck(w http.ResponseWriter, r *http.Request) {
	var c hostapi.EncryptionCheck
	if !decode(w, r, &c) {
		return
	}
	if err := c.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	args := []string{"-c", scripts.CheckStorageEncryption, "check-storage-encryption"}
	for _, id := range c.Storages {
		args = append(args, "--storage", id)
	}
	out, err := s.Output(r.Context(), "/bin/sh", append(args, "--path", hostapi.DrivesRoot)...)
	var report hostapi.EncryptionReport
	if err == nil {
		err = json.Unmarshal(out, &report)
	}
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the storage encryption check failed: "+err.Error())
		return
	}
	done(r, "storages", len(report.Storages))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(report)
}

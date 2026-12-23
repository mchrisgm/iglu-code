package hostd

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

func (s *Server) version(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hostapi.Running{Version: s.Update.Version})
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	var f release.File
	about, err := base64.StdEncoding.DecodeString(r.Header.Get(hostapi.ReleaseHeader))
	if err == nil {
		err = json.Unmarshal(about, &f)
	}
	if err != nil {
		refuse(w, r, http.StatusBadRequest, "the request does not say which program it brings")
		return
	}
	// The other actions have half a minute for their few bytes.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(hostapi.UpdateTimeout))
	err = s.Update.Install(r.Context(), f, r.Body, s.Addr)
	var refused *release.Refused
	switch {
	case errors.As(err, &refused):
		refuse(w, r, http.StatusUnprocessableEntity, err.Error())
		return
	case err != nil:
		slog.Error("the new iglu-hostd could not be put in place", "error", err.Error())
		http.Error(w, "the new iglu-hostd could not be put in place", http.StatusInternalServerError)
		return
	}
	done(r, "from", s.Update.Version, "to", f.Version)
	w.WriteHeader(http.StatusNoContent)
	s.Leave()
}

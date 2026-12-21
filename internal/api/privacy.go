package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/privacy"
)

var noPerson = ErrorJSONResponse{Error: "not_found", Message: "There is no person with that id."}

// ExportPersonalData answers a subject access request with a person's
// bundle (spec §21.1). The export is audited before it is sent.
func (s *Server) ExportPersonalData(ctx context.Context, request ExportPersonalDataRequestObject) (ExportPersonalDataResponseObject, error) {
	id := request.User.String()
	x, err := s.privacy.Collect(ctx, id, false)
	if errors.Is(err, privacy.ErrNoPerson) {
		return ExportPersonalData404JSONResponse(noPerson), nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "privacy.export", TargetType: "user", TargetID: id, Outcome: audit.Success,
		Details: map[string]any{"audit_events": len(x.AuditEvents)}})
	return zipDownload{name: "iglu-personal-data-" + id[:8] + "-" + time.Now().UTC().Format("20060102") + ".zip", export: x}, nil
}

// zipDownload writes a bundle as a zip to save.
type zipDownload struct {
	name   string
	export privacy.Export
}

func (z zipDownload) VisitExportPersonalDataResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Disposition", `attachment; filename="`+z.name+`"`)
	w.Header().Set("Content-Type", "application/zip")
	w.WriteHeader(http.StatusOK)
	return privacy.WriteZip(w, z.export)
}

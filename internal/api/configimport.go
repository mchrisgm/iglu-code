package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// maxBundleBytes is the largest configuration bundle an import accepts.
const maxBundleBytes = 64 << 20

// ValidateConfigImport is an import's dry run (spec §13.4): it reads the
// bundle and says what importing it would do, changing nothing but the
// record of the upload.
func (s *Server) ValidateConfigImport(ctx context.Context, request ValidateConfigImportRequestObject) (ValidateConfigImportResponseObject, error) {
	session, _ := currentSession(ctx)
	bundle, err := io.ReadAll(request.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refused{status: http.StatusRequestEntityTooLarge, body: Error{Error: "too_large", Message: "A bundle can be at most 64 MB."}}, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := s.export.Validate(ctx, bundle, session.UserID)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "config.import_validate", Outcome: audit.Success, Details: map[string]any{
		"import_id": v.ID, "signature": v.Signature, "schema_version": v.Manifest.SchemaVersion, "counts": v.Manifest.Counts,
		"problems": len(v.Problems), "mappings": len(v.Mappings)}})
	var out ImportValidation
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &out)
	}
	return ValidateConfigImport200JSONResponse(out), err
}

func (r refused) VisitValidateConfigImportResponse(w http.ResponseWriter) error { return r.write(w) }

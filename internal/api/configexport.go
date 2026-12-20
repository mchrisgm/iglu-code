package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
)

// ExportConfig answers with a signed configuration bundle (spec §13.4).
func (s *Server) ExportConfig(ctx context.Context, request ExportConfigRequestObject) (ExportConfigResponseObject, error) {
	session, _ := currentSession(ctx)
	p := request.Params
	sel := configio.Selection{}
	if p.Settings != nil {
		sel.Settings = *p.Settings
	}
	if p.Kinds != nil {
		for _, k := range *p.Kinds {
			sel.Kinds = append(sel.Kinds, string(k))
		}
	}
	if p.GroupMembers != nil {
		sel.GroupMembers = *p.GroupMembers
	}
	if p.PolicyVersions != nil {
		sel.PolicyVersions = string(*p.PolicyVersions)
	}
	format := "yaml"
	if p.Format != nil {
		format = string(*p.Format)
	}
	bundle, m, err := s.export.Export(ctx, sel, format, configio.Person{Name: session.DisplayName, UPN: session.Email})
	var problem *configio.Problem
	if errors.As(err, &problem) {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: problem.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(bundle)
	s.record(ctx, audit.Event{Action: "config.export", Outcome: audit.Success, Details: map[string]any{
		"selection": m.Selection, "format": format, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID}})
	name := `attachment; filename="iglu-config-` + m.ExportedAt.Format("20060102-150405") + `.zip"`
	return ExportConfig200ApplicationzipResponse{Body: bytes.NewReader(bundle), ContentLength: int64(len(bundle)),
		Headers: ExportConfig200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (r refused) VisitExportConfigResponse(w http.ResponseWriter) error { return r.write(w) }

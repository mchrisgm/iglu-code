package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ExportConfig answers with a signed configuration bundle (spec §13.4).
func (s *Server) ExportConfig(ctx context.Context, request ExportConfigRequestObject) (ExportConfigResponseObject, error) {
	session, _ := currentSession(ctx)
	p := request.Body
	if p == nil {
		p = &ExportSelection{}
	}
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
	if p.StarterPacks != nil {
		sel.StarterPacks = *p.StarterPacks
	}
	if p.PolicyVersions != nil {
		sel.PolicyVersions = string(*p.PolicyVersions)
	}
	format := "yaml"
	if p.Format != nil {
		format = string(*p.Format)
	}
	within, scope, err := s.exportScope(ctx, session)
	if err != nil {
		return nil, err
	}
	bundle, m, err := s.export.Export(ctx, sel, format, configio.Person{Name: session.DisplayName, UPN: session.Email}, within)
	if r, ok := exportRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(bundle)
	if err := s.export.Record(ctx, m, scope, hex.EncodeToString(sum[:]), session.UserID, ""); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "config.export", Outcome: audit.Success, Details: map[string]any{
		"selection": m.Selection, "scope": scope, "format": format, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID}})
	name := `attachment; filename="iglu-config-` + m.ExportedAt.Format("20060102-150405") + `.zip"`
	return ExportConfig200ApplicationzipResponse{Body: bytes.NewReader(bundle), ContentLength: int64(len(bundle)),
		Headers: ExportConfig200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (r refused) VisitExportConfigResponse(w http.ResponseWriter) error { return r.write(w) }

// objectFile is one exported object, as a file to save.
type objectFile struct {
	format, name string
	body         []byte
}

func (f objectFile) write(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/"+f.format)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(f.body)
	return err
}

// exportScope is nil for someone holding config.export for the whole
// organisation, else whether their scope covers a part of it (spec §13.4:
// scoped admins export only objects inside their scope); and that scope, as
// config_exports keeps it.
func (s *Server) exportScope(ctx context.Context, session identity.Session) (configio.Within, any, error) {
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, nil, err
	}
	everywhere, centres, groups := held.Reach("config.export")
	if everywhere {
		return nil, map[string]string{"type": "global"}, nil
	}
	within := func(on roles.Resource) bool { return held.Authorize("config.export", on).Allowed }
	return within, map[string]any{"type": "scoped", "cost_centres": centres, "groups": groups}, nil
}

func exportRefusal(err error) (refused, bool) {
	var problem *configio.Problem
	var outside *configio.Outside
	switch {
	case errors.Is(err, configio.ErrNoObject):
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such object to export."}}, true
	case errors.As(err, &problem):
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: problem.Message}}, true
	case errors.As(err, &outside):
		return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: outside.Message}}, true
	}
	return refused{}, false
}

// ExportIglooSettings answers with one igloo's configuration as a file
// (spec §13.4), to whoever may see the igloo.
func (s *Server) ExportIglooSettings(ctx context.Context, request ExportIglooSettingsRequestObject) (ExportIglooSettingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ExportIglooSettings401JSONResponse{unauthenticated}, nil
	}
	_, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return ExportIglooSettings404JSONResponse(noIgloo.body), nil
	}
	format := "yaml"
	if request.Params.Format != nil {
		format = string(*request.Params.Format)
	}
	name, body, err := s.export.IglooSettings(ctx, request.Id.String(), format)
	if r, ok := exportRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "igloo.export_settings", Outcome: audit.Success, Details: map[string]any{
		"igloo_id": request.Id.String(), "format": format, "sha256": hashOf(body)}})
	return objectFile{format: format, name: name, body: body}, nil
}

// ExportMyConfiguration answers with a signed bundle of the caller's igloo
// configurations and presets (spec §13.4).
func (s *Server) ExportMyConfiguration(ctx context.Context, request ExportMyConfigurationRequestObject) (ExportMyConfigurationResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ExportMyConfiguration401JSONResponse{unauthenticated}, nil
	}
	format := "yaml"
	if request.Params.Format != nil {
		format = string(*request.Params.Format)
	}
	bundle, m, err := s.export.Personal(ctx, session.UserID, format, configio.Person{Name: session.DisplayName, UPN: session.Email})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(bundle)
	if err := s.export.Record(ctx, m, map[string]string{"type": "personal", "owner": session.Email}, hex.EncodeToString(sum[:]), session.UserID, ""); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "config.export_personal", Outcome: audit.Success, Details: map[string]any{
		"format": format, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID}})
	name := `attachment; filename="iglu-my-config-` + m.ExportedAt.Format("20060102-150405") + `.zip"`
	return ExportMyConfiguration200ApplicationzipResponse{Body: bytes.NewReader(bundle), ContentLength: int64(len(bundle)),
		Headers: ExportMyConfiguration200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (f objectFile) VisitExportProjectResponse(w http.ResponseWriter) error { return f.write(w) }

func (f objectFile) VisitExportIglooSettingsResponse(w http.ResponseWriter) error { return f.write(w) }

func (r refused) VisitExportIglooSettingsResponse(w http.ResponseWriter) error { return r.write(w) }

// hashOf names an exported file in the audit log (spec §13.4).
func hashOf(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

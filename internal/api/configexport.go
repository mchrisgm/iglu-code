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
	within, err := s.exportScope(ctx, session)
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
	s.record(ctx, audit.Event{Action: "config.export", Outcome: audit.Success, Details: map[string]any{
		"selection": m.Selection, "format": format, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID}})
	name := `attachment; filename="iglu-config-` + m.ExportedAt.Format("20060102-150405") + `.zip"`
	return ExportConfig200ApplicationzipResponse{Body: bytes.NewReader(bundle), ContentLength: int64(len(bundle)),
		Headers: ExportConfig200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (r refused) VisitExportConfigResponse(w http.ResponseWriter) error { return r.write(w) }

// ExportConfigObject answers with one object's file, for "Export as YAML"
// (spec §13.4).
func (s *Server) ExportConfigObject(ctx context.Context, request ExportConfigObjectRequestObject) (ExportConfigObjectResponseObject, error) {
	p := request.Params
	var err error
	o := configio.ObjectOptions{Format: "yaml", GroupMembers: deref(p.GroupMembers), Entitlements: deref(p.Entitlements),
		PolicyVersions: p.PolicyVersions != nil && *p.PolicyVersions == ExportConfigObjectParamsPolicyVersionsAll}
	if p.Format != nil {
		o.Format = string(*p.Format)
	}
	session, _ := currentSession(ctx)
	if o.Within, err = s.exportScope(ctx, session); err != nil {
		return nil, err
	}
	name, body, err := s.export.Object(ctx, string(request.Kind), request.Id, o)
	if r, ok := exportRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "config.export_object", Outcome: audit.Success, Details: map[string]any{
		"kind": request.Kind, "id": request.Id, "format": o.Format, "group_members": o.GroupMembers, "entitlements": o.Entitlements,
		"scoped": o.Within != nil}})
	return objectFile{format: o.Format, name: name, body: body}, nil
}

// objectFile is one exported object, as a file to save.
type objectFile struct {
	format, name string
	body         []byte
}

func (f objectFile) VisitExportConfigObjectResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/"+f.format)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(f.body)
	return err
}

func (r refused) VisitExportConfigObjectResponse(w http.ResponseWriter) error { return r.write(w) }

// exportScope is nil for someone holding config.export for the whole
// organisation, else whether their scope covers a part of it (spec §13.4:
// scoped admins export only objects inside their scope).
func (s *Server) exportScope(ctx context.Context, session identity.Session) (configio.Within, error) {
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	if everywhere, _, _ := held.Reach("config.export"); everywhere {
		return nil, nil
	}
	return func(on roles.Resource) bool { return held.Authorize("config.export", on).Allowed }, nil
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
		"igloo_id": request.Id.String(), "format": format}})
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
	s.record(ctx, audit.Event{Action: "config.export_personal", Outcome: audit.Success, Details: map[string]any{
		"format": format, "counts": m.Counts, "sha256": hex.EncodeToString(sum[:]), "key_id": m.Signature.KeyID}})
	name := `attachment; filename="iglu-my-config-` + m.ExportedAt.Format("20060102-150405") + `.zip"`
	return ExportMyConfiguration200ApplicationzipResponse{Body: bytes.NewReader(bundle), ContentLength: int64(len(bundle)),
		Headers: ExportMyConfiguration200ResponseHeaders{ContentDisposition: &name}}, nil
}

func (f objectFile) VisitExportIglooSettingsResponse(w http.ResponseWriter) error {
	return f.VisitExportConfigObjectResponse(w)
}

func (r refused) VisitExportIglooSettingsResponse(w http.ResponseWriter) error { return r.write(w) }

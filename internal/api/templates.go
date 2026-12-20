package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// ListTemplates lists every template version (spec §12.7).
func (s *Server) ListTemplates(ctx context.Context, _ ListTemplatesRequestObject) (ListTemplatesResponseObject, error) {
	if s.igloos == nil {
		return ListTemplates200JSONResponse{Templates: []TemplateVersion{}}, nil
	}
	all, err := s.igloos.TemplateVersions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TemplateVersion, len(all))
	for i, t := range all {
		out[i] = templateRow(t)
	}
	return ListTemplates200JSONResponse{Templates: out}, nil
}

// SetTemplateStatus marks a version current, deprecated or blocked.
func (s *Server) SetTemplateStatus(ctx context.Context, request SetTemplateStatusRequestObject) (SetTemplateStatusResponseObject, error) {
	if s.igloos == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "Iglu has no cluster, so no templates."}}, nil
	}
	status := string(request.Body.Status)
	was, err := s.igloos.SetTemplateStatus(ctx, request.Template, request.Version, status)
	var no *igloos.Refusal
	if errors.As(err, &no) {
		code := http.StatusNotFound
		if no.Code == "invalid" {
			code = http.StatusUnprocessableEntity
		}
		return refused{status: code, body: Error{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "template.status", TargetType: "template", TargetID: request.Template + " " + request.Version,
		Outcome: audit.Success, Details: map[string]any{"from": was, "status": status}})
	all, err := s.igloos.TemplateVersions(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.ID == request.Template && t.Version == request.Version {
			return SetTemplateStatus200JSONResponse(templateRow(t)), nil
		}
	}
	return nil, errors.New("api: the template version went away")
}

func templateRow(t igloos.TemplateVersion) TemplateVersion {
	row := TemplateVersion{Id: t.ID, Version: t.Version, Name: t.Name, Description: t.Description, Flavour: t.Flavour,
		Status: TemplateStatus(t.Status), Vmid: int(t.Vmid), BuiltAt: t.BuiltAt.Time, AgentVersion: t.AgentVersion, Igloos: int(t.Igloos)}
	if t.BlockedAt.Valid {
		row.BlockedAt = &t.BlockedAt.Time
	}
	return row
}

func (r refused) VisitSetTemplateStatusResponse(w http.ResponseWriter) error { return r.write(w) }

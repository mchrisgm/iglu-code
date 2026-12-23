package api

import (
	"context"
	"encoding/json"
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
	teams, err := s.origins(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TemplateVersion, 0, len(all))
	for _, t := range all {
		if t.DeletedAt.Valid {
			continue // its igloos still name it
		}
		row := templateRow(t)
		row.Team = teams[[2]string{t.ID, t.Version}]
		out = append(out, row)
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
	teams, err := s.origins(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.ID == request.Template && t.Version == request.Version {
			row := templateRow(t)
			row.Team = teams[[2]string{t.ID, t.Version}]
			return SetTemplateStatus200JSONResponse(row), nil
		}
	}
	return nil, errors.New("api: the template version went away")
}

func templateRow(t igloos.TemplateVersion) TemplateVersion {
	row := TemplateVersion{Id: t.ID, Version: t.Version, Name: t.Name, Description: t.Description, Flavour: t.Flavour, GpuDriver: t.GpuDriver,
		Status: TemplateStatus(t.Status), Vmid: int(t.Vmid), BuiltAt: t.BuiltAt.Time, AgentVersion: t.AgentVersion, Igloos: int(t.Igloos),
		Kind: WorkspaceKind(t.Kind)}
	if t.BlockedAt.Valid {
		row.BlockedAt = &t.BlockedAt.Time
	}
	var scan igloos.ScanSummary
	// A summary that cannot be read is shown as no scan; the import wrote it.
	if t.ScannedAt.Valid && json.Unmarshal(t.VulnSummaryJson, &scan) == nil {
		row.ScannedAt = &t.ScannedAt.Time
		row.Vulnerabilities = vulnerabilities(scan)
	}
	return row
}

func vulnerabilities(scan igloos.ScanSummary) *TemplateVulnerabilities {
	v := TemplateVulnerabilities{Scanner: scan.Scanner, Counts: severityCounts(scan.Counts), Fixable: severityCounts(scan.Fixable), Top: make([]TemplateCVE, len(scan.Top))}
	for i, c := range scan.Top {
		v.Top[i] = TemplateCVE{Id: c.ID, Package: c.Package, Installed: c.Installed, Fixed: c.Fixed, Severity: c.Severity}
	}
	return &v
}

func severityCounts(n map[string]int) SeverityCounts {
	return SeverityCounts{Critical: n["critical"], High: n["high"], Medium: n["medium"], Low: n["low"], Unknown: n["unknown"]}
}

func (r refused) VisitSetTemplateStatusResponse(w http.ResponseWriter) error { return r.write(w) }

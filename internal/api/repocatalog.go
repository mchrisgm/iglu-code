package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/projects"
)

// locationBody and templateBody read a create or change body, whichever
// generated type it arrived as; absent booleans mean on.
type locationBody struct {
	Name                string   `json:"name"`
	Description         string   `json:"description"`
	Provider            string   `json:"provider"`
	Org                 string   `json:"org"`
	ADOProject          string   `json:"ado_project"`
	GitHubTeam          string   `json:"github_team_slug"`
	DefaultVisibility   string   `json:"default_visibility"`
	AllowedVisibilities []string `json:"allowed_visibilities"`
	DefaultBranch       string   `json:"default_branch"`
	ProtectionID        string   `json:"branch_protection_profile_id"`
	Enabled             *bool    `json:"enabled"`
}

type templateBody struct {
	Name                   string   `json:"name"`
	Description            string   `json:"description"`
	Source                 string   `json:"source"`
	Ref                    string   `json:"ref"`
	Placeholders           []string `json:"placeholders"`
	SuggestedIglooTemplate string   `json:"suggested_igloo_template"`
	Enabled                *bool    `json:"enabled"`
}

// reread decodes v, a generated request body, as T.
func reread[T any](v any) (T, error) {
	var out T
	raw, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

func (b locationBody) location(id string) projects.Location {
	return projects.Location{ID: id, Name: b.Name, Description: b.Description, Provider: b.Provider, Org: b.Org, ADOProject: b.ADOProject,
		GitHubTeam: b.GitHubTeam, DefaultVisibility: b.DefaultVisibility, AllowedVisibilities: b.AllowedVisibilities,
		DefaultBranch: b.DefaultBranch, ProtectionID: b.ProtectionID, Enabled: b.Enabled == nil || *b.Enabled}
}

func (b templateBody) template(id string) projects.Template {
	return projects.Template{ID: id, Name: b.Name, Description: b.Description, Source: b.Source, Ref: b.Ref, Placeholders: b.Placeholders,
		SuggestedIglooTemplate: b.SuggestedIglooTemplate, Enabled: b.Enabled == nil || *b.Enabled}
}

func repoLocationRow(l projects.Location) RepoLocation {
	out, _ := reread[RepoLocation](map[string]any{"id": l.ID, "name": l.Name, "description": l.Description, "provider": l.Provider,
		"org": l.Org, "ado_project": l.ADOProject, "github_team_slug": l.GitHubTeam, "default_visibility": l.DefaultVisibility,
		"allowed_visibilities": l.AllowedVisibilities, "default_branch": l.DefaultBranch, "branch_protection_profile_id": l.ProtectionID, "enabled": l.Enabled,
		"version": l.Version, "updated_at": l.UpdatedAt}) // a map of plain values always round-trips
	return out
}

func repoTemplateRow(t projects.Template) RepoTemplate {
	out, _ := reread[RepoTemplate](map[string]any{"id": t.ID, "name": t.Name, "description": t.Description, "source": t.Source,
		"ref": t.Ref, "placeholders": t.Placeholders, "suggested_igloo_template": t.SuggestedIglooTemplate, "enabled": t.Enabled,
		"version": t.Version, "updated_at": t.UpdatedAt}) // a map of plain values always round-trips
	return out
}

func locationEvent(action string, l projects.Location) audit.Event {
	return audit.Event{Action: action, TargetType: "repo_location", TargetID: l.ID, Outcome: audit.Success,
		Details: map[string]any{"name": l.Name, "version": l.Version, "provider": l.Provider, "org": l.Org, "ado_project": l.ADOProject,
			"github_team_slug": l.GitHubTeam, "allowed_visibilities": l.AllowedVisibilities, "branch_protection_profile_id": l.ProtectionID, "enabled": l.Enabled}}
}

func templateEvent(action string, t projects.Template) audit.Event {
	return audit.Event{Action: action, TargetType: "repo_template", TargetID: t.ID, Outcome: audit.Success,
		Details: map[string]any{"name": t.Name, "version": t.Version, "source": t.Source, "ref": t.Ref, "enabled": t.Enabled}}
}

// ListRepoLocations lists where new repositories may be made (spec §10.1).
func (s *Server) ListRepoLocations(ctx context.Context, _ ListRepoLocationsRequestObject) (ListRepoLocationsResponseObject, error) {
	all, err := s.repoLocations.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RepoLocation, len(all))
	for i, l := range all {
		out[i] = repoLocationRow(l)
	}
	return ListRepoLocations200JSONResponse{Locations: out}, nil
}

// GetRepoLocation returns one location.
func (s *Server) GetRepoLocation(ctx context.Context, request GetRepoLocationRequestObject) (GetRepoLocationResponseObject, error) {
	l, err := s.repoLocations.Get(ctx, request.Location)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetRepoLocation200JSONResponse(repoLocationRow(l)), nil
}

// CreateRepoLocation adds a location.
func (s *Server) CreateRepoLocation(ctx context.Context, request CreateRepoLocationRequestObject) (CreateRepoLocationResponseObject, error) {
	b, err := reread[locationBody](request.Body)
	if err != nil {
		return nil, err
	}
	l, err := s.repoLocations.Create(ctx, b.location(request.Body.Id))
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, locationEvent("repo_location.create", l))
	return CreateRepoLocation201JSONResponse(repoLocationRow(l)), nil
}

// ChangeRepoLocation replaces a location.
func (s *Server) ChangeRepoLocation(ctx context.Context, request ChangeRepoLocationRequestObject) (ChangeRepoLocationResponseObject, error) {
	b, err := reread[locationBody](request.Body)
	if err != nil {
		return nil, err
	}
	l, err := s.repoLocations.Change(ctx, b.location(request.Location), request.Body.Version)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, locationEvent("repo_location.change", l))
	return ChangeRepoLocation200JSONResponse(repoLocationRow(l)), nil
}

// DeleteRepoLocation removes a location no policy names.
func (s *Server) DeleteRepoLocation(ctx context.Context, request DeleteRepoLocationRequestObject) (DeleteRepoLocationResponseObject, error) {
	err := s.repoLocations.Delete(ctx, request.Location)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "repo_location.delete", TargetType: "repo_location", TargetID: request.Location, Outcome: audit.Success})
	return DeleteRepoLocation204Response{}, nil
}

// ListRepoTemplates lists the starters new repositories may begin from.
func (s *Server) ListRepoTemplates(ctx context.Context, _ ListRepoTemplatesRequestObject) (ListRepoTemplatesResponseObject, error) {
	all, err := s.repoTemplates.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]RepoTemplate, len(all))
	for i, t := range all {
		out[i] = repoTemplateRow(t)
	}
	return ListRepoTemplates200JSONResponse{Templates: out}, nil
}

// GetRepoTemplate returns one template.
func (s *Server) GetRepoTemplate(ctx context.Context, request GetRepoTemplateRequestObject) (GetRepoTemplateResponseObject, error) {
	t, err := s.repoTemplates.Get(ctx, request.Template)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetRepoTemplate200JSONResponse(repoTemplateRow(t)), nil
}

// CreateRepoTemplate adds a template repository starter.
func (s *Server) CreateRepoTemplate(ctx context.Context, request CreateRepoTemplateRequestObject) (CreateRepoTemplateResponseObject, error) {
	b, err := reread[templateBody](request.Body)
	if err != nil {
		return nil, err
	}
	t, err := s.repoTemplates.Create(ctx, b.template(request.Body.Id))
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, templateEvent("repo_template.create", t))
	return CreateRepoTemplate201JSONResponse(repoTemplateRow(t)), nil
}

// ChangeRepoTemplate replaces a template; its source stays.
func (s *Server) ChangeRepoTemplate(ctx context.Context, request ChangeRepoTemplateRequestObject) (ChangeRepoTemplateResponseObject, error) {
	b, err := reread[templateBody](request.Body)
	if err != nil {
		return nil, err
	}
	t, err := s.repoTemplates.Change(ctx, b.template(request.Template), request.Body.Version)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, templateEvent("repo_template.change", t))
	return ChangeRepoTemplate200JSONResponse(repoTemplateRow(t)), nil
}

// DeleteRepoTemplate removes a template that is not built in.
func (s *Server) DeleteRepoTemplate(ctx context.Context, request DeleteRepoTemplateRequestObject) (DeleteRepoTemplateResponseObject, error) {
	err := s.repoTemplates.Delete(ctx, request.Template)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "repo_template.delete", TargetType: "repo_template", TargetID: request.Template, Outcome: audit.Success})
	return DeleteRepoTemplate204Response{}, nil
}

var projectsRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "id_taken": http.StatusConflict, "name_taken": http.StatusConflict,
	"in_use": http.StatusConflict, "builtin": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
	"forbidden": http.StatusForbidden, "limit": http.StatusConflict,
}

func projectsRefusal(err error) (refused, bool) {
	var p *projects.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: projectsRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetRepoLocationResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateRepoLocationResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeRepoLocationResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteRepoLocationResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetRepoTemplateResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateRepoTemplateResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeRepoTemplateResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteRepoTemplateResponse(w http.ResponseWriter) error { return r.write(w) }

// UploadRepoTemplateArchive stores an uploaded starter's files, sealed,
// for an upload template to name (spec §10.1).
func (s *Server) UploadRepoTemplateArchive(ctx context.Context, request UploadRepoTemplateArchiveRequestObject) (UploadRepoTemplateArchiveResponseObject, error) {
	session, _ := currentSession(ctx)
	archive, err := io.ReadAll(request.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refused{status: http.StatusRequestEntityTooLarge, body: Error{Error: "too_large", Message: "A starter can be at most 20 MB."}}, nil
	}
	if err != nil {
		return nil, err
	}
	if s.repoTemplates.Archives == nil {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Uploaded starters are not available."}}, nil
	}
	got, err := s.repoTemplates.Archives.Save(ctx, archive, session.UserID)
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "repo_template.archive_upload", Outcome: audit.Success,
		Details: map[string]any{"ref": got.Ref, "bytes": got.Bytes, "files": got.Files}})
	return UploadRepoTemplateArchive201JSONResponse{Ref: got.Ref, Bytes: got.Bytes, Files: got.Files}, nil
}

func (r refused) VisitUploadRepoTemplateArchiveResponse(w http.ResponseWriter) error {
	return r.write(w)
}

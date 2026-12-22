package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// Saved igloo definitions (spec §13.4): igloo configurations imported but
// not built, until their owner provisions them.

func iglooDefinition(d igloos.Definition) IglooDefinition {
	settings := make(map[string]any, len(d.Settings))
	for key, raw := range d.Settings {
		var v any
		_ = json.Unmarshal(raw, &v) // stored as JSON
		settings[key] = v
	}
	data := make([]IglooDataChoice, len(d.Data))
	for i, c := range d.Data {
		data[i] = IglooDataChoice{Source: c.Source, Mode: IglooDataChoiceMode(c.Mode)}
	}
	return IglooDefinition{Id: mustUUID(d.ID), Name: d.Name, Description: d.Description, TemplateId: d.Template, Settings: settings, Data: data,
		Sites: definitionSitesOut(d.Sites), Jobs: definitionJobsOut(d.Jobs), CreatedAt: d.CreatedAt}
}

func definitionSitesOut(sites []igloos.SiteChoice) []IglooDefinitionSite {
	out := make([]IglooDefinitionSite, len(sites))
	for i, c := range sites {
		out[i] = IglooDefinitionSite{Name: c.Name, Type: c.Type, Exposure: c.Exposure}
		if c.Port != 0 {
			out[i].Port = &c.Port
		}
		if c.Folder != "" {
			out[i].Folder = &c.Folder
		}
	}
	return out
}

// definitionJobsOut are the jobs of a definition as they are made again:
// switched off, so an import never starts anything by itself.
func definitionJobsOut(list []igloos.JobChoice) []JobDraft {
	out := make([]JobDraft, len(list))
	for i, c := range list {
		out[i] = JobDraft{Name: c.Name, Type: jobs.RunNow, Argv: optionalList(c.Run), Notebook: optional(c.Notebook), Workdir: optional(c.Workdir),
			Cron: optional(c.Cron), Tz: optional(c.TZ), StartsOn: dayOf(c.StartsOn), EndsOn: dayOf(c.EndsOn), TimeoutMinutes: cmp.Or(c.TimeoutMinutes, 60),
			Concurrency: optional(c.Concurrency), AfterRun: optional(c.AfterRun), OutputFiles: optionalList(c.OutputFiles), Enabled: new(false)}
		if len(c.Params) > 0 {
			out[i].Params = &c.Params
		}
		if len(c.Env) > 0 {
			out[i].Env = &c.Env
		}
		if c.NotifyOn != nil {
			out[i].NotifyOn = &c.NotifyOn
		}
		switch {
		case c.Notebook != "":
			out[i].Type = jobs.Notebook
		case c.Cron != "":
			out[i].Type = jobs.Scheduled
		}
	}
	return out
}

// dayOf reads a definition's day, which was checked when it was saved.
func dayOf(text string) *openapi_types.Date {
	t, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return nil
	}
	return &openapi_types.Date{Time: t}
}

// definitionSites is what an igloo file hosts, as a definition keeps it.
func definitionSites(f *configio.IglooFile) []igloos.SiteChoice {
	var out []igloos.SiteChoice
	for _, c := range f.Sites {
		out = append(out, igloos.SiteChoice(c))
	}
	return out
}

// definitionData is what an igloo file attaches, as a definition keeps it.
func definitionData(f *configio.IglooFile) []igloos.DataChoice {
	var out []igloos.DataChoice
	for _, d := range f.Data {
		out = append(out, igloos.DataChoice{Source: d.Source, Mode: d.Mode})
	}
	return out
}

func definitionEvent(action string, d igloos.Definition) audit.Event {
	return audit.Event{Action: action, TargetType: "igloo_definition", TargetID: d.ID, Outcome: audit.Success,
		Details: map[string]any{"name": d.Name, "owner": d.Owner, "template_id": d.Template}}
}

// ListIglooDefinitions answers with the caller's saved definitions.
func (s *Server) ListIglooDefinitions(ctx context.Context, _ ListIglooDefinitionsRequestObject) (ListIglooDefinitionsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooDefinitions401JSONResponse{unauthenticated}, nil
	}
	out := ListIglooDefinitions200JSONResponse{Definitions: []IglooDefinition{}}
	if s.igloos == nil {
		return out, nil
	}
	list, err := s.igloos.Definitions(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, d := range list {
		out.Definitions = append(out.Definitions, iglooDefinition(d))
	}
	return out, nil
}

// DeleteIglooDefinition deletes one of the caller's saved definitions.
func (s *Server) DeleteIglooDefinition(ctx context.Context, request DeleteIglooDefinitionRequestObject) (DeleteIglooDefinitionResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DeleteIglooDefinition401JSONResponse{unauthenticated}, nil
	}
	if s.igloos == nil {
		return DeleteIglooDefinition404JSONResponse{Error: "not_found", Message: "There is no such saved definition."}, nil
	}
	d, err := s.igloos.Definition(ctx, session.UserID, request.Id.String())
	if err == nil {
		err = s.igloos.DeleteDefinition(ctx, session.UserID, d.ID)
	}
	if no := (*igloos.Refusal)(nil); errors.As(err, &no) {
		return DeleteIglooDefinition404JSONResponse{Error: no.Code, Message: no.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, definitionEvent("igloo_definition.delete", d))
	return DeleteIglooDefinition204Response{}, nil
}

// ProvisionIglooDefinition makes an igloo from one of the caller's saved
// definitions.
func (s *Server) ProvisionIglooDefinition(ctx context.Context, request ProvisionIglooDefinitionRequestObject) (ProvisionIglooDefinitionResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ProvisionIglooDefinition401JSONResponse(unauthenticated), nil
	}
	rec, err := s.provisionDefinition(ctx, replay{session: session}, request.Id.String())
	if no := (*igloos.Refusal)(nil); errors.As(err, &no) {
		return ProvisionIglooDefinition404JSONResponse{Error: no.Code, Message: no.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	return passOn{rec}, nil
}

// provisionDefinition makes an igloo from the saved definition id of
// rp.session's person by sending it through the create route as them, so
// every check of that route applies now; the definition goes once the igloo
// is queued. An *igloos.Refusal means they have no such definition.
func (s *Server) provisionDefinition(ctx context.Context, rp replay, id string) (*recorded, error) {
	if s.igloos == nil {
		return nil, &igloos.Refusal{Code: "not_found", Message: "There is no such saved definition."}
	}
	owner := rp.session.UserID
	d, err := s.igloos.Definition(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	def := iglooDefinition(d)
	ig := NewIgloo{Name: d.Name, Description: &d.Description, TemplateId: d.Template, Settings: def.Settings}
	if len(def.Data) > 0 {
		ig.Data = &def.Data
	}
	body, err := json.Marshal(ig)
	if err != nil {
		return nil, err
	}
	rec := s.run(ctx, rp, http.MethodPost, "/api/igloos", body)
	if rec.status == http.StatusAccepted {
		if err := s.igloos.DeleteDefinition(ctx, owner, d.ID); err != nil {
			return nil, err
		}
		s.record(ctx, definitionEvent("igloo_definition.provision", d))
		s.setAgain(ctx, rp, d, rec)
	}
	return rec, nil
}

// ListUserIglooDefinitions answers with a person's saved definitions.
func (s *Server) ListUserIglooDefinitions(ctx context.Context, request ListUserIglooDefinitionsRequestObject) (ListUserIglooDefinitionsResponseObject, error) {
	out := ListUserIglooDefinitions200JSONResponse{Definitions: []IglooDefinition{}}
	if s.igloos == nil {
		return out, nil
	}
	list, err := s.igloos.Definitions(ctx, request.User.String())
	if err != nil {
		return nil, err
	}
	for _, d := range list {
		out.Definitions = append(out.Definitions, iglooDefinition(d))
	}
	return out, nil
}

// ProvisionUserIglooDefinition makes an igloo for a person from a definition
// of theirs (spec §13.4: "the user or admin then provisions it"). It is
// checked as if they had done it, so an admin gives them nothing they could
// not have; the audit log names the admin, and the person is told.
func (s *Server) ProvisionUserIglooDefinition(ctx context.Context, request ProvisionUserIglooDefinitionRequestObject) (ProvisionUserIglooDefinitionResponseObject, error) {
	me, _ := currentSession(ctx)
	owner := request.User.String()
	name, status, login, err := s.changes.Author(ctx, owner)
	switch {
	case errors.Is(err, changes.ErrNotFound):
		return ProvisionUserIglooDefinition404JSONResponse{Error: "not_found", Message: "There is no such person."}, nil
	case err != nil:
		return nil, err
	case status != "active":
		return ProvisionUserIglooDefinition409JSONResponse{Error: "suspended", Message: name + " is suspended, so no igloo can be made for them."}, nil
	}
	rp := replay{by: &me, session: identity.Session{UserID: owner, DisplayName: name, Email: login, AuthenticatedAt: time.Now()}}
	rec, err := s.provisionDefinition(ctx, rp, request.Id.String())
	if no := (*igloos.Refusal)(nil); errors.As(err, &no) {
		return ProvisionUserIglooDefinition404JSONResponse{Error: no.Code, Message: no.Message}, nil
	}
	if err != nil {
		return nil, err
	}
	if rec.status == http.StatusAccepted && owner != me.UserID {
		var made struct{ ID, Name string }
		_ = json.Unmarshal(rec.body.Bytes(), &made) // our own answer
		s.tell(ctx, []string{owner}, notify.Notice{
			Kind: notify.IglooAdminMessage, Severity: "info", Link: "/?igloo=" + made.ID,
			Title: me.DisplayName + " built your igloo " + made.Name,
			Body:  "It comes from your saved definition of the same name, and you will hear when it is ready to open.",
		})
	}
	return passOn{rec}, nil
}

// VisitProvisionUserIglooDefinitionResponse passes on the create route's answer.
func (a passOn) VisitProvisionUserIglooDefinitionResponse(w http.ResponseWriter) error {
	a.rec.copyTo(w)
	return nil
}

// setAgain hosts the definition's sites from the new igloo and makes its
// jobs, through their routes, and names in the answer those they refused: the
// definition is gone by now, so this is the owner's one notice of them.
func (s *Server) setAgain(ctx context.Context, rp replay, d igloos.Definition, rec *recorded) {
	var made map[string]any
	if len(d.Sites)+len(d.Jobs) == 0 || json.Unmarshal(rec.body.Bytes(), &made) != nil {
		return
	}
	id, _ := made["id"].(string)
	missing := map[string][]map[string]string{}
	set := func(route, name, list string, draft any) {
		body, _ := json.Marshal(draft) // our own type
		got := s.run(ctx, rp, http.MethodPost, "/api/igloos/"+id+"/"+route, body)
		if got.ok() {
			return
		}
		var e Error
		_ = json.Unmarshal(got.body.Bytes(), &e) // our own error body
		missing[list] = append(missing[list], map[string]string{"name": name, "message": e.Message})
	}
	for _, c := range definitionSitesOut(d.Sites) {
		set("sites", c.Name, "sites_not_hosted", SiteDraft{Name: c.Name, Type: c.Type, Port: c.Port, Folder: c.Folder, Exposure: &c.Exposure})
	}
	for _, j := range definitionJobsOut(d.Jobs) {
		set("jobs", j.Name, "jobs_not_added", j)
	}
	if len(missing) == 0 {
		return
	}
	for list, names := range missing {
		made[list] = names
	}
	if b, err := json.Marshal(made); err == nil {
		rec.body.Reset()
		rec.body.Write(b)
		rec.header.Del("Content-Length")
	}
}

// VisitProvisionIglooDefinitionResponse passes on the create route's answer.
func (a passOn) VisitProvisionIglooDefinitionResponse(w http.ResponseWriter) error {
	a.rec.copyTo(w)
	return nil
}

// ImportIglooSettings keeps an igloo settings file as one of the caller's
// saved definitions, whoever the file names as owner.
func (s *Server) ImportIglooSettings(ctx context.Context, request ImportIglooSettingsRequestObject) (ImportIglooSettingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ImportIglooSettings401JSONResponse(unauthenticated), nil
	}
	raw, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}
	f, err := configio.ReadIglooSettings(raw)
	if err != nil {
		return ImportIglooSettings400JSONResponse{ErrorJSONResponse{Error: "invalid_file", Message: "This is not an igloo settings file Iglu can read: " + err.Error()}}, nil
	}
	if s.igloos == nil {
		return ImportIglooSettings400JSONResponse{ErrorJSONResponse{Error: "no_cluster", Message: "Iglu has no cluster to make igloos on."}}, nil
	}
	settings, err := f.SavedSettings()
	if err != nil {
		return nil, err
	}
	d, err := s.igloos.SaveDefinition(ctx, session.UserID, igloos.Definition{Owner: session.UserID, Name: f.Name, Description: f.Description,
		Template: f.Template, Settings: settings, Data: definitionData(f), Sites: definitionSites(f), Jobs: f.Jobs})
	if no := (*igloos.Refusal)(nil); errors.As(err, &no) {
		return ImportIglooSettings400JSONResponse{ErrorJSONResponse{Error: no.Code, Message: no.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, definitionEvent("igloo_definition.save", d))
	return ImportIglooSettings201JSONResponse(iglooDefinition(d)), nil
}

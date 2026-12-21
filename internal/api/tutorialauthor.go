package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/learning"
)

// tutorialRefusals are the statuses of the learning package's refusals.
var tutorialRefusals = map[string]int{"not_found": http.StatusNotFound, "invalid": http.StatusUnprocessableEntity,
	"id_taken": http.StatusConflict, "builtin": http.StatusConflict, "stale": http.StatusConflict, "in_use": http.StatusConflict}

func tutorialRefusal(err error) (refused, bool) {
	var p *learning.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	return refused{status: tutorialRefusals[p.Code], body: Error{Error: p.Code, Message: p.Message}}, true
}

func (r refused) VisitGetAdminTutorialResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitCreateTutorialResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitChangeTutorialResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitDeleteTutorialResponse(w http.ResponseWriter) error   { return r.write(w) }

// adminTutorial is a tutorial as its author edits it, answers included.
func adminTutorial(t learning.Tutorial, c *learning.Custom) (AdminTutorial, error) {
	doc, err := t.Document()
	if err != nil {
		return AdminTutorial{}, err
	}
	out := AdminTutorial{Id: t.ID, Builtin: c == nil}
	if err := json.Unmarshal(doc, &out.Document); err != nil {
		return AdminTutorial{}, err
	}
	if c != nil {
		out.Revision, out.UpdatedAt = &c.Revision, &c.UpdatedAt
	}
	return out, nil
}

func tutorialEvent(action string, t learning.Tutorial) audit.Event {
	return audit.Event{Action: action, TargetType: "tutorial", TargetID: t.ID, Outcome: audit.Success,
		Details: map[string]any{"version": t.Version, "title": t.Title}}
}

// ListAdminTutorials is Admin → Learning's library (spec §29.3 authoring).
func (s *Server) ListAdminTutorials(ctx context.Context, _ ListAdminTutorialsRequestObject) (ListAdminTutorialsResponseObject, error) {
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	customs, err := s.learning.Customs(ctx)
	if err != nil {
		return nil, err
	}
	updated := map[string]time.Time{}
	for _, c := range customs {
		updated[c.Tutorial.ID] = c.UpdatedAt
	}
	builtins, err := learning.Builtins()
	if err != nil {
		return nil, err
	}
	out := ListAdminTutorials200JSONResponse{Tutorials: []AdminTutorialSummary{}, Events: learning.Events, Audiences: learning.Audiences}
	for _, id := range cat.IDs() {
		t := cat[id]
		row := AdminTutorialSummary{Id: t.ID, Title: t.Title, Version: t.Version, Audience: t.Audience, DurationMin: t.DurationMin, Builtin: builtins[id].ID != ""}
		if at, ok := updated[id]; ok {
			row.UpdatedAt = &at
		}
		out.Tutorials = append(out.Tutorials, row)
	}
	return out, nil
}

// GetAdminTutorial is one tutorial to edit, or a built-in one to duplicate.
func (s *Server) GetAdminTutorial(ctx context.Context, req GetAdminTutorialRequestObject) (GetAdminTutorialResponseObject, error) {
	if b, err := learning.Builtins(); err != nil {
		return nil, err
	} else if t, ok := b[req.Tutorial]; ok {
		out, err := adminTutorial(t, nil)
		return GetAdminTutorial200JSONResponse(out), err
	}
	c, err := s.learning.CustomOf(ctx, req.Tutorial)
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := adminTutorial(c.Tutorial, &c)
	return GetAdminTutorial200JSONResponse(out), err
}

// CreateTutorial publishes a new custom tutorial.
func (s *Server) CreateTutorial(ctx context.Context, req CreateTutorialRequestObject) (CreateTutorialResponseObject, error) {
	doc, err := json.Marshal(req.Body.Document)
	if err != nil {
		return nil, err
	}
	c, err := s.learning.Create(ctx, doc)
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, tutorialEvent("tutorial.create", c.Tutorial))
	out, err := adminTutorial(c.Tutorial, &c)
	return CreateTutorial201JSONResponse(out), err
}

// ChangeTutorial publishes a new version of a custom tutorial.
func (s *Server) ChangeTutorial(ctx context.Context, req ChangeTutorialRequestObject) (ChangeTutorialResponseObject, error) {
	doc, err := json.Marshal(req.Body.Document)
	if err != nil {
		return nil, err
	}
	c, err := s.learning.Change(ctx, req.Tutorial, req.Body.Revision, doc)
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, tutorialEvent("tutorial.change", c.Tutorial))
	out, err := adminTutorial(c.Tutorial, &c)
	return ChangeTutorial200JSONResponse(out), err
}

// DeleteTutorial removes a custom tutorial.
func (s *Server) DeleteTutorial(ctx context.Context, req DeleteTutorialRequestObject) (DeleteTutorialResponseObject, error) {
	err := s.learning.Delete(ctx, req.Tutorial)
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "tutorial.delete", TargetType: "tutorial", TargetID: req.Tutorial, Outcome: audit.Success})
	return DeleteTutorial204Response{}, nil
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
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
	if err := s.checkVideoHosts(doc); err != nil {
		if r, ok := tutorialRefusal(err); ok {
			return r, nil
		}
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
	if err := s.checkVideoHosts(doc); err != nil {
		if r, ok := tutorialRefusal(err); ok {
			return r, nil
		}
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

func (r refused) VisitUploadTutorialImageResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetTutorialImageResponse(w http.ResponseWriter) error    { return r.write(w) }

// UploadTutorialImage stores a picture for a tutorial step (spec §29.3).
func (s *Server) UploadTutorialImage(ctx context.Context, request UploadTutorialImageRequestObject) (UploadTutorialImageResponseObject, error) {
	data, err := io.ReadAll(request.Body)
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return refused{status: http.StatusRequestEntityTooLarge, body: Error{Error: "too_large", Message: "An image can be at most 2 MB."}}, nil
	}
	if err != nil {
		return nil, err
	}
	var img learning.Image
	// Only an upload is drawn again: a bundle's images keep the names their
	// steps use, and were drawn again where they were uploaded.
	if data, err = learning.Redraw(data); err == nil {
		img, err = s.learning.SaveImage(ctx, data)
	}
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "tutorial.image_upload", TargetType: "tutorial_image", TargetID: img.ID, Outcome: audit.Success,
		Details: map[string]any{"content_type": img.ContentType, "bytes": len(img.Data)}})
	return UploadTutorialImage201JSONResponse{Id: img.ID, ContentType: img.ContentType, Bytes: len(img.Data)}, nil
}

// GetTutorialImage serves a step's picture to anyone signed in. Its type
// was read from its bytes on upload; the policy lets it run nothing.
func (s *Server) GetTutorialImage(ctx context.Context, request GetTutorialImageRequestObject) (GetTutorialImageResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetTutorialImage401JSONResponse{unauthenticated}, nil
	}
	img, err := s.learning.ImageByID(ctx, request.Image)
	if r, ok := tutorialRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if x, ok := ctx.Value(exchangeKey{}).(exchange); ok {
		h := x.w.Header()
		h.Set("Cache-Control", "private, max-age=31536000, immutable") // named by its hash, so it never changes
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Content-Disposition", "inline")
	}
	return GetTutorialImage200ImageResponse{Body: bytes.NewReader(img.Data), ContentType: img.ContentType, ContentLength: int64(len(img.Data))}, nil
}

// videoHosts are the hosts tutorial videos may come from.
func (s *Server) videoHosts() []string {
	var hosts []string
	if s.settings == nil {
		return nil
	}
	if err := s.settings.Decode("learning.video_hosts", &hosts); err != nil {
		slog.Error("the video hosts could not be read", "event", "tutorial.video_hosts_failed", "error", err.Error())
		return nil
	}
	return hosts
}

// checkVideoHosts refuses a step's video from a host no admin listed (spec
// §29.3: videos are hosted internally).
func (s *Server) checkVideoHosts(doc []byte) error {
	var t learning.Tutorial
	if json.Unmarshal(doc, &t) != nil {
		return nil // the learning rules say what is wrong with it
	}
	allowed := s.videoHosts()
	for i, step := range t.Steps {
		u, err := url.Parse(step.Video)
		if step.Video == "" || err != nil {
			continue
		}
		host := strings.ToLower(u.Host)
		if !slices.ContainsFunc(allowed, func(a string) bool {
			suffix, wild := strings.CutPrefix(a, "*")
			return host == strings.ToLower(a) || wild && strings.HasSuffix(host, strings.ToLower(suffix))
		}) {
			return &learning.Problem{Code: "invalid", Message: fmt.Sprintf("step %d: %s is not a video host an admin has listed (learning.video_hosts).", i+1, u.Host)}
		}
	}
	return nil
}

// PreviewTutorial shows a draft as one person would take it (spec §29.3).
// What fills it in is their access, so anyone but the author needs what
// checking that access needs.
func (s *Server) PreviewTutorial(ctx context.Context, req PreviewTutorialRequestObject) (PreviewTutorialResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	var t learning.Tutorial
	doc, err := json.Marshal(req.Body.Document)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(doc, &t); err != nil {
		return nil, fmt.Errorf("tutorials: preview: %w", err)
	}
	as := session
	if u := req.Body.User; u != nil && u.String() != session.UserID {
		on, err := s.roles.ResourceOf(ctx, u.String())
		if err != nil {
			return nil, err
		}
		if !held.Authorize("roles.read", on).Allowed {
			return refused{status: 403, body: Error{Error: "forbidden", Message: "Previewing with someone else's access needs roles.read."}}, nil
		}
		// What fills the preview is theirs, so a barrier hides them (spec §5.9).
		stop, err := s.barrierStop(ctx, session, u.String(), barriers.Inspect)
		if err != nil {
			return nil, err
		}
		if stop != nil {
			return refused{status: 404, body: Error{Error: "not_found", Message: "There is no such person."}}, nil
		}
		microsoft, err := s.roles.MicrosoftAccount(ctx, u.String())
		if r, ok := refusal(err); ok {
			return r, nil
		}
		if err != nil {
			return nil, err
		}
		as = identity.Session{UserID: u.String(), AuthProvider: identity.GitHub}
		if microsoft {
			as.AuthProvider = identity.Microsoft
		}
		s.record(ctx, audit.Event{Action: "tutorial.preview_as", TargetType: "user", TargetID: as.UserID, Outcome: audit.Success,
			Details: map[string]any{"tutorial": t.ID}})
	}
	facts, err := s.learningFacts(ctx, as)
	if err != nil {
		return nil, err
	}
	return PreviewTutorial200JSONResponse{Offered: t.Offered(facts), Steps: playerSteps(t.For(facts), facts)}, nil
}

package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

// StartPracticeIgloo makes the signed-in person's practice igloo for a
// tutorial, or gives back the one they have (spec §29.3).
func (s *Server) StartPracticeIgloo(ctx context.Context, req StartPracticeIglooRequestObject) (StartPracticeIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StartPracticeIgloo401JSONResponse(unauthenticated), nil
	}
	if s.igloos == nil || s.learning == nil {
		return StartPracticeIgloo409JSONResponse(Error{Error: "no_cluster", Message: "Iglu has no cluster to make igloos on."}), nil
	}
	cat, facts, _, err := s.tutorialsFor(ctx, session)
	if err != nil {
		return nil, err
	}
	t, ok := cat[req.Body.TutorialId]
	if !ok || !t.Offered(facts) {
		return StartPracticeIgloo404JSONResponse(Error{Error: "not_found", Message: "There is no such tutorial."}), nil
	}
	if !t.Practice {
		return StartPracticeIgloo409JSONResponse(Error{Error: "no_practice", Message: "This tutorial does not use a practice igloo."}), nil
	}
	// Before the start date the invited groups' apps go into the practice
	// igloo; its own limits (no network, secrets or AI) hold either way.
	ents, _, err := s.learnerEntitlements(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if !entitled[bool](ents, "learning.practice_igloos") {
		return StartPracticeIgloo403JSONResponse(Error{Error: "practice_off", Message: "Practice igloos are not part of your access. Follow the tutorial in one of your own igloos."}), nil
	}
	// Before an invited person's access starts, only if the firm allows it (spec §4.2).
	if s.pending != nil {
		_, _, waiting, err := s.pending.StartsOn(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		var early bool
		if err := s.settings.Decode("learning.practice_before_start", &early); err != nil {
			return nil, err
		}
		if waiting && !early {
			return StartPracticeIgloo403JSONResponse(Error{Error: "not_started", Message: "Practice igloos open when your access starts. Until then you can read the tutorials."}), nil
		}
	}
	if ig, ok, err := s.igloos.PracticeOf(ctx, session.UserID); err != nil || ok {
		return StartPracticeIgloo200JSONResponse(igloo(ig)), err
	}
	var template string
	if err := s.settings.Decode("learning.practice_template", &template); err != nil {
		return nil, err
	}
	latest, err := s.igloos.Templates(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(latest, func(l igloos.LatestTemplate) bool { return l.ID == template && l.Scope != "team" })
	if i < 0 {
		return StartPracticeIgloo409JSONResponse(Error{Error: "no_template", Message: "The practice template is not built yet. Ask an admin to check Settings → General → Learning."}), nil
	}
	// The person's own apps, as far as the practice template ships them.
	apps := slices.DeleteFunc(entitled[[]string](ents, "workspace.apps"), func(a string) bool { return !slices.Contains(latest[i].Apps, a) })
	raw, err := json.Marshal(apps)
	if err != nil {
		return nil, err
	}
	settings, violations, err := entitlements.ValidateSettings(registry.All(), igloos.PracticeEntitlements(ents), map[string]json.RawMessage{"workspace.apps": raw})
	if err != nil || len(violations) > 0 {
		return nil, errors.Join(errors.New("practice igloo: settings"), err)
	}
	ig, err := s.igloos.Create(ctx, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}, igloos.NewIgloo{
		Owner: session.UserID, Name: "practice-" + strconv.FormatInt(time.Now().UnixMilli(), 36), Template: template,
		Description: "Practice igloo for “" + t.Title + "”", Settings: settings, Practice: t.ID,
	})
	var no *igloos.Refusal
	switch {
	case errors.As(err, &no) && no.Code == "practice_exists":
		ig, _, err := s.igloos.PracticeOf(ctx, session.UserID)
		return StartPracticeIgloo200JSONResponse(igloo(ig)), err
	case errors.As(err, &no):
		return StartPracticeIgloo409JSONResponse(Error{Error: no.Code, Message: no.Message}), nil
	case err != nil:
		return nil, err
	}
	return StartPracticeIgloo202JSONResponse(igloo(ig)), nil
}

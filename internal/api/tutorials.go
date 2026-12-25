package api

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// noTutorial answers for a tutorial that does not exist or is not offered to
// the person: the two are not told apart.
var noTutorial = Error{Error: "not_found", Message: "No such tutorial for you."}

// ListTutorials lists the tutorials offered to the signed-in person (spec
// §29.3).
func (s *Server) ListTutorials(ctx context.Context, _ ListTutorialsRequestObject) (ListTutorialsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListTutorials401JSONResponse{unauthenticated}, nil
	}
	cat, facts, progress, err := s.tutorialsFor(ctx, session)
	if err != nil {
		return nil, err
	}
	out := []TutorialSummary{}
	for _, id := range cat.Ordered() {
		t := cat[id]
		if !t.Offered(facts) {
			continue
		}
		out = append(out, tutorialSummary(t, t.For(facts), progress[id]))
	}
	done, err := s.learning.WorkspaceSteps(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	var apps []string
	_ = json.Unmarshal(facts.Entitlements["workspace.apps"], &apps) // none when unset
	workspace := []WorkspaceTutorial{}
	for _, w := range learning.Walkthroughs {
		if !slices.Contains(apps, w.App) && len(done[w.ID]) == 0 {
			continue
		}
		wt := WorkspaceTutorial{Id: w.ID, Title: w.Title, App: w.App}
		for _, st := range w.Steps {
			wt.Steps = append(wt.Steps, struct {
				Done  bool   `json:"done"`
				Id    string `json:"id"`
				Title string `json:"title"`
			}{slices.Contains(done[w.ID], st.ID), st.ID, st.Title})
		}
		workspace = append(workspace, wt)
	}
	return ListTutorials200JSONResponse{Tutorials: out, Workspace: workspace}, nil
}

// GetTutorial gives one tutorial as the signed-in person takes it.
func (s *Server) GetTutorial(ctx context.Context, req GetTutorialRequestObject) (GetTutorialResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetTutorial401JSONResponse{unauthenticated}, nil
	}
	cat, facts, progress, err := s.tutorialsFor(ctx, session)
	if err != nil {
		return nil, err
	}
	t, ok := cat[req.Id]
	if !ok || !t.Offered(facts) {
		return GetTutorial404JSONResponse(noTutorial), nil
	}
	steps := t.For(facts)
	sum := tutorialSummary(t, steps, progress[t.ID])
	out := Tutorial{Id: sum.Id, Version: sum.Version, Title: sum.Title, Summary: sum.Summary, DurationMin: sum.DurationMin,
		Prerequisites: sum.Prerequisites, Practice: sum.Practice, Steps: sum.Steps, Quizzes: sum.Quizzes, Progress: sum.Progress,
		PassMark: t.Mark()}
	for _, a := range t.Audience {
		out.Audience = append(out.Audience, TutorialAudience(a))
	}
	out.StepList = playerSteps(steps, facts)
	return GetTutorial200JSONResponse(out), nil
}

// SaveTutorialProgress records where the signed-in person is in a tutorial,
// and marks the quiz when they complete it (spec §29.3).
func (s *Server) SaveTutorialProgress(ctx context.Context, req SaveTutorialProgressRequestObject) (SaveTutorialProgressResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SaveTutorialProgress401JSONResponse(unauthenticated), nil
	}
	cat, facts, progress, err := s.tutorialsFor(ctx, session)
	if err != nil {
		return nil, err
	}
	t, ok := cat[req.Id]
	if !ok || !t.Offered(facts) {
		return SaveTutorialProgress404JSONResponse(noTutorial), nil
	}
	steps := t.For(facts)
	byIndex := map[int]learning.IndexedStep{}
	for _, st := range steps {
		byIndex[st.Index] = st
	}
	body := req.Body
	restart := body.Restart != nil && *body.Restart
	if _, ok := byIndex[body.Step]; !ok && (!restart || body.Step != 0) {
		return SaveTutorialProgress400JSONResponse{ErrorJSONResponse{Error: "invalid_step", Message: "That step is not part of this tutorial for you."}}, nil
	}
	answers := map[int]int{}
	if was, ok := progress[t.ID]; ok && !restart && int(was.Version) == t.Version {
		_ = json.Unmarshal(was.Answers, &answers) // written by this handler
	}
	if body.Answers != nil {
		for k, a := range *body.Answers {
			i, err := strconv.Atoi(k)
			st, ok := byIndex[i]
			if err != nil || !ok || st.Quiz == nil || a < 0 || a >= len(st.Quiz.Options) {
				return SaveTutorialProgress400JSONResponse{ErrorJSONResponse{Error: "invalid_answer", Message: "Answer " + k + " is not an option of a quiz step."}}, nil
			}
			answers[i] = a
		}
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		return nil, err
	}
	var user pgtype.UUID
	if err := user.Scan(session.UserID); err != nil {
		return nil, err
	}
	p := store.SaveTutorialProgressParams{UserID: user, TutorialID: t.ID, Version: int32(t.Version), Status: "in_progress", Step: int32(body.Step), Answers: raw} //nolint:gosec // version and step are small, checked above
	if body.Completed != nil && *body.Completed {
		score, passed := t.Score(steps, answers)
		p.Status, p.Score, p.Passed = "completed", pgtype.Int4{Int32: int32(score), Valid: true}, passed //nolint:gosec // 0 to 100
	}
	row, err := s.learning.Save(ctx, p)
	if err != nil {
		return nil, err
	}
	if p.Passed {
		if err := s.auditPass(ctx, session, t, row, progress[t.ID], facts); err != nil {
			return nil, err
		}
	}
	return SaveTutorialProgress200JSONResponse(tutorialProgress(row)), nil
}

// tutorialsFor gathers what deciding a person's tutorials needs: the
// catalogue, their facts and their progress by tutorial.
func (s *Server) tutorialsFor(ctx context.Context, session identity.Session) (learning.Catalogue, learning.Facts, map[string]store.TutorialProgress, error) {
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return nil, learning.Facts{}, nil, err
	}
	facts, err := s.learningFacts(ctx, session)
	if err != nil {
		return nil, learning.Facts{}, nil, err
	}
	progress, err := s.learning.Of(ctx, session.UserID)
	return cat, facts, progress, err
}

// learningFacts are a person's effective entitlements and the data sources
// they may use, and the permissions they hold: the only inputs of tutorial
// expressions (spec §29.3).
func (s *Server) learningFacts(ctx context.Context, session identity.Session) (learning.Facts, error) {
	userID := session.UserID
	ents, waiting, err := s.learnerEntitlements(ctx, userID)
	if err != nil {
		return learning.Facts{}, err
	}
	f := factsOf(ents)
	f.Home = s.home != nil
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, userID, session.Admin())
		if err != nil {
			return learning.Facts{}, errors.Join(errors.New("tutorials: permissions"), err)
		}
		f.Permissions = held.Names()
	}
	if s.dataCheck == nil {
		return f, nil
	}
	var v datasources.View
	if waiting {
		v, err = s.dataCheck.ViewOf(ctx, ents)
	} else {
		v, err = s.dataViewOf(ctx, userID)
	}
	if err != nil {
		return learning.Facts{}, errors.Join(errors.New("tutorials: data sources"), err)
	}
	f.DataAccess = dataSourcesOf(v)
	return f, nil
}

// factsOf are the facts entitlements give on their own.
func factsOf(ents map[string]entitlements.Field) learning.Facts {
	f := learning.Facts{Entitlements: map[string]json.RawMessage{}}
	for k, v := range ents {
		f.Entitlements[k] = v.Value
	}
	return f
}

// dataSourcesOf are the sources a view lets a person use, for data_access.
func dataSourcesOf(v datasources.View) []learning.DataSource {
	var out []learning.DataSource
	for _, src := range v.Sources {
		if src.Enabled && (len(v.Grants[src.Slug]) > 0 || len(v.Options[src.Slug]) > 0) {
			out = append(out, learning.DataSource{Slug: src.Slug, Classification: src.Classification, Environment: src.Environment, Type: src.Type, Tags: src.Tags})
		}
	}
	return out
}

func tutorialSummary(t learning.Tutorial, steps []learning.IndexedStep, p store.TutorialProgress) TutorialSummary {
	out := TutorialSummary{Id: t.ID, Version: t.Version, Title: t.Title, Summary: optional(t.Summary), DurationMin: t.DurationMin,
		Prerequisites: t.Prerequisites, Practice: t.Practice, Steps: len(steps)}
	if out.Prerequisites == nil {
		out.Prerequisites = []string{}
	}
	for _, a := range t.Audience {
		out.Audience = append(out.Audience, TutorialSummaryAudience(a))
	}
	for _, st := range steps {
		if st.Quiz != nil {
			out.Quizzes++
		}
	}
	if p.TutorialID != "" {
		out.Progress = new(tutorialProgress(p))
	}
	return out
}

func tutorialProgress(r store.TutorialProgress) TutorialProgress {
	out := TutorialProgress{Version: int(r.Version), Status: TutorialProgressStatus(r.Status), Step: int(r.Step), Answers: map[string]int{},
		StartedAt: r.StartedAt.Time, UpdatedAt: r.UpdatedAt.Time}
	var answers map[int]int
	_ = json.Unmarshal(r.Answers, &answers)
	for k, v := range answers {
		out.Answers[strconv.Itoa(k)] = v
	}
	if r.Score.Valid {
		out.Score = new(int(r.Score.Int32))
	}
	if r.PassedVersion.Valid {
		out.PassedVersion = new(int(r.PassedVersion.Int32))
	}
	out.PassedAt = timeOf(r.PassedAt)
	out.CompletedAt = timeOf(r.CompletedAt)
	return out
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// auditPass records a pass of required training, with its version and
// score, and the data it unlocks when it is the first pass that counts
// (spec §29.3 Audit).
//
// shortcut: written just after the progress, not in its transaction; a
// crash between the two loses the entry, not the pass.
func (s *Server) auditPass(ctx context.Context, session identity.Session, t learning.Tutorial, row, was store.TutorialProgress, facts learning.Facts) error {
	actor := s.auditActor(ctx, session)
	var events []audit.Event
	if slices.ContainsFunc(learning.RequiredOf(facts), func(r learning.Required) bool { return r.ID == t.ID }) {
		events = append(events, audit.Event{Actor: actor, Action: "tutorial.passed", Outcome: audit.Success, RequestID: RequestID(ctx),
			TargetType: "tutorial", TargetID: t.ID, Details: map[string]any{"version": row.PassedVersion.Int32, "score": row.Score.Int32, "required": true}})
	}
	if s.dataCheck != nil && !learning.Current(t, was, learning.RecertOf(facts), time.Now()) {
		v, err := s.dataViewOf(ctx, session.UserID)
		if err != nil {
			return err
		}
		var sources []string
		for slug, opts := range v.Options {
			if slices.ContainsFunc(opts, func(o datasources.Option) bool {
				return slices.ContainsFunc(o.All, func(c datasources.Conditions) bool { return slices.Contains(c.RequireTutorials, t.ID) })
			}) {
				sources = append(sources, slug)
			}
		}
		hosting := slices.Contains(entitledTutorials(facts, "hosting.require_tutorials"), t.ID)
		publishing := slices.Contains(entitledTutorials(facts, "templates.require_tutorials"), t.ID)
		collaborating := slices.Contains(entitledTutorials(facts, "collab.require_tutorials"), t.ID)
		if len(sources) > 0 || hosting || publishing || collaborating {
			slices.Sort(sources)
			events = append(events, audit.Event{Actor: actor, Action: "tutorial.gate_unlocked", Outcome: audit.Success, RequestID: RequestID(ctx),
				TargetType: "tutorial", TargetID: t.ID, Details: map[string]any{"version": row.PassedVersion.Int32, "data_sources": sources, "firm_sharing": hosting, "team_templates": publishing, "collaboration": collaborating}})
		}
	}
	if len(events) == 0 {
		return nil
	}
	return s.audit.Write(ctx, events...)
}

// entitledTutorials reads a list of tutorial ids from a person's facts.
func entitledTutorials(f learning.Facts, key string) []string {
	var ids []string
	_ = json.Unmarshal(f.Entitlements[key], &ids) // none when unset
	return ids
}

// playerSteps are steps as the player shows them to someone with these facts.
func playerSteps(steps []learning.IndexedStep, facts learning.Facts) []TutorialStep {
	out := []TutorialStep{}
	for _, st := range steps {
		step := TutorialStep{Index: st.Index, Title: learning.Fill(st.Title, facts), Body: optional(learning.Fill(st.Body, facts)), Target: optional(st.Target), Where: optional(st.Where), Route: optional(st.Route),
			Image: optional(st.Image), ImageAlt: optional(st.ImageAlt),
			Video: optional(st.Video), VideoCaption: optional(st.VideoCaption)}
		if st.CompleteWhen != nil {
			step.CompleteWhen = &st.CompleteWhen
		}
		if q := st.Quiz; q != nil {
			step.Quiz = &struct {
				Options  []string `json:"options"`
				Question string   `json:"question"`
			}{Options: q.Options, Question: q.Question}
		}
		out = append(out, step)
	}
	return out
}

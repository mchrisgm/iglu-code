package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// nudgeID is a feature a "New to this?" chip is about.
var nudgeID = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// GetMyOnboarding gives the signed-in person's welcome state, checklist and
// "What's new" (spec §29.1).
func (s *Server) GetMyOnboarding(ctx context.Context, _ GetMyOnboardingRequestObject) (GetMyOnboardingResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyOnboarding401JSONResponse{unauthenticated}, nil
	}
	out, err := s.onboardingOf(ctx, session)
	if err != nil {
		return nil, err
	}
	s.tellWhatsNew(ctx, session.UserID, out.WhatsNew)
	return GetMyOnboarding200JSONResponse(out), nil
}

// tellWhatsNew puts what an upgrade brought someone in their notifications,
// once for each version (spec §22).
func (s *Server) tellWhatsNew(ctx context.Context, user string, notes []ReleaseNote) {
	if len(notes) == 0 || s.notify == nil {
		return
	}
	titles := make([]string, len(notes))
	for i, n := range notes {
		titles[i] = n.Title
	}
	if _, err := s.notify.SendOnce(ctx, "whats_new:"+notes[0].Version+":"+user, []string{user}, notify.Notice{
		Kind: notify.WhatsNew, Severity: "info", Title: "What's new in Iglu " + notes[0].Version,
		Body: strings.Join(titles, ". ") + ". Your dashboard says more about each.", Link: "/?whats-new"}); err != nil {
		slog.ErrorContext(ctx, "nobody was told what is new", "event", "notify.whats_new_failed", "error", err.Error())
	}
}

// SaveMyOnboarding records the person's answer to the welcome, the
// checklist's dismissal or that they have seen "What's new".
func (s *Server) SaveMyOnboarding(ctx context.Context, req SaveMyOnboardingRequestObject) (SaveMyOnboardingResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SaveMyOnboarding401JSONResponse(unauthenticated), nil
	}
	body := req.Body
	if body.Welcome == nil && body.ChecklistDismissed == nil && body.WhatsNewSeen == nil && body.Persona == nil && body.NudgesOff == nil && body.DismissNudge == nil {
		return SaveMyOnboarding400JSONResponse{ErrorJSONResponse{Error: "nothing_to_save", Message: "Say what to record: welcome, persona, nudges_off, dismiss_nudge, checklist_dismissed or whats_new_seen."}}, nil
	}
	if d := body.DismissNudge; d != nil && (len(*d) > 40 || !nudgeID.MatchString(*d)) {
		return SaveMyOnboarding400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "dismiss_nudge is a feature id such as hosting."}}, nil
	}
	if body.Persona != nil && !body.Persona.Valid() {
		return SaveMyOnboarding400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "persona is developer, analyst or other."}}, nil
	}
	if body.Welcome != nil && !body.Welcome.Valid() {
		return SaveMyOnboarding400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "welcome is done, skipped or pending."}}, nil
	}
	cur, err := s.onboardingOf(ctx, session) // makes the record on a first save
	if err != nil {
		return nil, err
	}
	var user pgtype.UUID
	if err := user.Scan(session.UserID); err != nil {
		return nil, err
	}
	p := store.SaveOnboardingParams{UserID: user}
	if w := body.Welcome; w != nil {
		if *w == "skipped" && cur.TourMandatory && cur.Welcome != "done" {
			return SaveMyOnboarding409JSONResponse(Error{Error: "tour_mandatory", Message: "Your organisation asks everyone new to take the welcome tour."}), nil
		}
		p.Welcome = pgtype.Text{String: string(*w), Valid: true}
	}
	if d := body.ChecklistDismissed; d != nil {
		p.Dismiss = pgtype.Bool{Bool: *d, Valid: true}
	}
	if body.NudgesOff != nil {
		p.NudgesOff = pgtype.Bool{Bool: *body.NudgesOff, Valid: true}
	}
	if body.DismissNudge != nil {
		p.DismissNudge = pgtype.Text{String: *body.DismissNudge, Valid: true}
	}
	if body.WhatsNewSeen != nil && *body.WhatsNewSeen {
		notes, err := learning.Notes()
		if err != nil {
			return nil, err
		}
		p.WhatsNewSeen = pgtype.Text{String: learning.LatestNotes(notes), Valid: true}
	}
	if _, err := s.learning.SaveOnboarding(ctx, p); err != nil {
		return nil, err
	}
	if body.Persona != nil {
		if err := s.learning.SetPersona(ctx, user, string(*body.Persona)); err != nil {
			return nil, err
		}
	}
	out, err := s.onboardingOf(ctx, session)
	if err != nil {
		return nil, err
	}
	return SaveMyOnboarding200JSONResponse(out), nil
}

func (s *Server) onboardingOf(ctx context.Context, session identity.Session) (Onboarding, error) {
	notes, err := learning.Notes()
	if err != nil {
		return Onboarding{}, err
	}
	facts, err := s.learningFacts(ctx, session)
	if err != nil {
		return Onboarding{}, err
	}
	row, err := s.learning.Onboarding(ctx, session.UserID, facts, learning.LatestNotes(notes))
	if err != nil {
		return Onboarding{}, err
	}
	var message string
	var mandatory bool
	if err := s.settings.Decode("onboarding.welcome_message", &message); err != nil {
		return Onboarding{}, err
	}
	if err := s.settings.Decode("onboarding.tour_mandatory", &mandatory); err != nil {
		return Onboarding{}, err
	}
	out := Onboarding{Welcome: OnboardingWelcome(row.Welcome), WelcomeMessage: optional(message), TourMandatory: mandatory,
		ChecklistDismissed: row.ChecklistDismissedAt.Valid, Steps: []OnboardingStep{}, WhatsNew: []ReleaseNote{},
		GroupWelcomes: []FirstDayWelcome{}, Path: []PathTutorial{},
		NudgesOff: row.NudgesOff, NudgesDismissed: nonNil(row.NudgesDismissed)}
	var allowed bool
	_ = json.Unmarshal(facts.Entitlements["learning.nudges"], &allowed)
	out.Nudges = allowed && !row.NudgesOff
	var prs int
	_ = json.Unmarshal(facts.Entitlements["source.pr_environments"], &out.PullRequests)
	_ = json.Unmarshal(facts.Entitlements["igloos.max_pr_igloos"], &prs)
	out.PullRequests = out.PullRequests && prs > 0
	out.Required = []RequiredTraining{}
	if err := s.firstDayInto(ctx, session, facts, &out); err != nil {
		return Onboarding{}, err
	}
	if err := s.trainingInto(ctx, session.UserID, facts, &out); err != nil {
		return Onboarding{}, err
	}
	for _, st := range row.Steps {
		step := OnboardingStep{Id: OnboardingStepId(st.ID), Done: st.Done}
		if st.Done && !st.DoneAt.IsZero() {
			at := st.DoneAt
			step.DoneAt = &at
		}
		out.Steps = append(out.Steps, step)
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return Onboarding{}, err
	}
	for _, n := range learning.WhatsNew(notes, row.WhatsNewSeen, facts) {
		note := ReleaseNote{Version: n.Version, Id: n.ID, Title: n.Title, Body: n.Body}
		if t, ok := cat[n.Tutorial]; ok && t.Offered(facts) {
			note.Tutorial = &t.ID
		}
		out.WhatsNew = append(out.WhatsNew, note)
	}
	return out, nil
}

// GetHelp gives the user guide by section, with the one about the page the
// person is on, and the firm's support links (spec §29.1).
func (s *Server) GetHelp(ctx context.Context, req GetHelpRequestObject) (GetHelpResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetHelp401JSONResponse{unauthenticated}, nil
	}
	sections := learning.HelpOf(s.home != nil)
	out := Help{Sections: make([]HelpSection, 0, len(sections))}
	for _, sec := range sections {
		out.Sections = append(out.Sections, HelpSection{Id: sec.ID, Title: sec.Title, Body: sec.Body})
	}
	if r := req.Params.Route; r != nil {
		out.Section = optional(learning.HelpFor(sections, *r))
	}
	var support string
	if err := s.settings.Decode("onboarding.support_url", &support); err != nil {
		return nil, err
	}
	out.SupportUrl = optional(support)
	if err := s.settings.Decode("onboarding.help_links", &out.HelpLinks); err != nil {
		return nil, err
	}
	return GetHelp200JSONResponse(out), nil
}

// firstDayInto adds what the person's groups and invitation give their
// welcome, and their first-day path (spec §4.2, §29.3).
func (s *Server) firstDayInto(ctx context.Context, session identity.Session, facts learning.Facts, out *Onboarding) error {
	var day pending.FirstDay
	if s.pending != nil {
		var err error
		if day, err = s.pending.FirstDayOfUser(ctx, session.UserID); err != nil {
			return err
		}
	}
	out.Persona, out.WelcomeNote = OnboardingPersona(day.Persona), day.WelcomeNote
	out.TourMandatory = out.TourMandatory || day.TourMandatory
	for _, w := range day.Welcome {
		out.GroupWelcomes = append(out.GroupWelcomes, FirstDayWelcome{GroupId: uuidOf(w.GroupID), GroupName: w.GroupName, Message: w.Message})
	}
	owns, err := s.ownsAnyGroup(ctx, session.UserID)
	if err != nil {
		return err
	}
	path, err := s.firstDayPath(ctx, facts, learning.AudiencesOf(day.Persona, owns, facts.Permissions), day.Tutorials, session.UserID)
	if err != nil {
		return err
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return err
	}
	for _, p := range path {
		if t, ok := cat[p.ID]; ok && p.Included {
			out.Path = append(out.Path, PathTutorial{Id: t.ID, Title: t.Title, DurationMin: t.DurationMin, Reason: p.Reason})
		}
	}
	return nil
}

// trainingInto adds where the person is with the training their policies
// require (spec §29.3).
func (s *Server) trainingInto(ctx context.Context, userID string, facts learning.Facts, out *Onboarding) error {
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return err
	}
	progress, err := s.learning.Of(ctx, userID)
	if err != nil {
		return err
	}
	standing, err := s.learning.Training(ctx, userID, cat, facts, progress, time.Now())
	if err != nil {
		return err
	}
	for _, st := range standing {
		t := cat[st.ID]
		r := RequiredTraining{Id: t.ID, Title: t.Title, DurationMin: t.DurationMin, Status: RequiredTrainingStatus(st.Status), DueAt: st.DueAt}
		if !st.RetakeAt.IsZero() {
			r.RetakeAt = &st.RetakeAt
		}
		out.Required = append(out.Required, r)
	}
	return nil
}

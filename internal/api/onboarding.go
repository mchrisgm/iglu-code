package api

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/store"
)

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
	return GetMyOnboarding200JSONResponse(out), nil
}

// SaveMyOnboarding records the person's answer to the welcome, the
// checklist's dismissal or that they have seen "What's new".
func (s *Server) SaveMyOnboarding(ctx context.Context, req SaveMyOnboardingRequestObject) (SaveMyOnboardingResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SaveMyOnboarding401JSONResponse(unauthenticated), nil
	}
	body := req.Body
	if body.Welcome == nil && body.ChecklistDismissed == nil && body.WhatsNewSeen == nil {
		return SaveMyOnboarding400JSONResponse{ErrorJSONResponse{Error: "nothing_to_save", Message: "Say what to record: welcome, checklist_dismissed or whats_new_seen."}}, nil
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
		ChecklistDismissed: row.ChecklistDismissedAt.Valid, Steps: []OnboardingStep{}, WhatsNew: []ReleaseNote{}}
	for _, st := range row.Steps {
		step := OnboardingStep{Id: OnboardingStepId(st.ID), Done: st.Done}
		if st.Done && !st.DoneAt.IsZero() {
			at := st.DoneAt
			step.DoneAt = &at
		}
		out.Steps = append(out.Steps, step)
	}
	for _, n := range learning.WhatsNew(notes, row.WhatsNewSeen, facts) {
		out.WhatsNew = append(out.WhatsNew, ReleaseNote{Version: n.Version, Id: n.ID, Title: n.Title, Body: n.Body})
	}
	return out, nil
}

// GetHelp gives the user guide by section, with the one about the page the
// person is on, and the firm's support links (spec §29.1).
func (s *Server) GetHelp(ctx context.Context, req GetHelpRequestObject) (GetHelpResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetHelp401JSONResponse{unauthenticated}, nil
	}
	sections := learning.Help()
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

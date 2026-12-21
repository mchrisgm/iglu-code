package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/pending"
)

// firstDayOut adds the entitlements a day's groups (or the person, when
// userID is set) give to what the welcome screen shows (spec §4.2).
func (s *Server) firstDayOut(ctx context.Context, day pending.FirstDay, userID string) (FirstDay, error) {
	var out FirstDay
	got, err := s.entitlements.ForGroups(ctx, day.GroupIDs)
	if userID != "" {
		got, err = s.entitlements.For(ctx, userID)
	}
	if err != nil {
		return out, err
	}
	out = FirstDay{Persona: FirstDayPersona(day.Persona), PersonaFrom: day.PersonaFrom, WelcomeNote: day.WelcomeNote,
		TourMandatory: day.TourMandatory, Entitlements: entitlementsOf(got), Welcome: []FirstDayWelcome{}, Tutorials: []FirstDayStep{}}
	for _, w := range day.Welcome {
		out.Welcome = append(out.Welcome, FirstDayWelcome{GroupId: uuidOf(w.GroupID), GroupName: w.GroupName, Message: w.Message})
	}
	for _, t := range day.Tutorials {
		out.Tutorials = append(out.Tutorials, FirstDayStep{Id: t.ID, Included: t.Included, Reason: t.Reason})
	}
	return out, nil
}

// GetMyFirstDay is what the welcome screen shows the signed-in person.
func (s *Server) GetMyFirstDay(ctx context.Context, _ GetMyFirstDayRequestObject) (GetMyFirstDayResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyFirstDay401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	day, err := s.pending.FirstDayOfUser(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out, err := s.firstDayOut(ctx, day, session.UserID)
	if err != nil {
		return nil, err
	}
	return GetMyFirstDay200JSONResponse(out), nil
}

// PreviewPendingFirstDay shows what an invited person will see on their
// first sign-in, to whoever may read the invitation.
func (s *Server) PreviewPendingFirstDay(ctx context.Context, request PreviewPendingFirstDayRequestObject) (PreviewPendingFirstDayResponseObject, error) {
	p, _, err := s.seenPending(ctx, request.Pending.String())
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	day, err := s.pending.FirstDayOf(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out, err := s.firstDayOut(ctx, day, "")
	if err != nil {
		return nil, err
	}
	return PreviewPendingFirstDay200JSONResponse(out), nil
}

// PreviewUserFirstDay is the same preview for someone already in Iglu.
func (s *Server) PreviewUserFirstDay(ctx context.Context, request PreviewUserFirstDayRequestObject) (PreviewUserFirstDayResponseObject, error) {
	day, err := s.pending.FirstDayOfUser(ctx, request.User.String())
	if errors.Is(err, pending.ErrNotFound) {
		return PreviewUserFirstDay404JSONResponse{Error: "not_found", Message: "There is no such person."}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.firstDayOut(ctx, day, request.User.String())
	if err != nil {
		return nil, err
	}
	return PreviewUserFirstDay200JSONResponse(out), nil
}

func (r refused) VisitPreviewPendingFirstDayResponse(w http.ResponseWriter) error { return r.write(w) }

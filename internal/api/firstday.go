package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// firstDayOut adds the entitlements a day's groups (or the person, when
// userID is set) give to what the welcome screen shows, and orders the
// tutorials on the path (spec §4.2, §29.3).
func (s *Server) firstDayOut(ctx context.Context, day pending.FirstDay, userID string, invited ...pending.Role) (FirstDay, error) {
	var out FirstDay
	var got map[string]entitlements.Field
	var err error
	if userID != "" {
		got, _, err = s.learnerEntitlements(ctx, userID)
	} else {
		got, err = s.entitlements.ForGroups(ctx, day.GroupIDs)
	}
	if err != nil {
		return out, err
	}
	// An invitation has its groups and roles to go on; someone in Iglu also
	// has their grants and progress.
	facts := factsOf(got)
	var owns bool
	if userID != "" {
		session := identity.Session{UserID: userID}
		if facts, err = s.learningFacts(ctx, session); err != nil {
			return out, err
		}
		if owns, err = s.ownsAnyGroup(ctx, userID); err != nil {
			return out, err
		}
	} else {
		if facts.Permissions, err = s.invitedPermissions(ctx, invited); err != nil {
			return out, err
		}
		if s.dataCheck != nil {
			v, err := s.dataCheck.ViewOf(ctx, got)
			if err != nil {
				return out, err
			}
			facts.DataAccess = dataSourcesOf(v)
		}
	}
	path, err := s.firstDayPath(ctx, facts, learning.AudiencesOf(day.Persona, owns, facts.Permissions), day.Tutorials, userID)
	if err != nil {
		return out, err
	}
	out = FirstDay{Persona: FirstDayPersona(day.Persona), PersonaFrom: day.PersonaFrom, WelcomeNote: day.WelcomeNote,
		TourMandatory: day.TourMandatory, Entitlements: entitlementsOf(got), Welcome: []FirstDayWelcome{}, Tutorials: []FirstDayStep{}}
	for _, w := range day.Welcome {
		out.Welcome = append(out.Welcome, FirstDayWelcome{GroupId: uuidOf(w.GroupID), GroupName: w.GroupName, Message: w.Message})
	}
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return out, err
	}
	for _, p := range path {
		out.Tutorials = append(out.Tutorials, firstDayStep(cat, facts, p))
	}
	return out, nil
}

// playedStep is the generated, unnamed type of FirstDayStep.Steps' items.
type playedStep = struct {
	Included bool   `json:"included"`
	Reason   string `json:"reason"`
	Title    string `json:"title"`
}

// firstDayStep is one tutorial on the path as the preview shows it: its
// title, when required training is due, and which of its steps the person
// gets (spec §4.2).
func firstDayStep(cat learning.Catalogue, facts learning.Facts, p learning.PathStep) FirstDayStep {
	out := FirstDayStep{Id: p.ID, Title: p.ID, Included: p.Included, Reason: p.Reason}
	t, ok := cat[p.ID]
	if ok {
		out.Title = t.Title
	}
	for _, r := range learning.RequiredOf(facts) {
		if r.ID == p.ID && p.Included {
			out.DueDays = &r.DueDays
		}
	}
	out.Steps = []playedStep{} // never null in JSON
	for _, st := range t.Steps {
		step := playedStep{Included: learning.Holds(st.When, facts), Title: st.Title}
		if !step.Included {
			step.Reason = "Needs access this person does not have"
		}
		out.Steps = append(out.Steps, step)
	}
	return out
}

// invitedPermissions are the permissions an invitation's roles will give,
// their ancestors' included, as roles.Service.Effective counts them.
func (s *Server) invitedPermissions(ctx context.Context, invited []pending.Role) ([]string, error) {
	out := []string{}
	if len(invited) == 0 || s.roles == nil {
		return out, nil
	}
	all, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range invited {
		var scope roles.Scope
		_ = json.Unmarshal(a.Scope, &scope) // stored from a roles.Scope
		for _, r := range all {
			if r.ID != a.RoleID {
				continue
			}
			for _, held := range r.Effective {
				info, ok := roles.Lookup(held.Permission)
				if ok && (scope.Type == roles.ScopeGlobal || info.Scopeable) && !slices.Contains(out, string(held.Permission)) {
					out = append(out, string(held.Permission))
				}
			}
		}
	}
	return out, nil
}

// learnerEntitlements are what the learning centre goes by: a person's
// effective entitlements or, before the start date on their invitation, what
// its groups will give, so they can read and practise early (spec §4.2).
// waiting says which of the two it is. It decides what is offered to learn,
// never what they may use.
func (s *Server) learnerEntitlements(ctx context.Context, userID string) (map[string]entitlements.Field, bool, error) {
	if s.pending != nil {
		_, _, waiting, err := s.pending.StartsOn(ctx, userID)
		if err != nil {
			return nil, false, err
		}
		if waiting {
			day, err := s.pending.FirstDayOfUser(ctx, userID)
			if err != nil {
				return nil, false, err
			}
			ents, err := s.entitlements.ForGroups(ctx, day.GroupIDs)
			return ents, true, err
		}
	}
	ents, err := s.entitlements.For(ctx, userID)
	return ents, false, err
}

// firstDayPath orders a person's first-day tutorials around their groups'
// pinned ones, leaving out what they have passed (none, for an invitation).
func (s *Server) firstDayPath(ctx context.Context, facts learning.Facts, audiences []string, pinned []pending.Step, userID string) ([]learning.PathStep, error) {
	cat, err := s.learning.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	progress := map[string]store.TutorialProgress{}
	if userID != "" {
		if progress, err = s.learning.Of(ctx, userID); err != nil {
			return nil, err
		}
	}
	pins := make([]learning.PathStep, len(pinned))
	for i, p := range pinned {
		pins[i] = learning.PathStep{ID: p.ID, Reason: p.Reason}
	}
	// A pass that has lapsed puts the tutorial back on the path.
	recert, now := learning.RecertOf(facts), time.Now()
	return cat.Path(facts, audiences, pins, func(id string) bool { return learning.Current(cat[id], progress[id], recert, now) }), nil
}

// ownsAnyGroup is whether someone owns a group, which puts the group-owner
// tutorials on their path.
func (s *Server) ownsAnyGroup(ctx context.Context, userID string) (bool, error) {
	if s.groups == nil {
		return false, nil
	}
	owned, _, err := s.groups.OwnedBy(ctx, userID)
	return len(owned) > 0, err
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
	p, _, _, err := s.seenPending(ctx, request.Pending.String())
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
	out, err := s.firstDayOut(ctx, day, "", p.Roles...)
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

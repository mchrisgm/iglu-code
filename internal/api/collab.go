package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// Live collaboration (spec §12.19): the owner invites, guests join and leave.
// internal/collab holds the rules.

var (
	noSession = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "This session is over, or you are not invited to it any more."}}
	noGuest   = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "They are not in this session any more."}}
	notHost   = refused{status: http.StatusForbidden, body: Error{Error: "not_owner", Message: "Only the igloo's owner can do this."}}
)

func collabRefusal(err error, missing refused) (*refused, error) {
	if errors.Is(err, collab.ErrNotFound) {
		return &missing, nil
	}
	if no, ok := errors.AsType[*collab.Problem](err); ok {
		return &refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: no.Message, Details: &map[string]any{"field": no.Field}}}, nil
	}
	return nil, err
}

// collabIgloo is the igloo with the id if it is the session's own and others
// can be invited at all.
func (s *Server) collabIgloo(ctx context.Context, id string) (igloos.Igloo, *refused, error) {
	if s.collab == nil {
		return igloos.Igloo{}, &noIgloo, nil
	}
	ig, _, no, err := s.myIgloo(ctx, id)
	return ig, no, err
}

func collabGuest(x collab.Session, g collab.Guest) CollabGuest {
	return CollabGuest{UserId: uuidOf(g.UserID), Name: g.Name, Role: CollabGuestRole(g.Role), InvitedRole: CollabRole(g.Invited), Terminal: x.Terminal(g),
		Joined: g.JoinedAt != nil, Blocked: g.Blocked, EndsAt: g.EndsAt}
}

// collabSession is a session as user sees it.
func (s *Server) collabSession(x collab.Session, user string) (CollabSession, error) {
	owner := x.Igloo.OwnerID.String()
	out := CollabSession{Id: uuidOf(x.ID), IglooId: openapi_types.UUID(x.Igloo.ID.Bytes), IglooName: x.Igloo.Name, Owner: NamedRef{Id: uuidOf(owner), Name: x.Owner},
		Mine: owner == user, StartedAt: x.StartedAt, EndsAt: x.EndsAt, Guests: []CollabGuest{}}
	for _, g := range x.Guests {
		if g.UserID == user {
			apps, err := s.collab.Apps(x, g)
			if err != nil {
				return out, err
			}
			out.You, out.Apps = new(collabGuest(x, g)), &[]CollabSessionApps{}
			for _, app := range apps {
				*out.Apps = append(*out.Apps, CollabSessionApps(app))
			}
		}
		if out.Mine || g.Here() {
			out.Guests = append(out.Guests, collabGuest(x, g))
		}
	}
	return out, nil
}

func (s *Server) iglooCollab(ctx context.Context, ig igloos.Igloo) (out IglooCollab, err error) {
	owner := ig.OwnerID.String()
	l, err := s.collab.Limits(ctx, ig)
	if err != nil {
		return out, err
	}
	out = IglooCollab{Mode: IglooCollabMode(l.Mode), Why: optional(l.Why), Audience: IglooCollabAudience(l.Audience), Terminals: l.Terminals, MaxMinutes: l.MaxMinutes, MaxGuests: collab.MaxGuests,
		Requests: []CollabRequest{}}
	if out.LockedTutorials, err = s.lockedTutorials(ctx, owner, l.Tutorials); err != nil {
		return out, err
	}
	if _, out.Approval, err = s.collab.Tickets(ctx); err != nil {
		return out, err
	}
	x, err := s.collab.Of(ctx, ig.ID)
	if err != nil {
		return out, err
	}
	if x != nil {
		mine, err := s.collabSession(*x, owner)
		if err != nil {
			return out, err
		}
		out.Session = &mine
	}
	asked, err := s.collab.Requests(ctx, ig.ID)
	if err != nil {
		return out, err
	}
	for _, r := range asked {
		out.Requests = append(out.Requests, CollabRequest{Id: uuidOf(r.ID), UserId: uuidOf(r.UserID), Name: r.Name, Role: CollabRole(r.Role), Minutes: r.Minutes, Reason: r.Reason,
			Status: CollabRequestStatus(r.Status), CreatedAt: r.CreatedAt})
	}
	return out, withTickets(ctx, s, ticketing.CollabInvite, out.Requests, func(r *CollabRequest) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket })
}

// lockedTutorials are those of ids that a person has still to pass.
func (s *Server) lockedTutorials(ctx context.Context, user string, ids []string) ([]GateTutorial, error) {
	all, err := s.gateTutorials(ctx, user, ids)
	return slices.DeleteFunc(all, func(t GateTutorial) bool { return t.Passed }), err
}

const tutorialsFirst = "Pass the tutorials your policies ask for first."

// invitingLocked says whether ig's owner has to pass a tutorial before they
// invite anybody (spec §29.3).
func (s *Server) invitingLocked(ctx context.Context, ig igloos.Igloo) (bool, error) {
	l, err := s.collab.Limits(ctx, ig)
	if err != nil {
		return false, err
	}
	locked, err := s.lockedTutorials(ctx, ig.OwnerID.String(), l.Tutorials)
	return len(locked) > 0, err
}

// GetIglooCollab shows an igloo's owner who is in it.
func (s *Server) GetIglooCollab(ctx context.Context, request GetIglooCollabRequestObject) (GetIglooCollabResponseObject, error) {
	ig, no, err := s.collabIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	out, err := s.iglooCollab(ctx, ig)
	return GetIglooCollab200JSONResponse(out), err
}

// ListCollabPeople finds people an igloo's owner may invite.
func (s *Server) ListCollabPeople(ctx context.Context, request ListCollabPeopleRequestObject) (ListCollabPeopleResponseObject, error) {
	ig, no, err := s.collabIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	people, err := s.collab.Candidates(ctx, ig, strings.TrimSpace(deref(request.Params.Q)))
	if err != nil {
		return nil, err
	}
	out := ListCollabPeople200JSONResponse{People: make([]struct {
		Id      openapi_types.UUID `json:"id"`
		Name    string             `json:"name"`
		Outside bool               `json:"outside"`
	}, len(people))}
	for i, p := range people {
		out.People[i].Id, out.People[i].Name, out.People[i].Outside = uuidOf(p.ID), p.Name, p.Outside
	}
	return out, nil
}

// InviteToIgloo asks people into the caller's running igloo.
func (s *Server) InviteToIgloo(ctx context.Context, request InviteToIglooRequestObject) (InviteToIglooResponseObject, error) {
	ig, no, err := s.collabIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if locked, err := s.invitingLocked(ctx, ig); err != nil {
		return nil, err
	} else if locked {
		return refused{status: http.StatusForbidden, body: Error{Error: "tutorials", Message: tutorialsFirst}}, nil
	}
	b := request.Body
	in := collab.Invitation{Role: string(b.Role), Minutes: b.Minutes, Reason: deref(b.Reason)}
	for _, id := range b.UserIds {
		in.People = append(in.People, id.String())
	}
	got, err := s.collab.Invite(ctx, ig, in)
	if err != nil {
		no, err := collabRefusal(err, noSession)
		if err != nil {
			return nil, err
		}
		return *no, nil
	}
	s.invited(ctx, ig, got, "")
	for _, r := range got.Waiting {
		s.record(ctx, audit.Event{Action: "collab.request", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"request_id": r.ID, "user_id": r.UserID, "role": r.Role, "minutes": r.Minutes, "reason": r.Reason}})
	}
	out, err := s.iglooCollab(ctx, ig)
	return InviteToIgloo201JSONResponse(out), err
}

// invited records and tells who was invited. ticket is the one that allowed
// it, if one did.
func (s *Server) invited(ctx context.Context, ig igloos.Igloo, got collab.Invited, ticket string) {
	for _, g := range got.Guests {
		e := audit.Event{Action: "collab.invite", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"session_id": got.Session, "user_id": g.UserID, "role": g.Invited, "ends_at": g.EndsAt.UTC().Format(time.RFC3339)}}
		if ticket != "" {
			e.Details["ticket"] = ticket
		}
		s.record(ctx, e)
		what := "work"
		if g.Role == collab.Watch {
			what = "watch"
		}
		s.tell(ctx, []string{g.UserID}, notify.Notice{Kind: notify.CollabInvited, Link: "/sessions/" + got.Session, Title: got.Owner + " invited you to " + what + " in the igloo " + ig.Name,
			Body: "You can join for " + minutes(int(time.Until(g.EndsAt).Round(time.Minute).Minutes())) + "."})
	}
}

// WithdrawCollabRequest takes back an invitation that waits.
func (s *Server) WithdrawCollabRequest(ctx context.Context, request WithdrawCollabRequestRequestObject) (WithdrawCollabRequestResponseObject, error) {
	ig, no, err := s.collabIgloo(ctx, request.Id.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	r, err := s.collab.Withdraw(ctx, ig, request.Invitation.String())
	if errors.Is(err, collab.ErrNotFound) {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "That invitation has been decided or taken back already."}}, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "collab.request_withdraw", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"request_id": r.ID, "user_id": r.UserID}})
	return WithdrawCollabRequest204Response{}, nil
}

// ListCollabSessions lists the sessions the caller is invited into.
func (s *Server) ListCollabSessions(ctx context.Context, _ ListCollabSessionsRequestObject) (ListCollabSessionsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	out := ListCollabSessions200JSONResponse{Sessions: []CollabSession{}}
	if s.collab == nil {
		return out, nil
	}
	all, err := s.collab.With(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		one, err := s.collabSession(x, session.UserID)
		if err != nil {
			return nil, err
		}
		out.Sessions = append(out.Sessions, one)
	}
	return out, nil
}

// collabOf finds a session of the caller's, as its owner or one of its guests.
func (s *Server) collabOf(ctx context.Context, id string) (x collab.Session, me string, no *refused, err error) {
	session, ok := currentSession(ctx)
	switch {
	case !ok:
		return x, "", &notSignedIn, nil
	case s.collab == nil:
		return x, "", &noSession, nil
	}
	x, err = s.collab.Get(ctx, session.UserID, id, false)
	if errors.Is(err, collab.ErrNotFound) {
		return x, "", &noSession, nil
	}
	return x, session.UserID, nil, err
}

// hostedBy is collabOf for what only the igloo's owner may do.
func (s *Server) hostedBy(ctx context.Context, id string) (x collab.Session, no *refused, err error) {
	x, me, no, err := s.collabOf(ctx, id)
	if err == nil && no == nil && x.Igloo.OwnerID.String() != me {
		no = &notHost
	}
	return x, no, err
}

// operates finds a session that is not the caller's, and says whether they may
// take its guests out from the live console (spec §19.5).
func (s *Server) operates(ctx context.Context, id string) (x collab.Session, may bool, err error) {
	session, _ := currentSession(ctx)
	x, err = s.collab.ByID(ctx, id)
	if errors.Is(err, collab.ErrNotFound) {
		return x, false, nil
	} else if err != nil {
		return x, false, err
	}
	_, _, may, err = s.iglooFor(ctx, session, x.Igloo.ID.String(), "igloos.control")
	return x, may, err
}

// GetCollabSession is one session of the caller's.
func (s *Server) GetCollabSession(ctx context.Context, request GetCollabSessionRequestObject) (GetCollabSessionResponseObject, error) {
	x, me, no, err := s.collabOf(ctx, request.Session.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	out, err := s.collabSession(x, me)
	return GetCollabSession200JSONResponse(out), err
}

// JoinCollabSession brings the caller into a session they are invited to.
func (s *Server) JoinCollabSession(ctx context.Context, request JoinCollabSessionRequestObject) (JoinCollabSessionResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return notSignedIn, nil
	}
	if s.collab == nil {
		return noSession, nil
	}
	x, fresh, err := s.collab.Join(ctx, session.UserID, request.Session.String())
	if errors.Is(err, collab.ErrNotFound) {
		return noSession, nil
	}
	if err != nil {
		return nil, err
	}
	if g, _ := x.Guest(session.UserID); fresh {
		s.record(ctx, collabEvent("collab.join", x, g))
	}
	out, err := s.collabSession(x, session.UserID)
	return JoinCollabSession200JSONResponse(out), err
}

func collabEvent(action string, x collab.Session, g collab.Guest) audit.Event {
	return audit.Event{Action: action, TargetType: "igloo", TargetID: x.Igloo.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"session_id": x.ID, "user_id": g.UserID, "role": g.Role}}
}

// EndCollabSession ends a session for everyone.
func (s *Server) EndCollabSession(ctx context.Context, request EndCollabSessionRequestObject) (EndCollabSessionResponseObject, error) {
	x, no, err := s.hostedBy(ctx, request.Session.String())
	if err == nil && no == nil {
		no, err = collabRefusal(s.collab.End(ctx, x), noSession)
	}
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	s.record(ctx, audit.Event{Action: "collab.end", TargetType: "igloo", TargetID: x.Igloo.ID.String(), Outcome: audit.Success, Details: map[string]any{"session_id": x.ID, "reason": "owner"}})
	return EndCollabSession204Response{}, nil
}

// SetCollabRole changes what a guest may do.
func (s *Server) SetCollabRole(ctx context.Context, request SetCollabRoleRequestObject) (SetCollabRoleResponseObject, error) {
	x, no, err := s.hostedBy(ctx, request.Session.String())
	if err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	guest, role := request.User.String(), string(request.Body.Role)
	was, err := s.collab.SetRole(ctx, x, guest, role)
	if err == nil {
		x, err = s.collab.Get(ctx, x.Igloo.OwnerID.String(), x.ID, false)
	}
	if no, err := collabRefusal(err, noGuest); err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	if was.Invited != role {
		e := collabEvent("collab.role", x, was)
		e.Details["role"], e.Details["was"] = role, was.Invited
		s.record(ctx, e)
	}
	out, err := s.collabSession(x, x.Igloo.OwnerID.String())
	return SetCollabRole200JSONResponse(out), err
}

// RemoveCollabGuest takes a guest out, or lets them leave.
func (s *Server) RemoveCollabGuest(ctx context.Context, request RemoveCollabGuestRequestObject) (RemoveCollabGuestResponseObject, error) {
	x, me, no, err := s.collabOf(ctx, request.Session.String())
	operator := false
	if err == nil && no == &noSession && s.collab != nil {
		x, operator, err = s.operates(ctx, request.Session.String())
	}
	if err != nil {
		return nil, err
	} else if no != nil && !operator {
		return *no, nil
	}
	guest, e := request.User.String(), audit.Event{}
	switch {
	case operator, me == x.Igloo.OwnerID.String():
		var g collab.Guest
		if g, err = s.collab.Remove(ctx, x, guest); err == nil {
			e = collabEvent("collab.remove", x, g)
			e.Details["owner"] = x.Igloo.OwnerID.String()
		}
	case me == guest:
		var g collab.Guest
		if x, g, err = s.collab.Leave(ctx, me, x.ID); err == nil {
			e = collabEvent("collab.leave", x, g)
			if e.Details["reason"] = "left"; g.JoinedAt == nil {
				e.Details["reason"] = "declined"
			}
		}
	default:
		return notHost, nil
	}
	if no, err := collabRefusal(err, noGuest); err != nil {
		return nil, err
	} else if no != nil {
		return *no, nil
	}
	s.record(ctx, e)
	return RemoveCollabGuest204Response{}, nil
}

// collabDecided carries out what a ticket decided about an invitation: an
// approved one goes out if the igloo still runs, and its owner is told.
func (s *Server) collabDecided(ctx context.Context, r collab.Request, ticket string) error {
	ig, err := s.igloos.Get(ctx, r.Igloo.String())
	if err != nil {
		return err
	}
	action := map[bool]string{true: "collab.approve", false: "collab.reject"}[r.Status == "approved"]
	s.record(ctx, audit.Event{Action: action, TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"request_id": r.ID, "user_id": r.UserID, "role": r.Role, "minutes": r.Minutes, "ticket": ticket}})
	n := notify.Notice{Kind: notify.CollabDecided, Link: "/igloos/" + ig.ID.String(), Severity: "warning", Title: "You may not invite " + r.Name + " into " + ig.Name, Body: "Ticket " + ticket + " was rejected."}
	if r.Status == "approved" {
		n.Severity, n.Title = "", "You may invite "+r.Name+" into "+ig.Name
		locked, err := s.invitingLocked(ctx, ig)
		if err != nil {
			return err
		}
		var got collab.Invited
		if locked {
			err = &collab.Problem{Message: tutorialsFirst}
		} else {
			got, err = s.collab.Invite(ctx, ig, collab.Invitation{People: []string{r.UserID}, Role: r.Role, Minutes: r.Minutes})
		}
		if no, ok := errors.AsType[*collab.Problem](err); ok {
			n.Body = "Ticket " + ticket + " was approved. " + no.Message + " Then invite them again, within a week."
		} else if err != nil {
			return err
		} else {
			n.Title, n.Body = r.Name+" is invited into "+ig.Name, "Ticket "+ticket+" was approved."
			s.invited(ctx, ig, got, ticket)
		}
	}
	s.tell(ctx, []string{r.Owner}, n)
	return nil
}

func (r refused) VisitGetIglooCollabResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitListCollabPeopleResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitInviteToIglooResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitWithdrawCollabRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitListCollabSessionsResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitGetCollabSessionResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitJoinCollabSessionResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitEndCollabSessionResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitSetCollabRoleResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitRemoveCollabGuestResponse(w http.ResponseWriter) error     { return r.write(w) }

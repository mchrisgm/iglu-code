package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// preprovisionReach is what the caller may pre-provision into (spec §4.2):
// everywhere, or the groups their users.preprovision role covers and the
// groups they own.
type preprovisionReach struct {
	everywhere bool
	groups     map[string]bool
}

func (s *Server) preprovisionReach(ctx context.Context, user string, held roles.Permissions) (preprovisionReach, error) {
	r := preprovisionReach{groups: map[string]bool{}}
	var scopes []roles.Scope
	r.everywhere, _, scopes = held.Reach("users.preprovision")
	if r.everywhere {
		return r, nil
	}
	in, err := s.roles.GroupsIn(ctx, scopes)
	if err != nil {
		return r, err
	}
	for _, g := range in {
		r.groups[g] = true
	}
	owned, _, err := s.groups.OwnedBy(ctx, user)
	for g := range owned {
		r.groups[g] = true
	}
	return r, err
}

// sees is whether the caller may see an invitation: one they made, or one
// into a group they may pre-provision into.
func (r preprovisionReach) sees(p pending.Person, user string) bool {
	if r.everywhere || p.InvitedBy == user {
		return true
	}
	return slices.ContainsFunc(p.Groups, func(m pending.Membership) bool { return r.groups[m.GroupID] })
}

// covers is whether the caller may change or revoke an invitation: both act
// on the whole of it, whoever made it, so one that holds a role or a group
// outside their reach is not theirs to touch (spec §4.1).
func (r preprovisionReach) covers(p pending.Person) bool {
	return r.everywhere || len(p.Roles) == 0 && !slices.ContainsFunc(p.Groups, func(m pending.Membership) bool { return !r.groups[m.GroupID] })
}

// checkInvite refuses an invitation the caller may not make (spec §4.2):
// a group outside their reach or the built-in one, a role they could not
// give (§4.1), roles for an account the admin account rule switches off,
// or groups on both sides of an information barrier (§5.9).
func (s *Server) checkInvite(ctx context.Context, user string, held roles.Permissions, d pending.Draft) (*pending.Problem, error) {
	if s.home != nil {
		return &pending.Problem{Code: "forbidden", Message: onePerson}, nil
	}
	reach, err := s.preprovisionReach(ctx, user, held)
	if err != nil {
		return nil, err
	}
	if !reach.everywhere && len(d.Groups) == 0 {
		return &pending.Problem{Code: "forbidden", Message: "Name at least one of the groups you look after.", Field: "groups"}, nil
	}
	var ids []string
	for _, m := range d.Groups {
		g, err := s.groups.Get(ctx, m.GroupID)
		if err != nil {
			return &pending.Problem{Code: "invalid", Message: "There is no group with one of those ids.", Field: "groups"}, nil //nolint:nilerr // the refusal says it
		}
		if g.Builtin {
			return &pending.Problem{Code: "invalid", Message: g.Name + " holds everyone already.", Field: "groups"}, nil
		}
		if !reach.everywhere && !reach.groups[m.GroupID] {
			return &pending.Problem{Code: "forbidden", Message: "You may invite people only into groups you look after; " + g.Name + " is not one of them.", Field: "groups"}, nil
		}
		ids = append(ids, m.GroupID)
	}
	// A group that holds a role gives it at first sign-in, so the same rule
	// as for adding a member by hand applies (spec §4.1).
	if err := s.roles.MayJoin(ctx, user, held, ids, roles.Joining{}); err != nil {
		var p *roles.Problem
		if errors.As(err, &p) {
			return &pending.Problem{Code: "forbidden", Message: p.Message, Field: "groups"}, nil
		}
		return nil, err
	}
	if len(d.Roles) > 0 {
		if !reach.everywhere {
			return &pending.Problem{Code: "forbidden", Message: "Giving roles in an invitation needs users.preprovision for the whole organisation.", Field: "roles"}, nil
		}
		email, _ := pending.NormaliseEmail(d.Email)
		if !s.roles.MatchesAccountRule(ctx, email) {
			return &pending.Problem{Code: "invalid", Message: "This account does not match the admin account rule (ADMIN_UPN_PATTERN), so a role given to it would be inactive. Invite the person's admin account.", Field: "roles"}, nil
		}
		for _, r := range d.Roles {
			var sc roles.Scope
			if err := json.Unmarshal(r.Scope, &sc); err != nil {
				return &pending.Problem{Code: "invalid", Message: "A role's scope is not valid.", Field: "roles"}, nil //nolint:nilerr // the refusal says it
			}
			if _, err := s.roles.CheckGive(ctx, held, roles.NewAssignment{RoleID: r.RoleID, PrincipalType: roles.PrincipalUser, Scope: sc}); err != nil {
				var p *roles.Problem
				if errors.As(err, &p) {
					code := "invalid"
					if p.Code == "escalation" {
						code = "forbidden"
					}
					return &pending.Problem{Code: code, Message: p.Message, Field: "roles"}, nil
				}
				return nil, err
			}
		}
	}
	if s.barriers != nil {
		split, err := s.barriers.Splits(ctx, ids)
		if err != nil {
			return nil, err
		}
		if len(split) > 0 {
			return &pending.Problem{Code: "barrier", Message: "These groups would put the person on both sides of the information barrier " + strings.Join(split, ", ") + ".", Field: "groups"}, nil
		}
	}
	return nil, nil
}

var pendingRefusals = map[string]int{
	"not_found": http.StatusNotFound, "stale": http.StatusConflict, "taken": http.StatusConflict, "exists": http.StatusConflict,
	"invalid": http.StatusUnprocessableEntity, "forbidden": http.StatusForbidden, "barrier": http.StatusForbidden,
}

func pendingRefusal(err error) (refused, bool) {
	var p *pending.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	r := refused{status: pendingRefusals[p.Code], body: Error{Error: p.Code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetPendingUserResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreatePendingUserResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangePendingUserResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitRevokePendingUserResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitLookUpPendingUserResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitMessagePendingUserTicketResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// pendingDraft is an invitation from a request body.
func pendingDraft(b PendingUserDraft) pending.Draft {
	d := pending.Draft{Email: b.Email, GitHubLogin: deref(b.GithubLogin), WelcomeNote: deref(b.WelcomeNote), Note: deref(b.Note), ExpiresAt: b.ExpiresAt}
	if b.Persona != nil {
		d.Persona = string(*b.Persona)
	}
	if b.ActiveFrom != nil {
		d.ActiveFrom = &b.ActiveFrom.Time
	}
	if b.Groups != nil {
		for _, m := range *b.Groups {
			d.Groups = append(d.Groups, pending.Membership{GroupID: m.GroupId.String(), ExpiresAt: m.ExpiresAt})
		}
	}
	if b.Roles != nil {
		for _, r := range *b.Roles {
			scope, _ := json.Marshal(scopeIn(r.Scope)) // a struct of strings always marshals
			d.Roles = append(d.Roles, pending.Role{RoleID: r.RoleId.String(), Scope: scope})
		}
	}
	return d
}

// scopeIn is an assignment scope from a request.
func scopeIn(in AssignmentScope) roles.Scope {
	sc := roles.Scope{Type: string(in.Type), IncludeDescendants: deref(in.IncludeDescendants)}
	if in.GroupIds != nil {
		sc.GroupIDs = *ids(in.GroupIds)
	}
	if in.Values != nil {
		sc.Values = *in.Values
	}
	return sc
}

func pendingRow(p pending.Person, canChange bool) PendingUser {
	out := PendingUser{Id: uuidOf(p.ID), Email: p.Email, GithubLogin: p.GitHubLogin, DisplayName: p.DisplayName, Department: p.Department,
		Persona: p.Persona, WelcomeNote: p.WelcomeNote, Note: p.Note, ExpiresAt: p.ExpiresAt, InvitedByName: p.InvitedByName,
		Status: PendingUserStatus(p.Status), ClaimedAt: p.ClaimedAt, MatchMethod: p.MatchMethod, Lookup: PendingUserLookup(p.LookupResult),
		LastLookupAt: p.LastLookupAt, Flagged: p.Flagged(time.Now()), CanChange: canChange && p.Status == pending.Pending, Version: p.Version, CreatedAt: p.CreatedAt, Groups: []PendingMembership{}, Roles: []PendingRole{}}
	if p.ActiveFrom != nil {
		out.ActiveFrom = &openapi_types.Date{Time: *p.ActiveFrom}
	}
	if p.ClaimedUserID != "" {
		id := uuidOf(p.ClaimedUserID)
		out.ClaimedUserId = &id
	}
	for _, m := range p.Groups {
		out.Groups = append(out.Groups, PendingMembership{GroupId: uuidOf(m.GroupID), GroupName: &m.GroupName, ExpiresAt: m.ExpiresAt})
	}
	for _, r := range p.Roles {
		var sc roles.Scope
		_ = json.Unmarshal(r.Scope, &sc) // stored by Create from a roles.Scope
		out.Roles = append(out.Roles, PendingRole{RoleId: uuidOf(r.RoleID), RoleName: &r.RoleName, Scope: scopeOut(sc)})
	}
	return out
}

func pendingEvent(action string, p pending.Person) audit.Event {
	groups := make([]string, len(p.Groups))
	for i, m := range p.Groups {
		groups[i] = m.GroupID
	}
	roleIDs := make([]string, len(p.Roles))
	for i, r := range p.Roles {
		roleIDs[i] = r.RoleID
	}
	return audit.Event{Action: action, TargetType: "pending_user", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"groups": groups, "roles": roleIDs, "github_login": p.GitHubLogin, "persona": p.Persona,
			"active_from": p.ActiveFrom, "expires_at": p.ExpiresAt, "lookup": p.LookupResult}}
}

// ListPendingUsers lists the invitations the caller may see (spec §4.2).
func (s *Server) ListPendingUsers(ctx context.Context, _ ListPendingUsersRequestObject) (ListPendingUsersResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	reach, err := s.preprovisionReach(ctx, session.UserID, held)
	if err != nil {
		return nil, err
	}
	all, err := s.pending.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListPendingUsers200JSONResponse{PendingUsers: []PendingUser{}}
	for _, p := range all {
		if reach.sees(p, session.UserID) {
			out.PendingUsers = append(out.PendingUsers, pendingRow(p, reach.covers(p)))
		}
	}
	return out, nil
}

// seenPending is the invitation id when the caller may see it, and whether
// they may change it.
func (s *Server) seenPending(ctx context.Context, id string) (p pending.Person, held roles.Permissions, covered bool, err error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return p, held, false, err
	}
	if p, err = s.pending.Get(ctx, id); err != nil {
		return p, held, false, err
	}
	reach, err := s.preprovisionReach(ctx, session.UserID, held)
	if err != nil {
		return p, held, false, err
	}
	if !reach.sees(p, session.UserID) {
		return p, held, false, pending.ErrNotFound
	}
	return p, held, reach.covers(p), nil
}

// errBeyond refuses to change or revoke an invitation wider than the
// caller's reach.
var errBeyond = &pending.Problem{Code: "forbidden", Message: "This invitation also gives a role or a group outside yours. Ask an admin for the whole organisation."}

// GetPendingUser returns one invitation.
func (s *Server) GetPendingUser(ctx context.Context, request GetPendingUserRequestObject) (GetPendingUserResponseObject, error) {
	p, _, covered, err := s.seenPending(ctx, request.Pending.String())
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := pendingRow(p, covered)
	if p.Status == pending.Pending {
		message, err := s.inviteMessage(ctx, p)
		if err != nil {
			return nil, err
		}
		connected, err := s.tickets.Connected(ctx)
		if err != nil {
			return nil, err
		}
		out.InviteMessage, out.TakesTicket = &message, &connected
	}
	return GetPendingUser200JSONResponse(out), nil
}

// inviteMessage is the note for a person invited before their first sign-in
// (spec §4.2): where Iglu is, how to sign in, and the welcome note.
func (s *Server) inviteMessage(ctx context.Context, p pending.Person) (string, error) {
	company, err := s.identity.Company(ctx)
	if err != nil {
		return "", err
	}
	text := "Hello,\n\nYou have been set up on Iglu, the firm's development environment: " + s.baseURL + "\n\n"
	if p.GitHubLogin != "" {
		text += "Sign in with GitHub as " + p.GitHubLogin + "."
	} else {
		text += "Sign in with your firm " + s.providerName(company) + " account, " + p.Email + "."
	}
	if p.ActiveFrom != nil {
		text += "\nYour access starts on " + p.ActiveFrom.Format("2 January 2006") + "."
	}
	if p.WelcomeNote != "" {
		text += "\n\n" + p.WelcomeNote
	}
	return text, nil
}

// MessagePendingUserTicket adds an open invitation's message to a ticket that
// the onboarding already has (spec §4.2, §13.5).
func (s *Server) MessagePendingUserTicket(ctx context.Context, request MessagePendingUserTicketRequestObject) (MessagePendingUserTicketResponseObject, error) {
	p, _, covered, err := s.seenPending(ctx, request.Pending.String())
	if err == nil && !covered {
		err = errBeyond
	}
	if err == nil && p.Status != pending.Pending {
		err = pending.ErrStale
	}
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	message, err := s.inviteMessage(ctx, p)
	if err != nil {
		return nil, err
	}
	ticket, in, err := s.tickets.CommentOn(ctx, request.Body.Number, message)
	if r, ok := ticketRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "pending_user.message_ticket", TargetType: "pending_user", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"connection": in.ID, "ticket": ticket.Number}})
	return MessagePendingUserTicket200JSONResponse{ConnectionName: in.Name, Number: ticket.Number, Url: ticket.URL}, nil
}

// CreatePendingUser sets someone up before their first sign-in and looks
// them up in the directory (spec §4.2).
func (s *Server) CreatePendingUser(ctx context.Context, request CreatePendingUserRequestObject) (CreatePendingUserResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	d := pendingDraft(*request.Body)
	p, err := s.invite(ctx, session.UserID, held, d)
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return CreatePendingUser201JSONResponse(pendingRow(p, true)), nil
}

// invite checks, stores and looks up a new invitation by user.
func (s *Server) invite(ctx context.Context, user string, held roles.Permissions, d pending.Draft) (pending.Person, error) {
	if refusal, err := s.checkInvite(ctx, user, held, d); err != nil || refusal != nil {
		if refusal != nil {
			return pending.Person{}, refusal
		}
		return pending.Person{}, err
	}
	email, ok := pending.NormaliseEmail(d.Email)
	if ok {
		taken, err := s.pending.UserWithEmail(ctx, email)
		if err != nil {
			return pending.Person{}, err
		}
		if taken {
			return pending.Person{}, pending.ErrSignedIn
		}
	}
	found, result, err := s.pending.Look(ctx, s.directory, "", user, email)
	if err != nil {
		return pending.Person{}, err
	}
	var p pending.Person
	err = s.together(ctx, func(ctx context.Context) (err error) {
		if p, err = s.pending.Create(ctx, user, d); err != nil {
			return err
		}
		if err := s.pending.Record(ctx, p.ID, found, result); err != nil {
			return err
		}
		if p, err = s.pending.Get(ctx, p.ID); err != nil {
			return err
		}
		s.record(ctx, pendingEvent("pending_user.invite", p))
		return nil
	})
	return p, err
}

// ChangePendingUser rewrites an open invitation (spec §4.2).
func (s *Server) ChangePendingUser(ctx context.Context, request ChangePendingUserRequestObject) (ChangePendingUserResponseObject, error) {
	was, held, covered, err := s.seenPending(ctx, request.Pending.String())
	if err == nil && !covered {
		err = errBeyond
	}
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(request.Body) // generated from the same schema
	var b PendingUserDraft
	_ = json.Unmarshal(raw, &b)
	d := pendingDraft(b)
	d.Email = was.Email
	session, _ := currentSession(ctx)
	if refusal, err := s.checkInvite(ctx, session.UserID, held, d); err != nil {
		return nil, err
	} else if refusal != nil {
		r, _ := pendingRefusal(refusal)
		return r, nil
	}
	p, err := s.pending.Change(ctx, was.ID, request.Body.Version, d)
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, pendingEvent("pending_user.change", p))
	return ChangePendingUser200JSONResponse(pendingRow(p, true)), nil
}

// RevokePendingUser closes an open invitation (spec §4.2).
func (s *Server) RevokePendingUser(ctx context.Context, request RevokePendingUserRequestObject) (RevokePendingUserResponseObject, error) {
	p, _, covered, err := s.seenPending(ctx, request.Pending.String())
	if err == nil && !covered {
		err = errBeyond
	}
	if err == nil {
		err = s.pending.Revoke(ctx, p.ID)
	}
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "pending_user.revoke", TargetType: "pending_user", TargetID: p.ID, Outcome: audit.Success})
	return RevokePendingUser204Response{}, nil
}

// LookUpPendingUser asks the directory about an open invitation again.
func (s *Server) LookUpPendingUser(ctx context.Context, request LookUpPendingUserRequestObject) (LookUpPendingUserResponseObject, error) {
	p, _, covered, err := s.seenPending(ctx, request.Pending.String())
	if err == nil && p.Status != pending.Pending {
		err = pending.ErrStale
	}
	var found pending.Found
	var result string
	if err == nil {
		session, _ := currentSession(ctx)
		found, result, err = s.pending.Look(ctx, s.directory, p.ID, session.UserID, p.Email)
	}
	if err == nil {
		err = s.recording(ctx, audit.Event{Action: "pending_user.lookup", TargetType: "pending_user", TargetID: p.ID, Outcome: audit.Success,
			Details: map[string]any{"result": result, "at": time.Now().UTC()}},
			func(ctx context.Context) error { return s.pending.Record(ctx, p.ID, found, result) })
	}
	if err == nil {
		p, err = s.pending.Get(ctx, p.ID)
	}
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return LookUpPendingUser200JSONResponse(pendingRow(p, covered)), nil
}

func (r refused) VisitInvitePendingMemberResponse(w http.ResponseWriter) error { return r.write(w) }

// InvitePendingMember invites someone into one group before their first
// sign-in: the group owners' way in (spec §4.2). Someone already invited
// gets the group added to their invitation.
func (s *Server) InvitePendingMember(ctx context.Context, request InvitePendingMemberRequestObject) (InvitePendingMemberResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	b, group := request.Body, request.Group.String()
	d := pending.Draft{Email: b.Email, GitHubLogin: deref(b.GithubLogin), WelcomeNote: deref(b.WelcomeNote),
		Groups: []pending.Membership{{GroupID: group, ExpiresAt: b.ExpiresAt}}}
	if b.Persona != nil {
		d.Persona = string(*b.Persona)
	}
	if b.ActiveFrom != nil {
		d.ActiveFrom = &b.ActiveFrom.Time
	}
	p, err := s.inviteInto(ctx, session.UserID, held, d)
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	reach, err := s.preprovisionReach(ctx, session.UserID, held)
	if err != nil {
		return nil, err
	}
	return InvitePendingMember201JSONResponse(pendingRow(p, reach.covers(p))), nil
}

// checkInto is every refusal inviteInto would give for d, without changing
// anything, and the open invitation d would join, if there is one.
func (s *Server) checkInto(ctx context.Context, user string, held roles.Permissions, d pending.Draft) (pending.Person, bool, error) {
	email, _ := pending.NormaliseEmail(d.Email)
	was, open, err := s.pending.OpenFor(ctx, email)
	if err != nil {
		return was, open, err
	}
	// Already invited: this group joins the invitation, checked on its own
	// and, for barriers, with the groups it already holds.
	if refusal, err := s.checkInvite(ctx, user, held, pending.Draft{Email: email, Groups: d.Groups}); err != nil || refusal != nil {
		if refusal != nil {
			return was, open, refusal
		}
		return was, open, err
	}
	if !open {
		taken, err := s.pending.UserWithEmail(ctx, email)
		if err == nil && taken {
			err = pending.ErrSignedIn
		}
		return was, open, err
	}
	ids := []string{d.Groups[0].GroupID}
	for _, m := range was.Groups {
		ids = append(ids, m.GroupID)
	}
	if s.barriers != nil {
		split, err := s.barriers.Splits(ctx, ids)
		if err != nil {
			return was, open, err
		}
		if len(split) > 0 {
			return was, open, &pending.Problem{Code: "barrier", Message: "With the groups they are already invited into, this would put the person on both sides of the information barrier " + strings.Join(split, ", ") + ".", Field: "groups"}
		}
	}
	return was, open, nil
}

func (s *Server) inviteInto(ctx context.Context, user string, held roles.Permissions, d pending.Draft) (pending.Person, error) {
	was, open, err := s.checkInto(ctx, user, held, d)
	if err != nil {
		return was, err
	}
	if !open {
		return s.invite(ctx, user, held, d)
	}
	var p pending.Person
	err = s.together(ctx, func(ctx context.Context) (err error) {
		if p, err = s.pending.AddGroup(ctx, was.ID, d.Groups[0].GroupID, d.Groups[0].ExpiresAt); err == nil {
			s.record(ctx, pendingEvent("pending_user.change", p))
		}
		return err
	})
	return p, err
}

func (r refused) VisitRemovePendingMemberResponse(w http.ResponseWriter) error { return r.write(w) }

// RemovePendingMember takes someone who has not signed in yet out of one
// group: the owner's way back from InvitePendingMember (spec §4.2). Only an
// invitation that then gives nothing is revoked; the rest of it stays.
func (s *Server) RemovePendingMember(ctx context.Context, request RemovePendingMemberRequestObject) (RemovePendingMemberResponseObject, error) {
	group := request.Group.String()
	p, err := s.pending.Get(ctx, request.Pending.String())
	if err == nil && (p.Status != pending.Pending || !slices.ContainsFunc(p.Groups, func(m pending.Membership) bool { return m.GroupID == group })) {
		err = pending.ErrNotFound
	}
	if err == nil {
		err = s.pending.RemoveGroup(ctx, p.ID, group)
	}
	if err == nil {
		p, err = s.pending.Get(ctx, p.ID)
	}
	// Only once the group is off is it known that nothing is left: another
	// admin may have added one meanwhile.
	action := "pending_user.change"
	if err == nil && len(p.Groups) == 0 && len(p.Roles) == 0 {
		action, err = "pending_user.revoke", s.pending.Revoke(ctx, p.ID)
	}
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	e := pendingEvent(action, p)
	e.Details["removed_from"] = group
	s.record(ctx, e)
	return RemovePendingMember204Response{}, nil
}

func (r refused) VisitImportPendingUsersResponse(w http.ResponseWriter) error { return r.write(w) }

// ImportPendingUsers checks, then invites, the people in a CSV file (spec
// §4.2): every row as one invitation is checked, and with apply either
// every row is invited or none.
func (s *Server) ImportPendingUsers(ctx context.Context, request ImportPendingUsersRequestObject) (ImportPendingUsersResponseObject, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	parsed, err := pending.ParseCSV(request.Body.Csv)
	if r, ok := pendingRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	drafts, rows, err := s.importRows(ctx, session.UserID, held, parsed)
	if err != nil {
		return nil, err
	}
	out := ImportPendingUsers200JSONResponse{Rows: rows}
	if !deref(request.Body.Apply) {
		if err := s.lookUpRows(ctx, session.UserID, drafts, out.Rows); err != nil {
			return nil, err
		}
		return out, nil
	}
	for _, row := range rows {
		if row.Status == PendingImportRowStatusError {
			return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid_rows",
				Message: fmt.Sprintf("Line %d: %s Fix the file and check it again; nobody was invited.", row.Line, deref(row.Message))}}, nil
		}
	}
	// shortcut: each row is its own transaction, so a row that fails after the
	// check (someone signed in meanwhile) leaves the rows before it invited;
	// the answer says which. One transaction needs the lookups outside it.
	for i, d := range drafts {
		p, err := s.invite(ctx, session.UserID, held, d)
		if problem, ok := pendingRefusal(err); ok {
			out.Rows[i].Status, out.Rows[i].Message = PendingImportRowStatusError, &problem.body.Message
			continue
		}
		if err != nil {
			return nil, err
		}
		out.Rows[i].Lookup = &p.LookupResult
		out.Invited++
	}
	return out, nil
}

// lookUpRows asks the directory about each row of a preview that passed, so
// it shows who resolved and who is new (spec §4.2). Someone who turns out to
// use Iglu already, or to be invited under another address, is a conflict.
func (s *Server) lookUpRows(ctx context.Context, user string, drafts []pending.Draft, rows []PendingImportRow) error {
	for i, d := range drafts {
		if rows[i].Status != PendingImportRowStatusOk {
			continue
		}
		email, _ := pending.NormaliseEmail(d.Email)
		found, result, err := s.pending.Look(ctx, s.directory, "", user, email)
		if problem, ok := pendingRefusal(err); ok {
			field := "email"
			rows[i].Status, rows[i].Field, rows[i].Message = PendingImportRowStatusError, &field, &problem.body.Message
			continue
		}
		if err != nil {
			return err
		}
		rows[i].Lookup = &result
		if result == pending.LookupFound {
			rows[i].DisplayName, rows[i].Department = &found.Name, &found.Department
		}
	}
	return nil
}

// importRows turns parsed rows into invitations, naming groups and roles
// by name, and checks each one without changing anything.
func (s *Server) importRows(ctx context.Context, user string, held roles.Permissions, parsed []pending.CSVRow) ([]pending.Draft, []PendingImportRow, error) {
	groupList, err := s.groups.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	groupIDs := map[string]string{}
	for _, g := range groupList {
		groupIDs[strings.ToLower(g.Name)] = g.ID
	}
	roleList, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, nil, err
	}
	roleIDs := map[string]string{}
	for _, r := range roleList {
		roleIDs[strings.ToLower(r.Role.Name)] = r.ID
	}
	global, _ := json.Marshal(roles.Scope{Type: "global"}) // a struct of strings always marshals
	seen := map[string]int{}
	drafts := make([]pending.Draft, len(parsed))
	rows := make([]PendingImportRow, len(parsed))
	for i, c := range parsed {
		row := PendingImportRow{Line: c.Line, Email: c.Email, Status: PendingImportRowStatusOk, Groups: c.Groups, Roles: c.Roles}
		if row.Groups == nil {
			row.Groups = []string{}
		}
		if row.Roles == nil {
			row.Roles = []string{}
		}
		fail := func(field, message string) {
			row.Status, row.Field, row.Message = PendingImportRowStatusError, &field, &message
		}
		d := pending.Draft{Email: c.Email, GitHubLogin: c.GitHubLogin, Persona: c.Persona, WelcomeNote: c.WelcomeNote, Note: c.Note}
		for _, name := range c.Groups {
			id, ok := groupIDs[strings.ToLower(name)]
			if !ok {
				fail("groups", "There is no group called "+name+".")
				break
			}
			d.Groups = append(d.Groups, pending.Membership{GroupID: id})
		}
		for _, name := range c.Roles {
			id, ok := roleIDs[strings.ToLower(name)]
			if !ok && row.Status == PendingImportRowStatusOk {
				fail("roles", "There is no role called "+name+".")
			}
			d.Roles = append(d.Roles, pending.Role{RoleID: id, Scope: global})
		}
		if c.ActiveFrom != "" {
			t, err := time.Parse(time.DateOnly, c.ActiveFrom)
			if err != nil && row.Status == PendingImportRowStatusOk {
				fail("active_from", "Write the start date as YYYY-MM-DD.")
			}
			d.ActiveFrom = &t
		}
		if c.ExpiresAt != "" {
			t, err := time.Parse(time.RFC3339, c.ExpiresAt)
			if err != nil {
				// A bare date ends at the end of that day, UTC.
				t, err = time.Parse(time.DateOnly, c.ExpiresAt)
				t = t.Add(24*time.Hour - time.Second)
			}
			if err != nil && row.Status == PendingImportRowStatusOk {
				fail("expires_at", "Write the end as YYYY-MM-DD or a date and time.")
			}
			d.ExpiresAt = &t
		}
		if row.Status == PendingImportRowStatusOk {
			if problem := s.importCheck(ctx, user, held, d, seen, c.Line); problem != nil {
				if problem.Code == "internal" {
					return nil, nil, errors.New(problem.Message)
				}
				fail(problem.Field, problem.Message)
			}
		}
		drafts[i], rows[i] = d, row
	}
	return drafts, rows, nil
}

// importCheck is every check invite makes but the directory lookup
// (lookUpRows), plus
// the file's own duplicates. A Problem with code "internal" is a failure.
func (s *Server) importCheck(ctx context.Context, user string, held roles.Permissions, d pending.Draft, seen map[string]int, line int) *pending.Problem {
	internal := func(err error) *pending.Problem { return &pending.Problem{Code: "internal", Message: err.Error()} }
	checked, err := s.pending.Check(d)
	var p *pending.Problem
	if errors.As(err, &p) {
		return p
	}
	if err != nil {
		return internal(err)
	}
	if first, twice := seen[checked.Email]; twice {
		return &pending.Problem{Code: "invalid", Field: "email", Message: fmt.Sprintf("This email is also on line %d.", first)}
	}
	seen[checked.Email] = line
	if refusal, err := s.checkInvite(ctx, user, held, d); err != nil {
		return internal(err)
	} else if refusal != nil {
		return refusal
	}
	if taken, err := s.pending.UserWithEmail(ctx, checked.Email); err != nil {
		return internal(err)
	} else if taken {
		return pending.ErrSignedIn
	}
	if _, open, err := s.pending.OpenFor(ctx, checked.Email); err != nil {
		return internal(err)
	} else if open {
		return &pending.Problem{Code: "taken", Field: "email", Message: "This email already has an open invitation. Edit that one instead."}
	}
	return nil
}

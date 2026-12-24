package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// SuspendUser suspends a person by hand (spec §4).
func (s *Server) SuspendUser(ctx context.Context, request SuspendUserRequestObject) (SuspendUserResponseObject, error) {
	by, _ := currentSession(ctx)
	if err := s.roles.Suspend(ctx, by.UserID, request.User.String()); err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "user.suspend", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success})
	return SuspendUser204Response{}, nil
}

// ReinstateUser lets a person suspended by hand back in (spec §4).
func (s *Server) ReinstateUser(ctx context.Context, request ReinstateUserRequestObject) (ReinstateUserResponseObject, error) {
	still, err := s.roles.Reinstate(ctx, request.User.String())
	if err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	e := audit.Event{Action: "user.reinstate", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success}
	if still == "directory" {
		e.Details = map[string]any{"still_refused_by": still}
		s.record(ctx, e)
		return ReinstateUser200JSONResponse{Message: "Nobody at Iglu keeps them out any more, but the identity provider says by SCIM that they left. They come back when it has them as active again."}, nil
	}
	if still != "" {
		company, err := s.identity.Company(ctx)
		if err != nil {
			return nil, err
		}
		e.Details = map[string]any{"still_refused_by": company}
		s.record(ctx, e)
		name := s.providerName(company)
		return ReinstateUser200JSONResponse{Message: "Nobody at Iglu keeps them out any more, but " + name + " still refuses their account. They come back by signing in with " + name + "."}, nil
	}
	s.record(ctx, e)
	return ReinstateUser204Response{}, nil
}

// MergeUser merges the person in the path into another (spec §4). The guard
// checked users.merge for the person merged away; the person kept needs it
// too, so a role limited to one part of the organisation cannot pull
// someone out of another part.
func (s *Server) MergeUser(ctx context.Context, request MergeUserRequestObject) (MergeUserResponseObject, error) {
	me, _ := currentSession(ctx)
	into := request.Body.Into.String()
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	on, err := s.roles.ResourceOf(ctx, into)
	if err != nil {
		return nil, err
	}
	if d := held.Authorize("users.merge", on); !d.Allowed {
		return MergeUser403JSONResponse{Error: "forbidden", Message: d.Why}, nil
	}
	// The guard checked the barrier to the person in the path; this is the
	// other one (spec §5.9).
	if stop, err := s.barrierStop(ctx, me, into, barriers.Inspect); err != nil {
		var unknown *groups.Problem
		if !errors.As(err, &unknown) {
			return nil, err
		}
	} else if stop != nil {
		return MergeUser403JSONResponse{Error: "forbidden", Message: "Denied: the information barrier " + strconv.Quote(stop.Name) + " stands between you and the person kept."}, nil
	}
	// The person kept takes over every group of the person merged away, so
	// the checks for joining a group apply: roles the actor could not give,
	// and information barriers (which linked GitHub teams and Entra groups
	// also form, and move with the account).
	from := request.User.String()
	var unknown *groups.Problem // Merge itself answers for a person who does not exist
	theirs, err := s.groups.Of(ctx, from)
	if err != nil && !errors.As(err, &unknown) {
		return nil, err
	}
	mine, err := s.groups.Of(ctx, into)
	if err != nil && !errors.As(err, &unknown) {
		return nil, err
	}
	var gained, all []string
	for _, g := range theirs {
		if !slices.ContainsFunc(mine, func(m groups.Ref) bool { return m.ID == g.ID }) {
			gained = append(gained, g.ID)
		}
		all = append(all, g.ID)
	}
	for _, g := range mine {
		all = append(all, g.ID)
	}
	if r, no, err := s.mayJoin(ctx, gained, roles.Joining{Users: []string{into}}); err != nil || no {
		return r, err
	}
	if s.barriers != nil && len(gained) > 0 {
		split, err := s.barriers.Splits(ctx, all)
		if err != nil {
			return nil, err
		}
		if len(split) > 0 {
			return refused{status: http.StatusConflict, body: Error{Error: "barrier_conflict",
				Message: "This would put the person on both sides of the information barrier " + strings.Join(split, ", ") + "."}}, nil
		}
	}
	renamed, err := s.roles.Merge(ctx, me.UserID, from, into)
	if err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	out := MergeUser200JSONResponse{RenamedIgloos: make([]struct {
		From string `json:"from"`
		To   string `json:"to"`
	}, len(renamed))}
	names := make([]string, len(renamed))
	for i, r := range renamed {
		out.RenamedIgloos[i].From, out.RenamedIgloos[i].To = r.From, r.To
		names[i] = r.From + " → " + r.To
	}
	s.record(ctx, audit.Event{Action: "user.merge", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success,
		Details: map[string]any{"into": into, "renamed_igloos": names}})
	return out, nil
}

// SignOutUser signs a person out everywhere, under the name spec §28 gives
// it for anyone; RevokeAdminSessions is the same thing for the directory.
func (s *Server) SignOutUser(ctx context.Context, request SignOutUserRequestObject) (SignOutUserResponseObject, error) {
	got, err := s.RevokeAdminSessions(ctx, RevokeAdminSessionsRequestObject(request))
	if err != nil {
		return nil, err
	}
	if _, missing := got.(RevokeAdminSessions404JSONResponse); missing {
		return SignOutUser404JSONResponse{Error: "not_found", Message: "There is no such person."}, nil
	}
	return SignOutUser204Response{}, nil
}

// ListUsers lists people for the admin area (spec §28): everyone, or for a
// role limited to some cost centres, the people in those.
func (s *Server) ListUsers(ctx context.Context, request ListUsersRequestObject) (ListUsersResponseObject, error) {
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	filter := identity.UserFilter{Query: deref(request.Params.Q), Status: string(deref(request.Params.Status))}
	var scopes []roles.Scope
	filter.Everywhere, filter.CostCentres, scopes = held.Reach("users.read")
	if filter.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return nil, err
	}
	if filter.Status != "" && filter.Status != "active" && filter.Status != "suspended" {
		r := refusals["invalid"]
		r.body.Message = "status is active or suspended."
		return r, nil
	}
	out := ListUsers200JSONResponse{Users: []AdminUser{}} // never null in JSON
	if len(filter.Query) > 100 {                          // the limit in api/openapi.yaml; nobody's name is longer
		return out, nil
	}
	users, more, err := s.identity.Users(ctx, filter)
	if err != nil {
		return nil, err
	}
	out.More = more
	for _, u := range users {
		// Support and admin inspection across a barrier needs a crossing (§5.9).
		if stop, err := s.barrierBetween(ctx, me, u.ID); err != nil {
			return nil, err
		} else if stop != nil {
			continue
		}
		row := AdminUser{
			Name: u.Name, Status: AdminUserStatus(u.Status), LastLoginAt: u.LastLoginAt, Accounts: make([]Identity, len(u.Accounts)),
			Department: optional(u.Department), JobTitle: optional(u.JobTitle), CostCentre: optional(u.CostCentre),
		}
		// shortcut: one query per person listed (at most 50); fold the
		// groups into the list query if this shows up in profiles.
		on, err := s.roles.ResourceOf(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		// The emergency way in stays: suspending or merging it is refused.
		row.CanSuspend = u.ID != me.UserID && u.SuspendedBy != "merged" && (!u.BreakGlass || u.Status == "suspended") && held.Authorize("users.suspend", on).Allowed
		if s.igloos != nil && u.Status == "active" && held.Authorize("igloos.control", on).Allowed {
			saved, err := s.igloos.Definitions(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			row.SavedDefinitions = len(saved)
		}
		row.CanMerge = u.ID != me.UserID && !u.BreakGlass && u.SuspendedBy != "merged" && held.Authorize("users.merge", on).Allowed
		if err := row.Id.UnmarshalText([]byte(u.ID)); err != nil {
			return nil, err
		}
		switch u.SuspendedBy {
		case "":
		case "provider":
			row.SuspendedBy = new(AdminUserSuspendedByProvider)
		case "directory":
			row.SuspendedBy = new(AdminUserSuspendedByDirectory)
		case "merged":
			row.SuspendedBy, row.MergedInto = new(AdminUserSuspendedByMerged), optional(u.MergedInto)
		default:
			row.SuspendedBy = new(AdminUserSuspendedByPerson)
		}
		for i, a := range u.Accounts {
			row.Accounts[i] = Identity{Provider: ProviderID(a.Provider), Login: a.Login, LinkedAt: a.LinkedAt, Active: a.Active}
		}
		out.Users = append(out.Users, row)
	}
	return out, nil
}

// optional is nil for an empty string, so the field is left out of the JSON.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

package api

import (
	"context"
	"log/slog"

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
	// shortcut: a log line stands in for the audit event until the audit log
	// exists (row 12, issue #59).
	slog.InfoContext(ctx, "user suspended by hand", "user_id", request.User.String(), "by", by.UserID)
	return SuspendUser204Response{}, nil
}

// ReinstateUser lets a person suspended by hand back in (spec §4).
func (s *Server) ReinstateUser(ctx context.Context, request ReinstateUserRequestObject) (ReinstateUserResponseObject, error) {
	if err := s.roles.Reinstate(ctx, request.User.String()); err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	by, _ := currentSession(ctx)
	// shortcut: as in SuspendUser.
	slog.InfoContext(ctx, "user reinstated by hand", "user_id", request.User.String(), "by", by.UserID)
	return ReinstateUser204Response{}, nil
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
	held, err := s.roles.Effective(ctx, me.UserID, me.AuthProvider == identity.Microsoft)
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
		row.CanSuspend = u.ID != me.UserID && held.Authorize("users.suspend", on).Allowed
		if err := row.Id.UnmarshalText([]byte(u.ID)); err != nil {
			return nil, err
		}
		switch u.SuspendedBy {
		case "":
		case "provider":
			row.SuspendedBy = new(AdminUserSuspendedByProvider)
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

package api

import (
	"context"
	"log/slog"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListAdmins is the admin directory: everyone who holds a role, how they
// came to hold it, and their live admin sessions (spec §4.1).
// shortcut: no "last admin action"; that is read from the audit log, which
// does not exist yet (row 12, issue #59).
func (s *Server) ListAdmins(ctx context.Context, _ ListAdminsRequestObject) (ListAdminsResponseObject, error) {
	admins, err := s.roles.Admins(ctx)
	if err != nil {
		return nil, err
	}
	people := make([]string, len(admins))
	for i, a := range admins {
		people[i] = a.UserID
	}
	// Roles count only in a Microsoft session, so those are the admin sessions.
	live, err := s.identity.LiveSessions(ctx, identity.Microsoft, people)
	if err != nil {
		return nil, err
	}
	out := make([]Admin, len(admins))
	for i, a := range admins {
		row := Admin{Name: a.Name, Login: a.Login, Providers: make([]ProviderID, len(a.Providers)), Roles: make([]AdminRole, len(a.Roles))}
		if err := row.UserId.UnmarshalText([]byte(a.UserID)); err != nil {
			return nil, err
		}
		for j, p := range a.Providers {
			row.Providers[j] = ProviderID(p)
		}
		if l, ok := live[a.UserID]; ok {
			row.AdminSessions, row.LastActiveAt = l.Count, &l.LastActiveAt
		}
		for j, r := range a.Roles {
			role := AdminRole{
				Role: RoleRef{Name: r.RoleName}, Inherits: r.Inherits, PrincipalType: r.PrincipalType,
				Scope: AssignmentScope{Type: AssignmentScopeType(r.Scope.Type)}, ExpiresAt: r.ExpiresAt,
				Eligible: r.Eligible, ActiveUntil: r.ActiveUntil, InEffect: r.InEffect,
			}
			if role.Inherits == nil {
				role.Inherits = []string{} // never null in JSON
			}
			if r.Scope.Type == roles.ScopeCostCentres {
				role.Scope.Values = &r.Scope.Values
			}
			switch r.PrincipalType {
			case roles.PrincipalBootstrap:
				role.PrincipalType = "emergency_list"
			case roles.PrincipalUser: // the person themselves
			default:
				role.PrincipalId = &r.PrincipalID
			}
			if r.AssignmentID != "" {
				var id openapi_types.UUID
				if err := id.UnmarshalText([]byte(r.AssignmentID)); err != nil {
					return nil, err
				}
				role.AssignmentId = &id
			}
			if err := role.Role.Id.UnmarshalText([]byte(r.RoleID)); err != nil {
				return nil, err
			}
			row.Roles[j] = role
		}
		out[i] = row
	}
	return ListAdmins200JSONResponse{Admins: out}, nil
}

// RevokeAdminSessions signs a person out everywhere (spec §4.1). It takes
// nothing else from them: they can sign in again.
func (s *Server) RevokeAdminSessions(ctx context.Context, request RevokeAdminSessionsRequestObject) (RevokeAdminSessionsResponseObject, error) {
	found, err := s.identity.SignOutEverywhere(ctx, request.User.String())
	if err != nil {
		return nil, err
	}
	if !found {
		return RevokeAdminSessions404JSONResponse{Error: "not_found", Message: "There is no such person."}, nil
	}
	// shortcut: a log line stands in for the audit event until the audit log
	// exists (row 12, issue #59).
	by, _ := currentSession(ctx)
	slog.InfoContext(ctx, "sessions revoked by an admin", "user_id", request.User.String(), "by", by.UserID)
	return RevokeAdminSessions204Response{}, nil
}

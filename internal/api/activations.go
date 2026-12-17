package api

import (
	"context"
	"log/slog"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func eligibleRole(e roles.EligibleRole) (EligibleRole, error) {
	out := EligibleRole{
		Role: RoleRef{Name: e.RoleName}, Scope: AssignmentScope{Type: AssignmentScopeType(e.Scope.Type)},
		MaxHours: e.MaxHours, ExpiresAt: e.ExpiresAt, ActiveUntil: e.ActiveUntil,
	}
	if e.Scope.Type == roles.ScopeCostCentres {
		out.Scope.Values = &e.Scope.Values
	}
	if err := out.AssignmentId.UnmarshalText([]byte(e.AssignmentID)); err != nil {
		return EligibleRole{}, err
	}
	return out, out.Role.Id.UnmarshalText([]byte(e.RoleID))
}

// ListMyEligibleRoles lists the roles the person can activate (spec §4.1).
func (s *Server) ListMyEligibleRoles(ctx context.Context, _ ListMyEligibleRolesRequestObject) (ListMyEligibleRolesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyEligibleRoles401JSONResponse{unauthenticated}, nil
	}
	list, err := s.roles.Eligible(ctx, session.UserID, session.AuthProvider == identity.Microsoft)
	if err != nil {
		return nil, err
	}
	out := ListMyEligibleRoles200JSONResponse{Roles: make([]EligibleRole, len(list))} // never null in JSON
	for i, e := range list {
		if out.Roles[i], err = eligibleRole(e); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ActivateMyRole switches an eligible role on for a few hours (spec §4.1).
func (s *Server) ActivateMyRole(ctx context.Context, request ActivateMyRoleRequestObject) (ActivateMyRoleResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ActivateMyRole401JSONResponse{unauthenticated}, nil
	}
	microsoft := session.AuthProvider == identity.Microsoft
	// Activating turns admin powers on, so it is a change like any other
	// (spec §4, step-up). A session that cannot hold a role is told that
	// instead of being sent to sign in again.
	if microsoft && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	active, err := s.roles.Activate(ctx, session.UserID, microsoft, request.Body.AssignmentId.String(), deref(request.Body.Reason), deref(request.Body.Hours))
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	// shortcut: a log line stands in for the audit event and the notice to
	// admins until those exist (STATUS rows 12 and 13, issue #54).
	slog.InfoContext(ctx, "eligible role activated", "assignment_id", active.AssignmentID, "role", active.RoleName,
		"scope", active.Scope.String(), "by", session.UserID, "until", active.ActiveUntil.Format(time.RFC3339))
	out, err := eligibleRole(active)
	return ActivateMyRole201JSONResponse(out), err
}

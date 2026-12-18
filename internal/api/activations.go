package api

import (
	"context"
	"fmt"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func eligibleRole(e roles.EligibleRole) (EligibleRole, error) {
	out := EligibleRole{
		Role: RoleRef{Name: e.RoleName}, Scope: scopeOut(e.Scope),
		MaxHours: e.MaxHours, ExpiresAt: e.ExpiresAt, ActiveUntil: e.ActiveUntil,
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
	s.tell(ctx, s.holders(ctx, "roles.manage", session.UserID), notify.Notice{
		Kind:  notify.RoleActivated,
		Title: session.DisplayName + " activated " + active.RoleName,
		Body:  fmt.Sprintf("Scope %s, until %s UTC. Reason: %s", active.Scope.String(), active.ActiveUntil.UTC().Format("2 Jan 15:04"), deref(request.Body.Reason)),
		Link:  "/admin/admins",
	})
	s.record(ctx, audit.Event{Action: "role.activate", TargetType: "role_assignment", TargetID: active.AssignmentID, Outcome: audit.Success,
		Details: map[string]any{"role": active.RoleName, "scope": active.Scope.String(), "until": active.ActiveUntil.UTC().Format(time.RFC3339), "reason": deref(request.Body.Reason)}})
	out, err := eligibleRole(active)
	return ActivateMyRole201JSONResponse(out), err
}

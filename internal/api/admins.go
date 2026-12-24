package api

import (
	"context"
	"fmt"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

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
	company, err := s.identity.Company(ctx)
	if err != nil {
		return nil, err
	}
	// Roles count only in its sessions, so those are the admin sessions.
	live, err := s.identity.LiveSessions(ctx, company, people)
	if err != nil {
		return nil, err
	}
	var acted map[string]time.Time
	if s.audit != nil {
		if acted, err = s.audit.LastAdminActions(ctx, people); err != nil {
			return nil, err
		}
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
		if at, ok := acted[a.UserID]; ok {
			row.LastAdminActionAt = &at
		}
		for j, r := range a.Roles {
			role := AdminRole{
				Role: RoleRef{Name: r.RoleName}, Inherits: r.Inherits, PrincipalType: r.PrincipalType,
				Scope: scopeOut(r.Scope), ExpiresAt: r.ExpiresAt,
				Eligible: r.Eligible, ActiveUntil: r.ActiveUntil, InEffect: r.InEffect,
			}
			if role.Inherits == nil {
				role.Inherits = []string{} // never null in JSON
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
	s.record(ctx, audit.Event{Action: "user.sessions.revoke", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success})
	return RevokeAdminSessions204Response{}, nil
}

// ListAdminWarnings is what the admin area warns about (spec §4.1): too few
// people with the admin role, so losing one more would lock everyone out.
func (s *Server) ListAdminWarnings(ctx context.Context, _ ListAdminWarningsRequestObject) (ListAdminWarningsResponseObject, error) {
	out := ListAdminWarnings200JSONResponse{Warnings: []AdminWarning{}} // never null in JSON
	have, need, err := s.roles.AdminCount(ctx)
	if err != nil {
		return nil, err
	}
	if have < need {
		people := "people hold"
		if have == 1 {
			people = "person holds"
		}
		out.Warnings = append(out.Warnings, AdminWarning{Code: AdminWarningCodeFewAdmins, Message: fmt.Sprintf(
			"Only %d %s the admin role, and Iglu needs at least %d. Give it to someone else, so losing one admin cannot lock everyone out.", have, people, need)})
	}
	if w, err := s.licenceWarning(ctx); err != nil {
		return nil, err
	} else if w != nil {
		out.Warnings = append(out.Warnings, *w)
	}
	if s.changes == nil {
		return out, nil
	}
	st, err := s.changes.State(ctx)
	if err != nil {
		return nil, err
	}
	switch {
	case st.Mode == changes.Off:
		out.Warnings = append(out.Warnings, AdminWarning{Code: AdminWarningCodeFourEyesOff,
			Message: "Change approval is switched off: changes apply without a second approver. Turn on “Changes need a second approver” in Settings unless this deployment is too small for it."})
	case st.Mode == changes.Bootstrap:
		out.Warnings = append(out.Warnings, AdminWarning{Code: AdminWarningCodeBootstrap,
			Message: "Bootstrap mode: changes are not second-approved. Give the approver role to a second person to end it; changes made until then will be reviewed."})
	case st.Approvers < 2:
		out.Warnings = append(out.Warnings, AdminWarning{Code: AdminWarningCodeFewApprovers, Message: fmt.Sprintf(
			"Only %d can approve changes, so four-eyes approval is impossible for their own changes, which can apply only as emergencies. Give the approver role to someone else.", st.Approvers)})
	}
	if st.AwaitingReview > 0 {
		out.Warnings = append(out.Warnings, AdminWarning{Code: AdminWarningCodeUnreviewedChanges, Message: fmt.Sprintf(
			"%d %s made without a second approver %s for a review in Change requests.", st.AwaitingReview, plural(st.AwaitingReview, "change", "changes"),
			plural(st.AwaitingReview, "waits", "wait"))})
	}
	return out, nil
}

// licenceWarning says when there are more Windows igloos than the firm says its
// licences cover (spec §12.18). Nil is when there are not.
func (s *Server) licenceWarning(ctx context.Context) (*AdminWarning, error) {
	if s.igloos == nil || s.settings == nil {
		return nil, nil
	}
	have, err := s.igloos.CountWindows(ctx)
	if err != nil || have == 0 {
		return nil, err
	}
	var covered int
	if err := s.settings.Decode("windows.licences", &covered); err != nil || have <= covered {
		return nil, err
	}
	is := plural(have, "is", "are")
	return &AdminWarning{Code: AdminWarningCodeWindowsLicences, Message: fmt.Sprintf(
		"There %s %d Windows %s, and Settings says that the firm's Windows licences cover %d. Get more licences or delete igloos, then correct the number in Settings.",
		is, have, plural(have, "igloo", "igloos"), covered)}, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

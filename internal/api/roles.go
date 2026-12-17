package api

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// adminOperations names the permission each /api/admin operation needs. The
// guard checks it before the handler runs, and refuses an admin operation
// that is not listed here, so a new admin route is closed until someone
// decides who may use it (spec §4.1: routes never check roles by name).
var adminOperations = map[string]roles.Permission{
	"ListRoles":       "roles.read",
	"GetRole":         "roles.read",
	"ListPermissions": "roles.read",
}

// admit decides whether the request may reach an admin operation. When it
// may not, admit has written the refusal and returns false.
func (s *Server) admit(ctx context.Context, w http.ResponseWriter, operation string) bool {
	session, ok := currentSession(ctx)
	if !ok {
		WriteError(w, http.StatusUnauthorized, unauthenticated.Error, unauthenticated.Message, nil)
		return false
	}
	permission, listed := adminOperations[operation]
	if !listed || s.roles == nil {
		slog.ErrorContext(ctx, "admin operation refused: it names no permission", "operation", operation)
		WriteError(w, http.StatusForbidden, "forbidden", "Denied: this action is not open to anyone yet.", nil)
		return false
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.AuthProvider == identity.Microsoft)
	if err != nil {
		slog.ErrorContext(ctx, "permission check failed", "error", err.Error())
		WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		return false
	}
	if decision := held.Authorize(permission, roles.Resource{}); !decision.Allowed {
		WriteError(w, http.StatusForbidden, "forbidden", decision.Why, nil)
		return false
	}
	return true
}

// ListRoles lists every role (spec §4.1).
func (s *Server) ListRoles(ctx context.Context, _ ListRolesRequestObject) (ListRolesResponseObject, error) {
	listed, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Role, len(listed))
	for i, l := range listed {
		if out[i], err = role(l); err != nil {
			return nil, err
		}
	}
	return ListRoles200JSONResponse{Roles: out}, nil
}

// GetRole returns one role.
func (s *Server) GetRole(ctx context.Context, request GetRoleRequestObject) (GetRoleResponseObject, error) {
	// shortcut: reads every role to find one, as their inheritance needs
	// the whole set anyway; fine while roles number in the tens.
	listed, err := s.roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range listed {
		if l.ID == request.Id.String() {
			out, err := role(l)
			return GetRole200JSONResponse(out), err
		}
	}
	return GetRole404JSONResponse{Error: "not_found", Message: "There is no role with that id."}, nil
}

func role(l roles.Listed) (Role, error) {
	out := Role{
		Name: l.Role.Name, Description: l.Role.Description, Builtin: l.Role.Builtin, Version: l.Role.Version,
		Permissions: make([]string, len(l.Role.Permissions)), Parents: make([]RoleRef, len(l.Parents)),
		Effective: make([]EffectivePermission, len(l.Effective)),
	}
	if err := out.Id.UnmarshalText([]byte(l.ID)); err != nil {
		return Role{}, err
	}
	for i, p := range l.Role.Permissions {
		out.Permissions[i] = string(p)
	}
	for i, p := range l.Parents {
		out.Parents[i].Name = p.Name
		if err := out.Parents[i].Id.UnmarshalText([]byte(p.ID)); err != nil {
			return Role{}, err
		}
	}
	for i, e := range l.Effective {
		out.Effective[i] = EffectivePermission{Permission: string(e.Permission), From: e.From}
	}
	return out, nil
}

// ListPermissions returns the permission catalogue.
func (s *Server) ListPermissions(_ context.Context, _ ListPermissionsRequestObject) (ListPermissionsResponseObject, error) {
	categories := roles.Categories()
	out := make([]PermissionCategory, len(categories))
	for i, name := range categories {
		out[i].Name = name
	}
	for _, p := range roles.Catalogue() {
		for i := range out {
			if out[i].Name == p.Category {
				out[i].Permissions = append(out[i].Permissions, PermissionInfo{Name: string(p.Name), Description: p.Description, Scopeable: p.Scopeable})
			}
		}
	}
	return ListPermissions200JSONResponse{Categories: out}, nil
}

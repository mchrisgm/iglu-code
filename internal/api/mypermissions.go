package api

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListMyPermissions says what the person may do in the admin area, and how
// they came to hold each permission (spec §4.1, "Explanations").
func (s *Server) ListMyPermissions(ctx context.Context, _ ListMyPermissionsRequestObject) (ListMyPermissionsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyPermissions401JSONResponse{unauthenticated}, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	out := ListMyPermissions200JSONResponse{Categories: []HeldCategory{}} // never null in JSON
	if held.OffRule() {
		out.Note = new("You have been given roles, but they are not in effect: this account does not match the admin account rule (ADMIN_UPN_PATTERN). Sign in with your admin account to use them.")
	}
	ways := map[roles.Permission][]HeldWay{}
	names := map[string]string{} // group id to name: a role gives many permissions
	for _, g := range held.Grants {
		way := HeldWay{Role: g.Role, From: g.From, PrincipalType: g.PrincipalType, Scope: scopeOut(g.Scope), How: g.How()}
		switch g.PrincipalType {
		case roles.PrincipalBootstrap:
			way.PrincipalType = "emergency_list"
		case roles.PrincipalUser: // the person themselves
		default:
			way.PrincipalId = &g.PrincipalID
			name, known := names[g.PrincipalID]
			if !known {
				if name, err = s.roles.GroupName(ctx, g.PrincipalType, g.PrincipalID); err != nil {
					return nil, err
				}
				names[g.PrincipalID] = name
			}
			if name != "" {
				way.PrincipalName = &name
			}
		}
		ways[g.Permission] = append(ways[g.Permission], way)
	}
	// The catalogue is in category order, so the answer is too.
	for _, p := range roles.Catalogue() {
		if len(ways[p.Name]) == 0 {
			continue
		}
		if n := len(out.Categories); n == 0 || out.Categories[n-1].Name != p.Category {
			out.Categories = append(out.Categories, HeldCategory{Name: p.Category})
		}
		last := &out.Categories[len(out.Categories)-1]
		last.Permissions = append(last.Permissions, HeldPermission{Name: string(p.Name), Description: p.Description, Held: ways[p.Name]})
	}
	return out, nil
}

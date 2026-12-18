package roles

import (
	"context"
	"slices"
)

// Holders lists the people who may do permission everywhere right now, in a
// Microsoft session: who gets organisation-wide notices such as alerts
// (spec §22). An eligible role counts only while activated.
func (s *Service) Holders(ctx context.Context, permission Permission) ([]string, error) {
	admins, err := s.Admins(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range admins {
		held, err := s.Effective(ctx, a.UserID, true)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(held.Grants, func(g Grant) bool { return g.Permission == permission && g.Scope.Type == ScopeGlobal }) {
			out = append(out, a.UserID)
		}
	}
	return out, nil
}

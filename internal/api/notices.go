package api

import (
	"context"
	"log/slog"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// tell sends a notice after a change has been made. A notice that cannot be
// sent is logged: the change itself stands (spec §22).
func (s *Server) tell(ctx context.Context, users []string, n notify.Notice) {
	if s.notify == nil || len(users) == 0 {
		return
	}
	if _, err := s.notify.Send(ctx, users, n); err != nil {
		slog.ErrorContext(ctx, "notice not sent", "kind", n.Kind, "error", err.Error())
	}
}

// holders lists who may do permission everywhere, apart from except.
func (s *Server) holders(ctx context.Context, permission roles.Permission, except string) []string {
	if s.notify == nil {
		return nil
	}
	got, err := s.roles.Holders(ctx, permission)
	if err != nil {
		slog.ErrorContext(ctx, "cannot list who to tell", "permission", string(permission), "error", err.Error())
		return nil
	}
	return slices.DeleteFunc(got, func(id string) bool { return id == except })
}

// fieldLabel names a setting as the screens do.
func fieldLabel(key string) string {
	if d, ok := registry.Lookup(key); ok && d.Label != "" {
		return d.Label
	}
	return key
}

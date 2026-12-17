package api

import (
	"context"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/roles"
)

// CheckAccess answers "can this person do this, and why?" (spec §4.1).
func (s *Server) CheckAccess(ctx context.Context, request CheckAccessRequestObject) (CheckAccessResponseObject, error) {
	target := ""
	if request.Body.TargetUserId != nil {
		target = request.Body.TargetUserId.String()
	}
	decision, err := s.roles.CheckAccess(ctx, request.Body.UserId.String(), roles.Permission(request.Body.Permission), target)
	if r, ok := refusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	// shortcut: a log line stands in for the audit event until the audit log
	// exists (row 12, issue #59).
	by, _ := currentSession(ctx)
	slog.InfoContext(ctx, "access checked", "by", by.UserID, "user_id", request.Body.UserId.String(), "permission", request.Body.Permission,
		"target_user_id", target, "allowed", decision.Allowed)
	return CheckAccess200JSONResponse{Allowed: decision.Allowed, Why: decision.Why}, nil
}

package api

import (
	"context"
	"github.com/mchrisgm/iglu-code/internal/audit"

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
	s.record(ctx, audit.Event{Action: "access.check", TargetType: "user", TargetID: request.Body.UserId.String(), Outcome: audit.Success,
		Details: map[string]any{"permission": request.Body.Permission, "target_user_id": target, "allowed": decision.Allowed}})
	return CheckAccess200JSONResponse{Allowed: decision.Allowed, Why: decision.Why}, nil
}

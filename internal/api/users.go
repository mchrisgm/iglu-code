package api

import (
	"context"
	"log/slog"
)

// SuspendUser suspends a person by hand (spec §4).
func (s *Server) SuspendUser(ctx context.Context, request SuspendUserRequestObject) (SuspendUserResponseObject, error) {
	by, _ := currentSession(ctx)
	if err := s.roles.Suspend(ctx, by.UserID, request.User.String()); err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	// shortcut: a log line stands in for the audit event until the audit log
	// exists (row 12, issue #59).
	slog.InfoContext(ctx, "user suspended by hand", "user_id", request.User.String(), "by", by.UserID)
	return SuspendUser204Response{}, nil
}

// ReinstateUser lets a person suspended by hand back in (spec §4).
func (s *Server) ReinstateUser(ctx context.Context, request ReinstateUserRequestObject) (ReinstateUserResponseObject, error) {
	if err := s.roles.Reinstate(ctx, request.User.String()); err != nil {
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	by, _ := currentSession(ctx)
	// shortcut: as in SuspendUser.
	slog.InfoContext(ctx, "user reinstated by hand", "user_id", request.User.String(), "by", by.UserID)
	return ReinstateUser204Response{}, nil
}

// SignOutUser signs a person out everywhere, under the name spec §28 gives
// it for anyone; RevokeAdminSessions is the same thing for the directory.
func (s *Server) SignOutUser(ctx context.Context, request SignOutUserRequestObject) (SignOutUserResponseObject, error) {
	got, err := s.RevokeAdminSessions(ctx, RevokeAdminSessionsRequestObject(request))
	if err != nil {
		return nil, err
	}
	if _, missing := got.(RevokeAdminSessions404JSONResponse); missing {
		return SignOutUser404JSONResponse{Error: "not_found", Message: "There is no such person."}, nil
	}
	return SignOutUser204Response{}, nil
}

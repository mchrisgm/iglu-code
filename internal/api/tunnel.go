package api

import (
	"context"
	"log/slog"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
)

// OpenTunnel is the WebSocket that carries the iglu command's connections
// (spec §24.7). A cookie never opens one, so no page can either.
func (s *Server) OpenTunnel(ctx context.Context, _ OpenTunnelRequestObject) (OpenTunnelResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	session, ok := currentSession(ctx)
	if !ok {
		return OpenTunnel401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	if session.AuthProvider != cliProvider {
		return OpenTunnel403JSONResponse{Error: "cli_only", Message: "Only the iglu command opens tunnels."}, nil
	}
	if s.tunnels == nil {
		return OpenTunnel503JSONResponse{Error: "tunnels_unavailable", Message: "This server does not carry tunnels."}, nil
	}
	leave, err := s.tunnels.Join(session.UserID)
	if err != nil {
		return OpenTunnel429JSONResponse{Error: "too_many_tunnels", Message: "Too many iglu commands are connected for you. Stop one and try again."}, nil
	}
	defer leave()
	conn, err := websocket.Accept(x.w, x.r, nil)
	if err != nil {
		return nil, nil // Accept has answered the request
	}
	defer func() { _ = conn.CloseNow() }() // after Close this does nothing
	err = s.tunnels.Serve(ctx, tunnel.Caller{UserID: session.UserID, TokenID: session.Ref}, conn, s.liveDone, func(ctx context.Context, opened bool, t tunnel.Tunnel) {
		action := "tunnel.close"
		if opened {
			action = "tunnel.open"
		}
		s.record(ctx, audit.Event{Action: action, TargetType: "tunnel", TargetID: t.ID, Outcome: audit.Success, Details: t.Details()})
	})
	if err != nil {
		slog.ErrorContext(ctx, "a tunnel could not be served", "event", "tunnel.failed", "error", err.Error())
	}
	return nil, nil
}

// KillTunnel closes one of an igloo's tunnels or SSH connections, for its
// owner or an administrator (spec §19.5).
func (s *Server) KillTunnel(ctx context.Context, request KillTunnelRequestObject) (KillTunnelResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return KillTunnel401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	switch {
	case err != nil:
		return nil, err
	case !see || s.tunnels == nil:
		return KillTunnel404JSONResponse(noIgloo.body), nil
	case !may:
		return KillTunnel403JSONResponse{Error: "forbidden", Message: "Denied: closing a tunnel needs igloos.control for the igloo's owner."}, nil
	}
	id := pgtype.UUID{Bytes: request.Tunnel, Valid: true}
	t, open, err := s.tunnels.ByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !open || t.IglooID != ig.ID.String() {
		return KillTunnel404JSONResponse{Error: "not_found", Message: "This tunnel is closed already."}, nil
	}
	if _, err := s.tunnels.Kill(ctx, id); err != nil {
		return nil, err
	}
	details := t.Details()
	details["owner"] = t.UserID
	s.record(ctx, audit.Event{Action: t.Object() + ".kill", TargetType: t.Object(), TargetID: t.ID, Outcome: audit.Success, Details: details})
	return KillTunnel204Response{}, nil
}

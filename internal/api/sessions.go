package api

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// unauthenticated is the body of every "sign in first" answer.
var unauthenticated = ErrorJSONResponse{Error: "unauthenticated", Message: "Sign in to continue."}

// sessionToken returns the cookie value of the session making the request,
// if there is a live one.
func sessionToken(ctx context.Context) (string, bool) {
	if _, ok := currentSession(ctx); !ok {
		return "", false
	}
	c, err := ctx.Value(exchangeKey{}).(exchange).r.Cookie(sessionCookie)
	if err != nil {
		return "", false
	}
	return c.Value, true
}

// ListMySessions lists the person's live sessions (spec §4: "listed on
// Profile").
func (s *Server) ListMySessions(ctx context.Context, _ ListMySessionsRequestObject) (ListMySessionsResponseObject, error) {
	token, ok := sessionToken(ctx)
	if !ok {
		return ListMySessions401JSONResponse{unauthenticated}, nil
	}
	sessions, err := s.identity.Sessions(ctx, token)
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, len(sessions))
	for i, session := range sessions {
		out[i] = sessionInfo(session)
	}
	return ListMySessions200JSONResponse{Sessions: out}, nil
}

func sessionInfo(session identity.SessionInfo) SessionInfo {
	info := SessionInfo{
		AuthProvider: ProviderID(session.AuthProvider),
		UserAgent:    session.Client.UserAgent,
		SignedInAt:   session.SignedInAt,
		LastActiveAt: session.LastActiveAt,
		ExpiresAt:    session.ExpiresAt,
		Current:      session.Current,
	}
	if session.Client.IP.IsValid() {
		ip := session.Client.IP.String()
		info.Ip = &ip
	}
	return info
}

// EndMyOtherSessions is "sign out other sessions" (spec §4).
func (s *Server) EndMyOtherSessions(ctx context.Context, _ EndMyOtherSessionsRequestObject) (EndMyOtherSessionsResponseObject, error) {
	token, ok := sessionToken(ctx)
	if !ok {
		return EndMyOtherSessions401JSONResponse{unauthenticated}, nil
	}
	n, err := s.identity.SignOutOthers(ctx, token)
	if err != nil {
		return nil, err
	}
	return EndMyOtherSessions200JSONResponse{Ended: int(n)}, nil
}

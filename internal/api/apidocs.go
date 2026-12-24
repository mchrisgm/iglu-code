package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/apidocs"
)

// GetApiDocs serves /api/docs to people with any admin permission (spec §28).
func (s *Server) GetApiDocs(ctx context.Context, _ GetApiDocsRequestObject) (GetApiDocsResponseObject, error) { //nolint:revive // the name is generated
	session, ok := currentSession(ctx)
	if !ok {
		return GetApiDocs401JSONResponse{unauthenticated}, nil
	}
	refused := GetApiDocs403JSONResponse{Error: "forbidden", Message: "Denied: the API docs are for admins, in a session signed in with a company account."}
	if s.roles == nil {
		return refused, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	if len(held.Grants) == 0 {
		return refused, nil
	}
	body, err := apidocs.Page()
	if err != nil {
		return nil, err
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	h := x.w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", strings.Replace(contentSecurityPolicy, "style-src 'self'", "style-src "+apidocs.StyleHash, 1))
	x.w.WriteHeader(http.StatusOK)
	if _, err := x.w.Write(body); err != nil {
		slog.WarnContext(ctx, "API docs not sent", "event", "apidocs.write_failed", "error", err.Error())
	}
	return nil, nil
}

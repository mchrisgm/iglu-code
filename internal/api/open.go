package api

import (
	"context"
	"errors"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/homeports"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// OpenIgloo sends the igloo's owner to its workspace with a one-time ticket
// (spec §20).
func (s *Server) OpenIgloo(ctx context.Context, request OpenIglooRequestObject) (OpenIglooResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return OpenIgloo401JSONResponse{unauthenticated}, nil
	}
	if s.workspace == nil {
		return OpenIgloo409JSONResponse(noOrigin), nil
	}
	agent := ""
	if x, ok := ctx.Value(exchangeKey{}).(exchange); ok {
		agent = x.r.UserAgent()
	}
	app := ""
	if request.Params.App != nil {
		app = string(*request.Params.App)
	}
	to, err, details := "", error(nil), map[string]any{"app": app}
	if request.Params.Port != nil {
		details["app"], details["port"] = "vscode", *request.Params.Port
		to, err = s.workspace.Preview(ctx, session, request.Id.String(), agent, *request.Params.Port)
	} else {
		to, err = s.workspace.Open(ctx, session, request.Id.String(), agent, app)
	}
	switch {
	case errors.Is(err, workspace.ErrNoApp):
		return OpenIgloo409JSONResponse(Error{Error: "no_app", Message: "This igloo does not run that app. Add it in Edit settings."}), nil
	case errors.Is(err, workspace.ErrNotFound):
		return OpenIgloo404JSONResponse(noIgloo.body), nil
	case errors.Is(err, workspace.ErrNoOrigin):
		return OpenIgloo409JSONResponse(noOrigin), nil
	case errors.Is(err, homeports.ErrNoneFree):
		return OpenIgloo409JSONResponse(Error{Error: "no_port", Message: homeports.NoneFree}), nil
	case err != nil:
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "igloo.open", TargetType: "igloo", TargetID: request.Id.String(), Outcome: audit.Success, Details: details})
	return OpenIgloo303Response{Headers: OpenIgloo303ResponseHeaders{Location: &to}}, nil
}

var noOrigin = Error{Error: "no_workspace_origin",
	Message: "Iglu has no workspace address yet. An administrator sets IGLU_WORKSPACE_DOMAIN to open workspaces."}

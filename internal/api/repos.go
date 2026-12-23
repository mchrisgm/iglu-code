package api

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// ListRepos lists the repositories the signed-in person may clone (spec §10).
func (s *Server) ListRepos(ctx context.Context, request ListReposRequestObject) (ListReposResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListRepos401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	out := ListRepos200JSONResponse{Repos: []Repo{}}
	out.Problems = []struct {
		Message  string         `json:"message"`
		Provider SourceProvider `json:"provider"`
	}{}
	if s.source == nil {
		return out, nil
	}
	repos, problems, err := s.source.Repos(ctx, session.UserID, request.Params.Refresh != nil && *request.Params.Refresh)
	if err != nil {
		return nil, err
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	trusts, err := igloos.TrustsRepos(ents, s.settings)
	if err != nil {
		return nil, err
	}
	for _, r := range repos {
		out.Repos = append(out.Repos, Repo{
			Provider: SourceProvider(r.Provider), Org: r.Org, Project: optional(r.Project), Name: r.Name, FullName: r.FullName,
			CloneUrl: r.CloneURL, WebUrl: r.WebURL, DefaultBranch: r.DefaultBranch, Private: r.Private, CanPush: r.CanPush, TrustedConfig: new(trusts(r)),
		})
	}
	for _, p := range problems {
		out.Problems = append(out.Problems, struct {
			Message  string         `json:"message"`
			Provider SourceProvider `json:"provider"`
		}{Message: p.Message, Provider: SourceProvider(p.Provider)})
	}
	return out, nil
}

// ListRepoBranches lists a repository's branches, for one the person may clone.
func (s *Server) ListRepoBranches(ctx context.Context, request ListRepoBranchesRequestObject) (ListRepoBranchesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListRepoBranches401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	noRepo := ListRepoBranches404JSONResponse{Error: "not_found", Message: "There is no such repository among the ones you may clone."}
	if s.source == nil {
		return noRepo, nil
	}
	branches, err := s.source.Branches(ctx, session.UserID, string(request.Params.Provider), request.Params.Repo)
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return noRepo, nil
	case err != nil:
		slog.WarnContext(ctx, "the branches could not be listed", "event", "source.branches_failed", "provider", request.Params.Provider, "error", err.Error())
		return ListRepoBranches502JSONResponse{Error: "provider_unavailable", Message: "The branches could not be listed just now. Try again in a minute."}, nil
	}
	return ListRepoBranches200JSONResponse{Branches: branches}, nil
}

package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/configio"
)

// GetConfigGit answers with where configuration as code stands (spec §13.4).
func (s *Server) GetConfigGit(ctx context.Context, _ GetConfigGitRequestObject) (GetConfigGitResponseObject, error) {
	status, err := s.configGit.Status(ctx)
	if err != nil {
		return nil, err
	}
	at := func(t time.Time) *time.Time {
		if t.IsZero() {
			return nil
		}
		return &t
	}
	out := ConfigGit{Repo: status.Repo, Branch: status.Branch, Commit: status.Commit, CommittedAt: at(status.CommittedAt), CheckedAt: at(status.CheckedAt), Problem: status.Problem}
	out.Drift = make([]struct {
		Change ConfigGitDriftChange `json:"change"`
		Path   string               `json:"path"`
	}, len(status.Drift))
	for i, d := range status.Drift {
		out.Drift[i].Path, out.Drift[i].Change = d.Path, ConfigGitDriftChange(d.Change)
	}
	return GetConfigGit200JSONResponse(out), nil
}

// ProposeConfigFromGit checks the repository's files as an import (spec
// §13.4, "propose from git"); ImportConfig opens the change request.
func (s *Server) ProposeConfigFromGit(ctx context.Context, _ ProposeConfigFromGitRequestObject) (ProposeConfigFromGitResponseObject, error) {
	session, _ := currentSession(ctx)
	v, commit, err := s.configGit.Propose(ctx, session.UserID)
	var problem *configio.Problem
	if errors.As(err, &problem) {
		return refused{status: http.StatusConflict, body: Error{Error: "repository", Message: problem.Message}}, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.validated(ctx, v, commit)
	return ProposeConfigFromGit200JSONResponse(out), err
}

func (r refused) VisitProposeConfigFromGitResponse(w http.ResponseWriter) error { return r.write(w) }

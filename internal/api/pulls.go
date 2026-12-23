package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// ListRepoPulls lists a repository's open pull requests (spec §11.2).
func (s *Server) ListRepoPulls(ctx context.Context, request ListRepoPullsRequestObject) (ListRepoPullsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListRepoPulls401JSONResponse{unauthenticated}, nil
	}
	noRepo := ListRepoPulls404JSONResponse{Error: "not_found", Message: "There is no such repository among the ones you may clone."}
	if s.source == nil {
		return noRepo, nil
	}
	pulls, err := s.source.Pulls(ctx, session.UserID, string(request.Params.Provider), request.Params.Repo)
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return noRepo, nil
	case err != nil:
		slog.WarnContext(ctx, "the pull requests could not be listed", "event", "source.pulls_failed", "provider", request.Params.Provider, "error", err.Error())
		return ListRepoPulls502JSONResponse{Error: "provider_unavailable", Message: "The pull requests could not be listed just now. Try again in a minute."}, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	may, err := s.prChoices(ents, 0)
	if err != nil {
		return nil, err
	}
	out := ListRepoPulls200JSONResponse{Pulls: make([]PullRequest, len(pulls))}
	if may != nil {
		out.MayOpen, out.Forks = may.MaxIgloos > 0, may.Forks
	}
	for i, p := range pulls {
		out.Pulls[i] = PullRequest{Number: p.Number, Title: p.Title, Author: p.Author, SourceBranch: p.Source, TargetBranch: p.Target,
			Url: p.WebURL, Draft: p.Draft, Fork: optional(p.Fork), Checks: (*PullRequestChecks)(optional(p.Checks))}
	}
	return out, nil
}

// prSize is the size a person's pull request igloo starts from: their usual
// one, or what defaults.pr_size says where that is less.
func prSize(ents map[string]entitlements.Field) (map[string]int, error) {
	usual, _, err := entitlements.ValidateSettings(registry.All(), ents, nil)
	if err != nil {
		return nil, err
	}
	smaller, out := entitled[map[string]int](ents, "defaults.pr_size"), map[string]int{}
	for _, key := range []string{"igloos.cores", "igloos.memory_mb", "igloos.disk_gb"} {
		var n int
		if err := json.Unmarshal(usual[key], &n); err != nil {
			return nil, fmt.Errorf("%s has no default: %w", key, err)
		}
		if most, ok := smaller[key]; ok {
			n = min(n, most)
		}
		out[key] = n
	}
	return out, nil
}

// prChoices is what opening a pull request gives a person with now igloos
// for one; nil when they may not (spec §11.2).
func (s *Server) prChoices(ents map[string]entitlements.Field, now int64) (*PullRequestChoices, error) {
	if !entitled[bool](ents, "source.pr_environments") {
		return nil, nil
	}
	size, err := prSize(ents)
	if err != nil {
		return nil, err
	}
	out := PullRequestChoices{Igloos: int(now), MaxIgloos: entitled[int](ents, "igloos.max_pr_igloos"),
		GraceHours: int(s.igloos.PRGrace().Hours()), Size: size}
	return &out, s.settings.Decode("source.allow_fork_prs", &out.Forks)
}

// openPR makes n an igloo for the pull request asked for, with the smaller
// size where the request gives none.
func (s *Server) openPR(ctx context.Context, n *igloos.NewIgloo, asked PullRequestRef, settings map[string]any) (*refused, error) {
	refuse := func(status int, code, message string) (*refused, error) {
		return &refused{status: status, body: Error{Error: code, Message: message}}, nil
	}
	ents, err := s.entitlements.For(ctx, n.Owner)
	if err != nil {
		return nil, err
	}
	if ents, _, err = s.forTemplate(ctx, ents, n.Template); err != nil {
		return nil, err
	}
	may, err := s.prChoices(ents, 0)
	if err != nil {
		return nil, err
	}
	if may == nil {
		return refuse(http.StatusForbidden, "pr_not_allowed", "You may not open pull requests in igloos.")
	}
	none := fmt.Sprintf("There is no pull request #%d in a repository of that name you may clone.", asked.Number)
	if s.source == nil {
		return refuse(http.StatusNotFound, "not_found", none)
	}
	repo, pull, err := s.source.Pull(ctx, n.Owner, string(asked.Provider), asked.Repo, asked.Number)
	switch {
	case errors.Is(err, source.ErrNoRepo), errors.Is(err, source.ErrNoPull):
		return refuse(http.StatusNotFound, "not_found", none)
	case err != nil:
		slog.WarnContext(ctx, "a pull request could not be looked up", "event", "source.pull_failed", "provider", asked.Provider, "error", err.Error())
		return refuse(http.StatusBadGateway, "provider_unavailable", "The pull request could not be looked up just now. Try again in a minute.")
	}
	pr, ref, err := igloos.ForPR(repo, pull, may.Forks)
	if no, ok := errors.AsType[*igloos.Refusal](err); ok {
		return refuse(http.StatusConflict, no.Code, no.Message)
	}
	if err != nil {
		return nil, err
	}
	n.PR, n.Repos, n.MaxPRs = &pr, []igloos.RepoRef{ref}, may.MaxIgloos
	for key, v := range may.Size {
		if _, given := settings[key]; !given {
			settings[key] = v
		}
	}
	return nil, nil
}

// iglooPR is the pull request an igloo is for; nil for a normal igloo.
func iglooPR(ig igloos.Igloo) *IglooPullRequest {
	p, err := igloos.PROf(ig)
	if err != nil {
		slog.Warn("an igloo's pull request cannot be read", "event", "igloo.pr_unreadable", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	if p == nil {
		return nil
	}
	out := IglooPullRequest{Provider: SourceProvider(p.Provider), Repo: p.Repo, Number: p.Number, Title: p.Title, Url: p.URL, SourceBranch: p.SourceBranch,
		TargetBranch: p.TargetBranch, Fork: optional(p.Fork), State: IglooPullRequestState(p.State), HeadSha: p.HeadSHA, LatestSha: p.LatestSHA,
		ClosedAt: p.ClosedAt, Unpushed: UnpushedUnknown}
	if p.Work != igloos.WorkUnknown {
		out.Unpushed = IglooPullRequestUnpushed(p.Work)
	}
	return &out
}

// prEnds says when the igloo of a closed pull request is deleted; nothing for
// one that is not, as it is on legal hold or quarantined.
func (s *Server) prEnds(ig igloos.Igloo, out *Igloo) {
	if out.Pr != nil && out.Pr.ClosedAt != nil && !ig.LegalHold && ig.Status != "quarantined" {
		out.Pr.DeletesAt = new(out.Pr.ClosedAt.Add(s.igloos.PRGrace()))
	}
}

func (a answer) VisitUpdateIglooPrResponse(w http.ResponseWriter) error { return a.write(w) }
func (a answer) VisitKeepIglooPrResponse(w http.ResponseWriter) error   { return a.write(w) }

// UpdateIglooPr brings an igloo to its pull request's newest commit (spec
// §11.2).
func (s *Server) UpdateIglooPr(ctx context.Context, request UpdateIglooPrRequestObject) (UpdateIglooPrResponseObject, error) {
	anyway := request.Body != nil && deref(request.Body.Anyway)
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, fmt.Sprintf("pr_update:%t", anyway), func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		// Iglu fetches as the owner, so no one else may ask it to.
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		if ig.OwnerID.String() != by.Actor.UserID {
			return ig, &igloos.Refusal{Code: "owner_only", Message: "Only the igloo's owner can update it: Iglu fetches the pull request with their own access."}
		}
		return s.igloos.UpdatePR(ctx, id, anyway, by)
	})
}

// KeepIglooPr makes a pull request igloo a normal one (spec §11.2).
func (s *Server) KeepIglooPr(ctx context.Context, request KeepIglooPrRequestObject) (KeepIglooPrResponseObject, error) {
	return s.iglooAction(ctx, request.Id.String(), request.Params.IdempotencyKey, "pr_keep", func(ctx context.Context, id string, by audit.Event) (igloos.Igloo, error) {
		ig, err := s.igloos.Get(ctx, id)
		if err != nil {
			return ig, err
		}
		ents, err := s.entitlements.For(ctx, ig.OwnerID.String())
		if err != nil {
			return ig, err
		}
		return s.igloos.KeepPR(ctx, id, entitled[int](ents, "igloos.max_igloos"), by)
	})
}

// ChangeMockPull changes a pull request of the simulated provider (spec §30).
func (s *Server) ChangeMockPull(ctx context.Context, request ChangeMockPullRequestObject) (ChangeMockPullResponseObject, error) {
	if s.mockPulls == nil || request.Body == nil {
		return ChangeMockPull404JSONResponse{Error: "not_found", Message: "There is nothing at this address."}, nil
	}
	if _, ok := currentSession(ctx); !ok {
		return ChangeMockPull401JSONResponse{unauthenticated}, nil
	}
	b := request.Body
	switch b.Do {
	case ChangeMockPullJSONBodyDoPush:
		s.mockPulls.Push(b.Repo, b.Number)
	case ChangeMockPullJSONBodyDoClose:
		s.mockPulls.Set(b.Repo, b.Number, source.Closed)
	case ChangeMockPullJSONBodyDoMerge:
		s.mockPulls.Set(b.Repo, b.Number, source.Merged)
	case ChangeMockPullJSONBodyDoReopen:
		s.mockPulls.Set(b.Repo, b.Number, source.Open)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return ChangeMockPull204Response{}, s.igloos.PRChanged(ctx, string(b.Provider), b.Repo, b.Number)
}

package igloos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// RepoRef is one repository to clone into an igloo, as the igloo's
// repo_refs_json lists them (spec §10, §27).
type RepoRef struct {
	Provider string `json:"provider"`
	// Repo is the repository's full name at its provider.
	Repo    string `json:"repo"`
	Branch  string `json:"branch,omitempty"`
	Shallow bool   `json:"shallow,omitempty"`
	Ref     string `json:"ref,omitempty"`
	// PR is the pull request to check out instead (spec §11.2). Branch is then
	// its source branch, or empty when that cannot be reached from Repo.
	PR int `json:"pr,omitempty"`
}

// RepoSource is what Iglu knows of the repositories a person may clone.
type RepoSource interface {
	Repo(ctx context.Context, userID, provider, fullName string) (source.Repo, error)
	Pull(ctx context.Context, userID, provider, fullName string, number int) (source.Repo, source.PullRequest, error)
	// Authorization is the HTTP Authorization header that clones as the
	// person at the provider.
	Authorization(ctx context.Context, userID, provider string) (string, error)
	// GitToken is a token git can use for the repository as the person,
	// able to push only when write is set (spec §10).
	GitToken(ctx context.Context, userID string, repo source.Repo, write bool) (source.GitToken, error)
}

// Clone clones a repository the owner may clone into their running igloo,
// with the owner's own provider access (spec §10). A clone that fails
// leaves the igloo running and tells the owner why.
func (s *Service) Clone(ctx context.Context, id string, by audit.Event, ref RepoRef) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "clone", from: []string{"running"}, to: "cloning", detail: "Cloning " + ref.Repo,
		check: func(ctx context.Context, ig Igloo) error {
			_, err := s.cloneRequest(ctx, ig.OwnerID, ref)
			return err
		},
		details: map[string]any{"provider": ref.Provider, "repo": ref.Repo, "branch": ref.Branch},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
			if err != nil {
				return err
			}
			return s.cloneInto(ctx, ig.ID, ig.OwnerID, agent, ref)
		},
	})
}

// cloneRequest is what the agent is asked for ref, or a Refusal saying why
// the owner may not clone it.
func (s *Service) cloneRequest(ctx context.Context, owner pgtype.UUID, ref RepoRef) (agentapi.CloneRequest, error) {
	if s.Repos == nil {
		return agentapi.CloneRequest{}, &Refusal{Code: "no_repo", Message: "No repository provider is set up."}
	}
	repo, err := s.Repos.Repo(ctx, owner.String(), ref.Provider, ref.Repo)
	var auth string
	if err == nil {
		auth, err = s.Repos.Authorization(ctx, owner.String(), ref.Provider)
	}
	switch {
	case errors.Is(err, source.ErrNoRepo):
		return agentapi.CloneRequest{}, &Refusal{Code: "no_repo", Message: ref.Repo + " is not a repository the igloo's owner may clone."}
	case errors.Is(err, source.ErrSignIn):
		return agentapi.CloneRequest{}, &Refusal{Code: "sign_in", Message: "The igloo's owner must sign in with this provider again before cloning from it."}
	case err != nil:
		return agentapi.CloneRequest{}, err
	}
	req := agentapi.CloneRequest{URL: repo.CloneURL, Dir: agentapi.DirFor(repo.Name), Branch: ref.Branch, Shallow: ref.Shallow, Ref: ref.Ref, Authorization: auth}
	if ref.PR != 0 {
		req.Branch, req.PR = "", &agentapi.PullRequest{Number: ref.PR, Ref: "refs/heads/" + ref.Branch, PushTo: ref.Branch}
		if ref.Provider == source.GitHub { // it has a pull request's commits, whatever repository they are in
			req.PR.Ref = "refs/pull/" + strconv.Itoa(ref.PR) + "/head"
		}
	}
	if err := req.Check(); err != nil {
		return req, &Refusal{Code: "bad_clone", Message: err.Error()}
	}
	return req, nil
}

// cloneInto asks the agent to clone ref and records how it went. Only a
// database failure is returned: a clone that fails is the owner's to fix,
// not the igloo's.
func (s *Service) cloneInto(ctx context.Context, id, owner pgtype.UUID, agent Agent, ref RepoRef) error {
	q := store.New(s.pool)
	req, err := s.cloneRequest(ctx, owner, ref)
	var got agentapi.Cloned
	if err == nil {
		// Before git runs: with no network access only this opens the provider.
		if err := q.AddIglooProvider(ctx, store.AddIglooProviderParams{ID: id, Provider: ref.Provider}); err != nil {
			return err
		}
		stop := s.watchClone(ctx, id, agent, ref.Repo, req.Dir)
		got, err = agent.Clone(ctx, req)
		stop()
		// An older agent refuses the whole request over a field it does not know.
		var refused *agentapi.Refused
		if (req.Ref != "" || req.PR != nil) && errors.As(err, &refused) && refused.Status == http.StatusBadRequest {
			err = errors.New(refused.Message + " (this igloo's agent may be too old to check out a ref or a pull request)")
		}
	}
	if err == nil {
		if ref.PR != 0 {
			if err := s.checkedOut(ctx, id, got.Head); err != nil {
				return err
			}
		}
		if err := event(ctx, q, id, "clone.done", map[string]any{"provider": ref.Provider, "repo": ref.Repo, "branch": ref.Branch, "dir": got.Dir}); err != nil {
			return err
		}
		n, err := q.RedoIglooSetup(ctx, store.RedoIglooSetupParams{IglooID: id, Provider: ref.Provider, Repo: ref.Repo, Dir: got.Dir, Now: s.stamp()})
		if err != nil {
			return err
		}
		if n > 0 {
			s.wakeSetup()
		}
		if len(got.Pins) == 0 {
			return nil
		}
		return s.honourPins(ctx, id, owner, agent, got.Dir, got.Pins)
	}
	reason := err.Error()
	if err := event(ctx, q, id, "clone.failed", map[string]any{"provider": ref.Provider, "repo": ref.Repo, "error": reason}); err != nil {
		return err
	}
	if s.Notices != nil {
		_, err = s.Notices.Send(ctx, []string{owner.String()}, notify.Notice{
			Kind: notify.IglooCloneFailed, Severity: "warning", Link: "/?igloo=" + id.String(),
			Title: "A repository was not cloned", Body: ref.Repo + " could not be cloned: " + reason,
		})
	}
	return err
}

// watchClone writes the clone's progress on the igloo, which also restarts
// its stuck timer. The returned func stops it and waits. An agent that does
// not answer, an older one among them, just shows no progress.
func (s *Service) watchClone(ctx context.Context, id pgtype.UUID, agent Agent, repo, dir string) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	every := cmp.Or(s.ProgressEvery, 2*time.Second)
	go func() {
		defer close(done)
		tick := time.NewTicker(every)
		defer tick.Stop()
		last := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			percent, err := agent.CloneProgress(ctx, dir)
			if err != nil || percent == last {
				continue
			}
			last = percent
			err = store.New(s.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: id, Status: "cloning", Detail: fmt.Sprintf("Cloning %s (%d%%)", repo, percent)})
			if err != nil && ctx.Err() == nil {
				slog.Warn("a clone's progress was not saved", "event", "igloo.clone_progress_failed", "igloo_id", id.String(), "error", err.Error())
			}
		}
	}()
	return func() { cancel(); <-done }
}

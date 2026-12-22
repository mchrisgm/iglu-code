package igloos

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Starters are the initial commits projects owe their new repositories
// (spec §10.1); *projects.Service is one.
type Starters interface {
	OwedStarter(ctx context.Context, iglooID string) (projects.Owed, bool, error)
	StarterArchive(ctx context.Context, o projects.Owed) ([]byte, error)
	SetCommitStep(ctx context.Context, projectID, step, problem string) error
}

// ErrNoStarter means the igloo's project owes no initial commit.
var ErrNoStarter = errors.New("igloos: no starter is owed")

// Starter is the starter the agent at source, holding token, downloads for
// its project's initial commit (spec §10.1), audited.
func (s *Service) Starter(ctx context.Context, source netip.Addr, token string) ([]byte, error) {
	id, err := s.AgentAt(ctx, source, token)
	if err != nil {
		return nil, err
	}
	if id == "" {
		return nil, ErrNoIgloo
	}
	if s.Starters == nil {
		return nil, ErrNoStarter
	}
	owed, ok, err := s.Starters.OwedStarter(ctx, id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoStarter
	}
	archive, err := s.Starters.StarterArchive(ctx, owed)
	if err != nil {
		return nil, err
	}
	// The firm's code-quality files, from the owner's profile (spec §12.21).
	ig, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	var ents map[string]entitlements.Field
	if s.Entitlements != nil {
		if ents, err = s.Entitlements.For(ctx, ig.OwnerID.String()); err != nil {
			return nil, err
		}
	}
	profile, rules, err := s.codeQuality(ctx, ents)
	if err != nil {
		return nil, err
	}
	if archive, err = projects.AddFiles(archive, codequality.StarterFiles(profile, rules)); err != nil {
		return nil, err
	}
	return archive, s.audit.Write(ctx, audit.Event{
		Actor: audit.Actor{IP: source.String()}, Action: "project.starter_download", TargetType: "project", TargetID: owed.ProjectID, Outcome: audit.Success,
		Details: map[string]any{"igloo_id": id, "template_id": owed.TemplateID, "repo": owed.Repo},
	})
}

// InitStarter makes the initial commit the running igloo's project owes,
// if any, cloning the repository first when the igloo has not.
func (s *Service) InitStarter(ctx context.Context, id string) error {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if ig.Status != "running" {
		return &Refusal{Code: "not_running", Message: "The igloo must be running to make the initial commit."}
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	return s.initStarter(ctx, ig.ID, ig.OwnerID, agent)
}

// initStarter commits and pushes the starter the igloo's project owes, and
// records the step on the project. Only a database failure is returned: a
// commit that fails is shown on the project with Retry.
func (s *Service) initStarter(ctx context.Context, id, owner pgtype.UUID, agent Agent) error {
	if s.Starters == nil {
		return nil
	}
	owed, ok, err := s.Starters.OwedStarter(ctx, id.String())
	if err != nil || !ok {
		return err
	}
	push, err := s.mayPush(ctx, owner.String())
	if err != nil {
		return err
	}
	clone, err := s.cloneRequest(ctx, owner, RepoRef{Provider: owed.Provider, Repo: owed.Repo})
	if !push {
		err = errors.New("your policies do not let you push to repositories")
	}
	if err == nil {
		if err := store.New(s.pool).AddIglooProvider(ctx, store.AddIglooProviderParams{ID: id, Provider: owed.Provider}); err != nil {
			return err
		}
		_, err = agent.Clone(ctx, clone)
		var refused *agentapi.Refused
		if errors.As(err, &refused) && refused.Status == http.StatusConflict {
			err = nil // already cloned
		}
	}
	if err == nil {
		err = agent.InitRepo(ctx, agentapi.InitRepoRequest{Dir: clone.Dir, Branch: owed.Branch, Values: owed.Values,
			AuthorName: owed.AuthorName, AuthorEmail: owed.AuthorEmail, Message: owed.Message})
	}
	step, problem, outcome := projects.StepDone, "", audit.Success
	if err != nil {
		step, problem, outcome = projects.StepFailed, "Repository created; initial commit failed: "+err.Error(), audit.Failure
		slog.WarnContext(ctx, "a project's initial commit failed", "event", "project.initial_commit_failed", "project_id", owed.ProjectID, "igloo_id", id.String(), "error", err.Error())
	}
	if err := s.Starters.SetCommitStep(ctx, owed.ProjectID, step, problem); err != nil {
		return err
	}
	return s.audit.Write(ctx, audit.Event{
		Actor: audit.Actor{UserID: owner.String()}, Action: "project.initial_commit", TargetType: "project", TargetID: owed.ProjectID, Outcome: outcome,
		Details: map[string]any{"igloo_id": id.String(), "template_id": owed.TemplateID, "repo": owed.Repo, "problem": problem},
	})
}

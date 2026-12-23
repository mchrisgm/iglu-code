package projects

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// BranchGuard puts branch protection on projects' new repositories, with
// the firm's identity at the provider (spec §10.1). It waits for the first
// commit, which a protected branch would refuse.
type BranchGuard struct {
	Projects    *Service
	Protections *Protections
	// Providers protect branches, by source provider name.
	Providers map[string]source.Protector
	Audit     *audit.Log
}

// Tick protects the repositories whose first commit is in.
func (g *BranchGuard) Tick(ctx context.Context) error {
	for range 50 {
		id, err := store.New(g.Projects.pool).ClaimOwedProtection(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("projects: owed branch protection: %w", err)
		}
		e, err := g.protect(ctx, id.String())
		if err != nil {
			return err
		}
		if e != nil {
			e.Actor = audit.Actor{Display: "Iglu (branch protection)"}
			if err := g.Audit.Write(ctx, *e); err != nil {
				return err
			}
		}
	}
	return nil
}

// Retry runs a failed or skipped protection again, and returns the event
// for the caller to audit as the person who asked, if any. ok is false when
// there is nothing to run again.
func (g *BranchGuard) Retry(ctx context.Context, projectID string) (e *audit.Event, ok bool, err error) {
	pid, valid := pgUUID(projectID)
	if !valid {
		return nil, false, errNoProject
	}
	// From here a dropped request must not leave the step half-recorded.
	ctx = context.WithoutCancel(ctx)
	if _, err := store.New(g.Projects.pool).ClaimProtectionRetry(ctx, pid); errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("projects: retry branch protection: %w", err)
	}
	e, err = g.protect(ctx, projectID)
	return e, true, err
}

// protect applies the profile and records the step. The event is nil while
// the repository has no commit: nothing happened yet.
func (g *BranchGuard) protect(ctx context.Context, projectID string) (*audit.Event, error) {
	st, ok, err := g.Projects.Setup(ctx, projectID)
	if err != nil || !ok {
		return nil, err
	}
	p, err := g.Protections.Get(ctx, st.ProtectionID)
	var gone *Problem
	switch {
	case errors.As(err, &gone):
		err = errProfileGone
	case err == nil:
		err = g.apply(ctx, st, p)
	default:
		return nil, err
	}

	e := &audit.Event{Action: "project.protection_apply", TargetType: "project", TargetID: projectID, Outcome: audit.Success,
		Details: map[string]any{"profile": st.ProtectionID, "repo": st.FullName, "provider": st.Provider, "branch": st.DefaultBranch}}
	step, problem := StepDone, ""
	switch {
	case errors.Is(err, source.ErrNoBranch):
		return nil, nil // the claim moved the next look on
	case errors.Is(err, source.ErrNoIdentity), errors.Is(err, errProfileGone):
		step = StepSkipped
		problem = "Branch protection was skipped: " + skipReason(err, st.Provider)
		e.Action, e.Outcome = "project.protection_skip", audit.Failure
		e.Details["reason"] = skipReason(err, st.Provider)
	case err != nil:
		step, problem = StepFailed, "Repository created; branch protection failed: "+err.Error()
		e.Outcome = audit.Failure
		e.Details["error"] = err.Error()
	}
	pid, _ := pgUUID(projectID) // Setup took it
	if err := store.New(g.Projects.pool).SetProjectProtectStep(ctx, store.SetProjectProtectStepParams{ProjectID: pid,
		ProtectStep: step, ProtectProblem: problem}); err != nil {
		return nil, fmt.Errorf("projects: record branch protection: %w", err)
	}
	return e, nil
}

var errProfileGone = errors.New("projects: the branch protection profile is gone")

func skipReason(err error, provider string) string {
	switch {
	case errors.Is(err, errProfileGone):
		return "its profile was deleted."
	case provider == source.GitHub:
		return "Iglu has no private key for the firm's GitHub App. An admin can set one up."
	}
	return "Iglu has no service identity for Azure DevOps. An admin can set one up."
}

func (g *BranchGuard) apply(ctx context.Context, st Setup, p Protection) error {
	provider, ok := g.Providers[st.Provider]
	if !ok {
		return source.ErrNoIdentity
	}
	// org/name on GitHub, org/project/name on Azure DevOps.
	parts := strings.Split(st.FullName, "/")
	target := source.Target{Org: parts[0], Name: parts[len(parts)-1], Branch: st.DefaultBranch}
	if len(parts) == 3 {
		target.Project = parts[1]
	}
	return provider.Protect(ctx, target,
		source.Rules{RequirePullRequests: p.RequirePullRequests, MinReviewers: p.MinReviewers,
			BlockForcePush: p.BlockForcePush, Checks: p.RequiredChecks})
}

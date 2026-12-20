package runtimes

import (
	"context"
	"fmt"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Rollout is a staged patch rollout with how far it got (spec §12.22).
type Rollout = store.RuntimeRolloutsRow

// Rollouts lists every rollout, newest first.
func (s *Service) Rollouts(ctx context.Context) ([]Rollout, error) {
	all, err := store.New(s.pool).RuntimeRollouts(ctx)
	if err != nil {
		return nil, fmt.Errorf("runtimes: rollouts: %w", err)
	}
	return all, nil
}

// Pause stops a running rollout reaching more igloos.
func (s *Service) Pause(ctx context.Context, lang, version, reason string) (Rollout, error) {
	n, err := store.New(s.pool).PauseRollout(ctx, store.PauseRolloutParams{Lang: lang, Version: version, Reason: reason})
	return s.after(ctx, lang, version, n, err, &Refusal{"not_running", "This rollout is paused or complete already."})
}

// Resume restarts a paused rollout: its failed igloos are tried again and
// the stage's wait starts over.
func (s *Service) Resume(ctx context.Context, lang, version string) (Rollout, error) {
	n, err := store.New(s.pool).ResumeRollout(ctx, store.ResumeRolloutParams{Lang: lang, Version: version})
	return s.after(ctx, lang, version, n, err, &Refusal{"not_paused", "This rollout is not paused."})
}

func (s *Service) after(ctx context.Context, lang, version string, n int64, err error, no *Refusal) (Rollout, error) {
	if err != nil {
		return Rollout{}, fmt.Errorf("runtimes: rollout: %w", err)
	}
	all, err := s.Rollouts(ctx)
	if err != nil {
		return Rollout{}, err
	}
	for _, r := range all {
		if r.Lang == lang && r.Version == version {
			if n == 0 {
				return r, no
			}
			return r, nil
		}
	}
	return Rollout{}, &Refusal{"not_found", "There is no rollout of " + lang + " " + version + "."}
}

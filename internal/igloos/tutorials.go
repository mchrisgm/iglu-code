package igloos

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/learning"
)

// TutorialStep records a step of an in-workspace tutorial done in an igloo,
// as its owner's action (spec §29.3): the learning centre shows it, and a
// tutorial step waiting on tutorial.workspace_step completes.
func (s *Service) TutorialStep(ctx context.Context, iglooID, walkthrough, step string) error {
	if !learning.WalkthroughStep(walkthrough, step) {
		return &Refusal{Code: "invalid", Message: "There is no such in-workspace tutorial step."}
	}
	ig, err := s.Get(ctx, iglooID)
	if err != nil {
		return err
	}
	return s.audit.Write(ctx, audit.Event{Actor: audit.Actor{UserID: ig.OwnerID.String()}, Action: "tutorial.workspace_step", TargetType: "tutorial_step",
		TargetID: walkthrough + "/" + step, Outcome: audit.Success, Details: map[string]any{"igloo": iglooID}})
}

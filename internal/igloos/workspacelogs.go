package igloos

import (
	"context"
	"errors"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// ErrNotRunning means the igloo is not running, so its agent cannot answer.
var ErrNotRunning = errors.New("igloos: the igloo is not running")

// WorkspaceLogs follows one unit's journal inside a running igloo through its
// agent (spec §19.5), from since or (when it is zero) the last
// agentapi.LogBacklog lines, until ctx ends or fn fails.
func (s *Service) WorkspaceLogs(ctx context.Context, ig Igloo, unit string, since time.Time, fn func(agentapi.LogLine) error) error {
	if ig.Status != "running" {
		return ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	return agent.LogStream(ctx, unit, since, true, fn)
}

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

// Stats follows a running igloo's use every agentapi.StatsEvery through its
// agent (spec §19.5), until ctx ends or fn fails.
func (s *Service) Stats(ctx context.Context, ig Igloo, fn func(agentapi.StatsSample) error) error {
	if ig.Status != "running" {
		return ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	return agent.StatsStream(ctx, func(sample agentapi.StatsSample) error {
		if !hasGPU(ig) {
			sample.GPU = nil
		}
		return fn(sample)
	})
}

// Processes asks a running igloo's agent for its busiest processes and
// listening ports (spec §19.5).
func (s *Service) Processes(ctx context.Context, ig Igloo) (agentapi.Processes, error) {
	if ig.Status != "running" {
		return agentapi.Processes{}, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.Processes{}, err
	}
	return agent.Processes(ctx)
}

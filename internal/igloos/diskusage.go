package igloos

import (
	"context"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// diskTTL is how long a work folder's usage is reused (spec §19.3): the
// walk reads every file, so it runs at most every ten minutes an igloo.
const diskTTL = 10 * time.Minute

// DiskUsage says how much of a running igloo's disk its work folder's
// largest folders take, and when that was measured. checked is false when
// the igloo is not running or its agent did not answer.
func (s *Service) DiskUsage(ctx context.Context, ig Igloo) (usage agentapi.DiskUsage, at time.Time, checked bool) {
	if ig.Status != "running" {
		return usage, at, false
	}
	usage, at, err := s.disk.get(ig.ID, s.Now(), diskTTL, func() (agentapi.DiskUsage, error) {
		agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
		if err != nil {
			return agentapi.DiskUsage{}, err
		}
		return agent.DiskUsage(ctx)
	})
	return usage, at, err == nil
}

// TestData has a running igloo's agent try an attached data source (spec
// §8.4).
func (s *Service) TestData(ctx context.Context, ig Igloo, slug string) (agentapi.DataTest, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.DataTest{}, err
	}
	return agent.TestData(ctx, slug)
}

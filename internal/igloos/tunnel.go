package igloos

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Tunnel connects to a port on a running igloo's own loopback (spec §24.7).
func (s *Service) Tunnel(ctx context.Context, ig Igloo, port int) (agentapi.Stream, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return nil, err
	}
	return agent.Tunnel(ctx, port)
}

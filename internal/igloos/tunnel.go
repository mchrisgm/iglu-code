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

// Person connects to the editor or terminal that a guest or support staff has
// of their own in a running igloo (spec §12.19).
func (s *Service) Person(ctx context.Context, ig Igloo, person, app string) (agentapi.Stream, error) {
	agent, err := s.AgentOf(ig)
	if err != nil {
		return nil, err
	}
	return agent.PersonConn(ctx, person, app)
}

// SSHSession lets one key sign in to a running igloo's SSH server for a
// minute, and returns the host key to expect there (spec §26.3).
func (s *Service) SSHSession(ctx context.Context, ig Igloo, req agentapi.SSHSession) (agentapi.SSHReady, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.SSHReady{}, err
	}
	return agent.SSHSession(ctx, req)
}

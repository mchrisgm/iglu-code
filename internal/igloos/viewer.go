package igloos

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

// ViewFiles lists a folder of an igloo's home for security's read-only
// viewer (spec §15.2). Listing is not audited; each file opened is.
func (s *Service) ViewFiles(ctx context.Context, ig Igloo, path string) (agentapi.Listing, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.Listing{}, err
	}
	return agent.Files(ctx, path)
}

// ViewFile reads the start of one file of an igloo's home for the viewer and
// records igloo.file_view.
func (s *Service) ViewFile(ctx context.Context, ig Igloo, path string, by audit.Event) (agentapi.FileContent, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.FileContent{}, err
	}
	f, err := agent.File(ctx, path)
	if err != nil {
		return f, err
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.file_view", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String(), "path": f.Path, "bytes": f.Size}
	return f, s.audit.Write(ctx, by)
}

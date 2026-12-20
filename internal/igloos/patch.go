package igloos

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Patch asks a running igloo's agent to install its security updates
// through the egress proxy or the firm's mirror, then tells the owner which
// packages changed (spec §12.7). The igloo shows "Installing security
// updates" meanwhile and is running again after.
func (s *Service) Patch(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "patch", from: []string{"running"}, to: "configuring", detail: "Installing security updates",
		work: func(ctx context.Context, ig Igloo, _ string) error {
			agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
			if err != nil {
				return err
			}
			return s.patchWith(ctx, ig.ID, ig.OwnerID, ig.Name, agent)
		},
	})
}

// patchWith records how the upgrade went and tells the owner. Only a
// database failure is returned: a failed upgrade leaves the igloo running.
func (s *Service) patchWith(ctx context.Context, id, owner pgtype.UUID, name string, agent Agent) error {
	q := store.New(s.pool)
	got, err := agent.Patch(ctx)
	n := notify.Notice{Kind: notify.IglooPatched, Severity: "info", Link: "/?igloo=" + id.String()}
	if err != nil {
		if err := event(ctx, q, id, "patch.failed", map[string]any{"error": err.Error()}); err != nil {
			return err
		}
		n.Severity, n.Title, n.Body = "warning", "Security updates were not installed in "+name, "The upgrade failed: "+err.Error()
	} else {
		if err := event(ctx, q, id, "patch.done", map[string]any{"changed": got.Changed}); err != nil {
			return err
		}
		n.Title, n.Body = "Security updates installed in "+name, changedText(got.Changed)
	}
	if s.Notices == nil {
		return nil
	}
	_, err = s.Notices.Send(ctx, []string{owner.String()}, n)
	return err
}

// changedText says which packages an upgrade changed, the first few by name.
func changedText(changed []agentapi.PackageChange) string {
	if len(changed) == 0 {
		return "Everything was already up to date."
	}
	const shown = 5
	names := make([]string, 0, shown)
	for _, c := range changed[:min(len(changed), shown)] {
		if c.From == "" {
			names = append(names, c.Name+" "+c.To+" (new)")
		} else {
			names = append(names, c.Name+" "+c.From+" → "+c.To)
		}
	}
	text := fmt.Sprintf("%d %s updated: %s", len(changed), map[bool]string{true: "package", false: "packages"}[len(changed) == 1], strings.Join(names, ", "))
	if more := len(changed) - shown; more > 0 {
		text += fmt.Sprintf(", and %d more", more)
	}
	return text + "."
}

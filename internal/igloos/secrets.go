package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
)

// applySecrets fetches the catalogue secrets the igloo's settings choose and
// its owner is entitled to, and hands them to the agent (spec §12.10). Every
// fetch is audited by name. A secret the vault cannot give is left out and
// the others still go, so one missing secret does not stop an igloo. Values
// live only in this call: nothing keeps them after the agent has them.
// shortcut: Go strings cannot be wiped, so a value stays in freed memory
// until the collector reuses it; nothing references it after this call.
func (s *Service) applySecrets(ctx context.Context, id, owner pgtype.UUID, agent Agent, settings []byte) error {
	if s.Secrets == nil {
		return nil
	}
	var v struct {
		Chosen []string `json:"secrets.secret_names"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	var entitled []string
	if s.Entitlements != nil {
		ents, err := s.Entitlements.For(ctx, owner.String())
		if err != nil {
			return err
		}
		if f, ok := ents["secrets.secret_names"]; ok {
			if err := json.Unmarshal(f.Value, &entitled); err != nil {
				return fmt.Errorf("secrets.secret_names: %w", err)
			}
		}
	}
	fetched, err := s.Secrets.Fetch(ctx, v.Chosen, entitled)
	if err != nil {
		return err
	}
	out := agentapi.Secrets{Secrets: []agentapi.Secret{}}
	for _, f := range fetched {
		e := audit.Event{Action: "secret.fetch", TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": owner.String(), "secret": f.Secret.ID, "keyvault_secret_name": f.Secret.VaultName, "env_var": f.Secret.EnvVar}}
		if f.Err != nil {
			e.Outcome, e.Details["reason"] = audit.Failure, f.Err.Error()
			slog.WarnContext(ctx, "a secret was not fetched", "event", "igloo.secret_fetch_failed", "igloo_id", id.String(), "secret", f.Secret.ID, "error", f.Err.Error())
		} else {
			out.Secrets = append(out.Secrets, agentapi.Secret{Name: f.Secret.EnvVar, Value: f.Value})
		}
		if err := s.audit.Write(ctx, e); err != nil {
			return err
		}
	}
	return agent.ApplySecrets(ctx, out)
}

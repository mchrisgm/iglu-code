package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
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
	chosen, entitled, err := s.secretChoice(ctx, owner, settings)
	if err != nil {
		return err
	}
	fetched, err := s.Secrets.Fetch(ctx, chosen, entitled)
	if err != nil {
		return err
	}
	out := agentapi.Secrets{Secrets: []agentapi.Secret{}}
	ids := []string{}
	for _, f := range fetched {
		ids = append(ids, f.Secret.ID)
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
	if err := agent.ApplySecrets(ctx, out); err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	return store.New(s.pool).SetDeliveredSecrets(ctx, store.SetDeliveredSecretsParams{ID: id, Ids: ids})
}

// secretChoice reads what the igloo's settings choose and what its owner is
// entitled to, both as secrets.secret_names.
func (s *Service) secretChoice(ctx context.Context, owner pgtype.UUID, settings []byte) (chosen, entitled []string, err error) {
	var v struct {
		Chosen []string `json:"secrets.secret_names"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return nil, nil, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	if s.Entitlements != nil {
		ents, err := s.Entitlements.For(ctx, owner.String())
		if err != nil {
			return nil, nil, err
		}
		if f, ok := ents["secrets.secret_names"]; ok {
			if err := json.Unmarshal(f.Value, &entitled); err != nil {
				return nil, nil, fmt.Errorf("secrets.secret_names: %w", err)
			}
		}
	}
	return v.Chosen, entitled, nil
}

// RefreshSecrets fetches a running igloo's secrets again and hands them to
// its agent, so a value rotated in the vault takes effect without a restart
// (the "Refresh secrets" of spec §12.10). by says who asked.
func (s *Service) RefreshSecrets(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.Status != "running" {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	if s.Secrets == nil {
		return ig, nil
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return Igloo{}, err
	}
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.refresh_secrets", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String()}
	if err := s.applySecrets(ctx, ig.ID, ig.OwnerID, agent, ig.SettingsJson); err != nil {
		by.Outcome, by.Details["reason"] = audit.Failure, err.Error()
		if auditErr := s.audit.Write(ctx, by); auditErr != nil {
			return Igloo{}, auditErr
		}
		return Igloo{}, err
	}
	return ig, s.audit.Write(ctx, by)
}

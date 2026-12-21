package igloos

import (
	"context"
	"errors"
	"fmt"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// rotateAgent gives a started igloo's agent a new agent token and control
// token (spec §12.3: rotated on every resume; D-122). The new hash and sealed
// control token are written in a transaction that commits only once the
// agent has taken them, so a refusal leaves both sides on the old pair. It
// returns the agent dialled with the new control token.
func (s *Service) rotateAgent(ctx context.Context, ig Igloo, agent Agent) (Agent, error) {
	creds := agentapi.Credentials{Token: randomToken(), Control: randomToken()}
	sealed, err := s.keys.Seal([]byte(creds.Control), controlContext(ig.ID))
	if err != nil {
		return nil, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }() // a no-op after Commit
	n, err := store.New(tx).RotateAgentTokens(ctx, store.RotateAgentTokensParams{ID: ig.ID, TokenHash: keyHash(creds.Token), ControlSealed: sealed, Was: ig.AgentControlSealed})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errors.New("the agent's credentials changed while they were being rotated")
	}
	if err := agent.Rotate(ctx, creds); err != nil {
		return nil, fmt.Errorf("the agent did not take new tokens: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		// The agent now accepts only the new control token, which is lost
		// with the transaction: only a rebuild gets back in.
		return nil, fmt.Errorf("the agent took new tokens that were not saved, so Iglu can no longer reach it; rebuild the igloo: %w", err)
	}
	return s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, sealed)
}

// revokeAgentToken replaces the agent token's hash with one of a token
// nobody holds (spec §12.3: revoked on quarantine). The control token stays,
// so Iglu can still reach the agent; the next start issues a new pair.
func revokeAgentToken(ctx context.Context, q *store.Queries, ig Igloo) error {
	return q.RevokeAgentToken(ctx, store.RevokeAgentTokenParams{ID: ig.ID, TokenHash: keyHash(randomToken())})
}

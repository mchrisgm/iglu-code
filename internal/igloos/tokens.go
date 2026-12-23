package igloos

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// errRenewed: the agent got other credentials since Iglu read them.
var errRenewed = errors.New("the agent's credentials changed while they were being rotated")

// renewAgent waits for a started igloo's agent and rotates its tokens. An
// agent whose disk went back asks for new ones as it boots (AskAgain). When it
// gets them in between, they are the ones to rotate.
func (s *Service) renewAgent(ctx context.Context, ig Igloo) (Agent, error) {
	for again := true; ; again = false {
		now, agent, err := s.awaitAgent(ctx, ig.ID)
		if err != nil {
			return nil, fmt.Errorf("the agent did not answer after the start: %w", err)
		}
		ig.AgentControlSealed = now.AgentControlSealed
		agent, err = s.rotateAgent(ctx, ig, agent)
		if !again || !errors.Is(err, errRenewed) {
			return agent, err
		}
	}
}

// rotateAgent gives a started igloo's agent a new agent token and control
// token (spec §12.3: rotated on every resume; D-122). The new hash and sealed
// control token are written in a transaction that commits only once the
// agent has taken them, so a refusal leaves both sides on the old pair. An
// answer that was lost proves nothing, so the agent is then asked with the
// new control token. The agent itself keeps accepting the old control token
// until the new one is used, so a start that still fails here is healed by
// the next one. It returns the agent dialled with the new control token.
func (s *Service) rotateAgent(ctx context.Context, ig Igloo, agent Agent) (Agent, error) {
	creds := agentapi.Credentials{Token: randomToken(), Control: randomToken()}
	sealed, err := s.keys.Seal([]byte(creds.Control), controlContext(ig.ID))
	if err != nil {
		return nil, err
	}
	next, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, sealed)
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
		return nil, errRenewed
	}
	if err := agent.Rotate(ctx, creds); err != nil {
		// The call may have failed because ctx ended.
		var done context.CancelFunc
		ctx, done = context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer done()
		if !s.answers(ctx, next) {
			return nil, fmt.Errorf("the agent did not take new tokens: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		// The next start heals this, unless the agent was asked with the new
		// token above or is older than the one that keeps the old token.
		return nil, fmt.Errorf("the agent took new tokens that were not saved; stop and start the igloo, and rebuild it if its agent still refuses Iglu: %w", err)
	}
	return next, nil
}

// answers asks the agent for its status a few times: the network that lost
// one answer may lose the next.
func (s *Service) answers(ctx context.Context, agent Agent) bool {
	for range 3 {
		if _, err := agent.Status(ctx); err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(s.retry):
		}
	}
	return false
}

// revokeAgentToken replaces the agent token's hash with one of a token
// nobody holds (spec §12.3: revoked on quarantine). The control token stays,
// so Iglu can still reach the agent; the next start issues a new pair.
func revokeAgentToken(ctx context.Context, q *store.Queries, ig Igloo) error {
	return q.RevokeAgentToken(ctx, store.RevokeAgentTokenParams{ID: ig.ID, TokenHash: keyHash(randomToken())})
}

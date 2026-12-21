package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

// hooks sends the igloo's code-quality checks when the agent's copy differs
// (spec §12.21): the profile and mode its owner's policies give.
func (r *Reconciler) hooks(ctx context.Context, agent Agent, ents map[string]entitlements.Field, st agentapi.Status) error {
	req, err := r.hooksRequest(ctx, ents)
	if err != nil {
		return err
	}
	if agentapi.HooksHash(req) == st.HooksHash {
		return nil
	}
	return agent.ApplyHooks(ctx, req)
}

func (r *Reconciler) hooksRequest(ctx context.Context, ents map[string]entitlements.Field) (agentapi.HooksRequest, error) {
	var s struct{ Profile, Mode string }
	for key, to := range map[string]*string{"code_quality.profile": &s.Profile, "code_quality.mode": &s.Mode} {
		if f, ok := ents[key]; ok && len(f.Value) > 0 {
			if err := json.Unmarshal(f.Value, to); err != nil {
				return agentapi.HooksRequest{}, fmt.Errorf("%s: %w", key, err)
			}
		}
	}
	if s.Mode == "" {
		s.Mode = "off"
	}
	profiles := codequality.NewProfiles(r.svc.pool)
	p, err := profiles.Get(ctx, s.Profile)
	if err != nil && s.Profile != "" {
		// A policy naming a profile that isn't there: the firm default, not no checks.
		slog.WarnContext(ctx, "a policy names a code-quality profile that does not exist", "event", "igloos.code_quality_profile_missing", "profile", s.Profile)
		p, err = profiles.Get(ctx, codequality.Default)
	}
	if err != nil {
		return agentapi.HooksRequest{}, err
	}
	return agentapi.HooksRequest{Mode: s.Mode, PreCommitConfig: codequality.PreCommitConfig(p), RuffTOML: p.RuffTOML,
		Prettierrc: p.Prettierrc, Fixes: codequality.Fixes(p)}, nil
}

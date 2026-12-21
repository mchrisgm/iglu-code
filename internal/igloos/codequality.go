package igloos

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/codequality"
)

// hooks sends the igloo's code-quality checks when the agent's copy differs
// (spec §12.21): the profile and mode its policies give, from settings.
func (r *Reconciler) hooks(ctx context.Context, agent Agent, settings []byte, st agentapi.Status) error {
	req, err := r.hooksRequest(ctx, settings)
	if err != nil {
		return err
	}
	if agentapi.HooksHash(req) == st.HooksHash {
		return nil
	}
	return agent.ApplyHooks(ctx, req)
}

func (r *Reconciler) hooksRequest(ctx context.Context, settings []byte) (agentapi.HooksRequest, error) {
	var s struct {
		Profile string `json:"code_quality.profile"`
		Mode    string `json:"code_quality.mode"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		return agentapi.HooksRequest{}, err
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

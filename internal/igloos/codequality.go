package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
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
	secretMode := "off"
	if f, ok := ents["hygiene.secret_scanning"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &secretMode); err != nil {
			return agentapi.HooksRequest{}, fmt.Errorf("hygiene.secret_scanning: %w", err)
		}
	}
	var rules []codequality.SecretRule
	if r.svc.Settings != nil {
		if err := r.svc.Settings.Decode("hygiene.secret_rules", &rules); err != nil {
			return agentapi.HooksRequest{}, fmt.Errorf("hygiene.secret_rules: %w", err)
		}
	}
	return agentapi.HooksRequest{Mode: s.Mode, PreCommitConfig: codequality.PreCommitConfig(p), RuffTOML: p.RuffTOML,
		Prettierrc: p.Prettierrc, Fixes: codequality.Fixes(p), SecretMode: secretMode, SecretRules: codequality.SecretRulesTOML(rules)}, nil
}

// maxDayBlocks bounds one igloo's count for a day: the spool is written by
// the dev user, so the agent's numbers are not trusted beyond reason.
const maxDayBlocks = 10000

// recordBlocks keeps the agent's per-day counts of commits the firm's
// checks stopped (spec §12.21 weekly report). Days outside the agent's
// window, by Iglu's clock, are dropped.
func (r *Reconciler) recordBlocks(ctx context.Context, t store.ReconcileTargetsRow, blocks map[string]int) error {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	q := store.New(r.svc.pool)
	for day, n := range blocks {
		d, err := time.Parse(time.DateOnly, day)
		if err != nil || d.After(today.AddDate(0, 0, 1)) || d.Before(today.AddDate(0, 0, -agentapi.HookBlockDays)) {
			continue
		}
		if err := q.RecordCodeQualityBlocks(ctx, store.RecordCodeQualityBlocksParams{IglooID: t.ID, OwnerID: t.OwnerID,
			Day: pgtype.Date{Time: d, Valid: true}, Blocks: int32(min(max(n, 0), maxDayBlocks))}); err != nil { //nolint:gosec // clamped above
			return err
		}
	}
	return nil
}

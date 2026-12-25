package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// hooks sends the igloo's code-quality checks when the agent's copy differs
// (spec §12.21): the profile and mode its owner's policies give. It records what
// they stopped and found.
func (r *Reconciler) hooks(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, ents map[string]entitlements.Field, st agentapi.Status) error {
	req, err := r.hooksRequest(ctx, ents)
	if err != nil {
		return err
	}
	if agentapi.HooksHash(req) != st.HooksHash {
		if err := agent.ApplyHooks(ctx, req); err != nil {
			return err
		}
	}
	if err := r.recordBlocks(ctx, t, st.HookBlocks); err != nil {
		return err
	}
	return r.recordSecretEvents(ctx, t, st.SecretEvents)
}

func (r *Reconciler) hooksRequest(ctx context.Context, ents map[string]entitlements.Field) (agentapi.HooksRequest, error) {
	mode := ""
	if f, ok := ents["code_quality.mode"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &mode); err != nil {
			return agentapi.HooksRequest{}, fmt.Errorf("code_quality.mode: %w", err)
		}
	}
	if mode == "" {
		mode = "off"
	}
	p, rules, err := r.svc.codeQuality(ctx, ents)
	if err != nil {
		return agentapi.HooksRequest{}, err
	}
	secretMode := "off"
	if f, ok := ents["hygiene.secret_scanning"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &secretMode); err != nil {
			return agentapi.HooksRequest{}, fmt.Errorf("hygiene.secret_scanning: %w", err)
		}
	}
	return agentapi.HooksRequest{Mode: mode, PreCommitConfig: codequality.PreCommitConfig(p), RuffTOML: p.RuffTOML,
		Prettierrc: p.Prettierrc, Fixes: codequality.Fixes(p), SecretMode: secretMode, SecretRules: codequality.SecretRulesTOML(rules)}, nil
}

// codeQuality is the profile the person's policies give and the firm's
// secret rules.
func (s *Service) codeQuality(ctx context.Context, ents map[string]entitlements.Field) (codequality.Profile, []codequality.SecretRule, error) {
	var id string
	if f, ok := ents["code_quality.profile"]; ok && len(f.Value) > 0 {
		if err := json.Unmarshal(f.Value, &id); err != nil {
			return codequality.Profile{}, nil, fmt.Errorf("code_quality.profile: %w", err)
		}
	}
	profiles := codequality.NewProfiles(s.pool)
	p, err := profiles.Get(ctx, id)
	if err != nil && id != "" {
		// A policy naming a profile that isn't there: the firm default, not no checks.
		slog.WarnContext(ctx, "a policy names a code-quality profile that does not exist", "event", "igloos.code_quality_profile_missing", "profile", id)
		p, err = profiles.Get(ctx, codequality.Default)
	}
	if err != nil {
		return codequality.Profile{}, nil, err
	}
	var rules []codequality.SecretRule
	if s.Settings != nil {
		if err := s.Settings.Decode("hygiene.secret_rules", &rules); err != nil {
			return codequality.Profile{}, nil, fmt.Errorf("hygiene.secret_rules: %w", err)
		}
	}
	return p, rules, nil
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

// secretEventOK says whether a finding the agent reports reads as one the
// hook wrote: the spool is dev-writable, so every field is checked before
// it reaches the audit log.
func secretEventOK(e agentapi.SecretEvent) bool {
	_, err := time.Parse(time.RFC3339, e.At)
	return err == nil && e.ID != "" && len(e.ID) <= 100 && slices.Contains([]string{"pre-commit", "pre-push"}, e.Hook) &&
		slices.Contains([]string{"warned", "blocked"}, e.Outcome) && len(e.Repo) <= 500 && e.Rule != "" && len(e.Rule) <= 100 &&
		len(e.File) <= 1000 && e.Line >= 0 && len(e.Commit) <= 64
}

// recordSecretEvents writes each new secret-scanning finding to the audit
// log, once (spec §12.12): rule, file, line, repository and commit, never
// the secret, by the igloo's owner. Blocked findings are denied actions.
func (r *Reconciler) recordSecretEvents(ctx context.Context, t store.ReconcileTargetsRow, events []agentapi.SecretEvent) error {
	q := store.New(r.svc.pool)
	for _, e := range events {
		if !secretEventOK(e) {
			continue
		}
		fresh, err := q.NoteSecretScanEvent(ctx, store.NoteSecretScanEventParams{IglooID: t.ID, EventID: e.ID, Blocked: e.Outcome == "blocked"})
		if err != nil {
			return err
		}
		if !fresh {
			continue
		}
		outcome := audit.Success
		if e.Outcome == "blocked" {
			outcome = audit.Denied
		}
		if err := r.svc.audit.Write(ctx, audit.Event{Actor: audit.Actor{UserID: t.OwnerID.String()}, Action: "igloo.secret_detected",
			TargetType: "igloo", TargetID: t.ID.String(), Outcome: outcome, Details: map[string]any{
				"hook": e.Hook, "outcome": e.Outcome, "repo": e.Repo, "rule": e.Rule, "file": e.File, "line": e.Line,
				"commit": e.Commit, "at": e.At}}); err != nil {
			return err
		}
	}
	return nil
}

package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Patch rollouts (spec §12.22): a newly published patch of a release line
// goes to the running igloos on an older patch of that line whose owner
// has runtimes.auto_patch, a stable 5%, then 25%, then all of them, each
// stage after runtimes.rollout_stage_hours. It installs beside the old
// patch and becomes the default, so the next new shell or kernel uses it;
// the old patch is taken out at the igloo's next Finish. A rollout pauses
// once more than 2% of the igloos it reached failed.

// rolloutStages are the shares of igloos each stage reaches, in percent.
var rolloutStages = []int32{5, 25, 100}

// rolloutFailShare is the share of failed igloos, in percent, above which
// a rollout pauses (as the agent rollout, §15.4).
const rolloutFailShare = 2

// rolloutPlan is what one reconcile pass knows of the active rollouts.
type rolloutPlan struct {
	active  []store.RuntimeRolloutsRow
	reached map[string]bool // lang@version/igloo
}

func (s *Service) rolloutPlan(ctx context.Context) (rolloutPlan, error) {
	q := store.New(s.pool)
	all, err := q.RuntimeRollouts(ctx)
	if err != nil {
		return rolloutPlan{}, err
	}
	plan := rolloutPlan{reached: map[string]bool{}}
	for _, r := range all {
		if !r.CompletedAt.Valid && r.PausedReason == "" {
			plan.active = append(plan.active, r)
		}
	}
	if len(plan.active) == 0 {
		return plan, nil
	}
	rows, err := q.RolloutReached(ctx)
	if err != nil {
		return rolloutPlan{}, err
	}
	for _, r := range rows {
		plan.reached[r.Lang+"@"+r.Version+"/"+r.IglooID.String()] = true
	}
	return plan, nil
}

// reaches says whether an active rollout has yet to reach an igloo in its
// stage. It may still not concern the igloo: patch looks closer.
func (p rolloutPlan) reaches(id pgtype.UUID) bool {
	return slices.ContainsFunc(p.active, func(ro store.RuntimeRolloutsRow) bool {
		return !p.reached[ro.Lang+"@"+ro.Version+"/"+id.String()] && inStage(id, ro.Lang, ro.Version, ro.Stage)
	})
}

// patchAll installs the patches that the igloos are due, Workers at a time. An
// install may take 20 minutes (spec §12.22), so this runs beside the passes.
func (r *Reconciler) patchAll(ctx context.Context, due []pgtype.UUID) {
	work := make(chan pgtype.UUID)
	var wg sync.WaitGroup
	for range max(r.Workers, 1) {
		wg.Go(func() {
			for id := range work {
				if err := r.patchOne(ctx, id); err != nil {
					slog.ErrorContext(ctx, "an igloo's language patch was not installed", "event", "igloo.runtime_patch_skipped", "igloo_id", id.String(), "error", err.Error())
				}
			}
		})
	}
	for _, id := range due {
		work <- id
	}
	close(work)
	wg.Wait()
}

// patchOne reads the igloo and the rollouts again, which may have stopped or
// paused since the pass that found it due.
func (r *Reconciler) patchOne(ctx context.Context, id pgtype.UUID) error {
	plan, err := r.svc.rolloutPlan(ctx)
	if err != nil {
		return err
	}
	now, err := store.New(r.svc.pool).ReconcileTargets(ctx, id)
	if err != nil || len(now) == 0 || now[0].NetworkCut {
		return err
	}
	ents, err := r.entsOf(ctx, now[0])
	if err != nil {
		return err
	}
	return r.svc.patch(ctx, plan, id, ents, now[0].SettingsJson)
}

// inStage says whether an igloo falls in a stage's share: a stable bucket
// from its id and the rollout, so the 5% are also in the 25%.
func inStage(id pgtype.UUID, lang, version string, stage int32) bool {
	h := fnv.New32a()
	_, _ = h.Write(id.Bytes[:])
	_, _ = h.Write([]byte(lang + "@" + version))
	return int32(h.Sum32()%100) < stage
}

// autoPatch reads runtimes.auto_patch from an owner's entitlements, on
// when unset (its default).
func autoPatch(ents map[string]entitlements.Field) bool {
	on := true
	if f, ok := ents["runtimes.auto_patch"]; ok && len(f.Value) > 0 {
		_ = json.Unmarshal(f.Value, &on)
	}
	return on
}

// patch moves one running igloo to each active rollout's patch it is due,
// and records how that went. Only store errors are returned: an igloo that
// fails is counted against its rollout.
func (s *Service) patch(ctx context.Context, plan rolloutPlan, id pgtype.UUID, ents map[string]entitlements.Field, settings []byte) error {
	if len(plan.active) == 0 || !autoPatch(ents) {
		return nil
	}
	var set struct {
		Allowed map[string][]string `json:"runtimes.allowed"`
	}
	if err := json.Unmarshal(settings, &set); err != nil {
		return fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	for _, ro := range plan.active {
		if plan.reached[ro.Lang+"@"+ro.Version+"/"+id.String()] || !inStage(id, ro.Lang, ro.Version, ro.Stage) {
			continue
		}
		if !slices.ContainsFunc(set.Allowed[ro.Lang], func(p string) bool { return runtimes.Matches(p, ro.Version) }) {
			continue
		}
		ig, err := s.Get(ctx, id.String())
		if err != nil {
			return err
		}
		chosen := map[string]runtimes.Choice{}
		if err := json.Unmarshal(ig.RuntimesJson, &chosen); err != nil {
			return fmt.Errorf("the igloo's language versions cannot be read: %w", err)
		}
		c, ok := chosen[ro.Lang]
		// A version a repository pinned is the repository's to move.
		if !ok || c.Source == "repo" || runtimes.Line(c.Version) != runtimes.Line(ro.Version) || runtimes.Compare(c.Version, ro.Version) >= 0 {
			continue
		}
		builds, err := store.New(s.pool).InstallableRuntimes(ctx, ig.WorkspaceKind == KindWindowsVM)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(builds, func(r store.InstallableRuntimesRow) bool { return r.Lang == ro.Lang && r.Version == ro.Version }) {
			continue // none for its kind of igloo; the rollout starts again when one is published
		}
		outcome := store.RecordRolloutIglooParams{Lang: ro.Lang, Version: ro.Version, IglooID: id, FromVersion: c.Version, Ok: true}
		if err := s.installDefault(ctx, ig, ro.Lang, ro.Version, c.Source); err != nil {
			if now, gone := s.Get(ctx, id.String()); gone != nil || now.Status != "running" {
				return gone // cut short because the igloo stops: no fault of the patch, and it is due again
			}
			outcome.Ok, outcome.Error = false, err.Error()
			slog.WarnContext(ctx, "a patch rollout failed in an igloo", "event", "igloo.runtime_patch_failed", "igloo_id", id.String(),
				"lang", ro.Lang, "version", ro.Version, "error", err.Error())
		}
		if err := store.New(s.pool).RecordRolloutIgloo(ctx, outcome); err != nil {
			return err
		}
		result := audit.Success
		if !outcome.Ok {
			result = audit.Failure
		}
		if err := s.audit.Write(ctx, audit.Event{
			Action: "igloo.runtime.patch", TargetType: "igloo", TargetID: id.String(), Outcome: result,
			Details: map[string]any{"owner": ig.OwnerID.String(), "lang": ro.Lang, "from_version": c.Version, "to_version": ro.Version, "error": outcome.Error},
		}); err != nil {
			return err
		}
	}
	return nil
}

// advanceRollouts pauses each active rollout above the failure share and
// moves the others to their next stage once the current one has run for
// runtimes.rollout_stage_hours. Each change is audited.
func (s *Service) advanceRollouts(ctx context.Context) error {
	q := store.New(s.pool)
	all, err := q.RuntimeRollouts(ctx)
	if err != nil {
		return err
	}
	soak := time.Duration(s.days("runtimes.rollout_stage_hours")) * time.Hour
	for _, ro := range all {
		if ro.CompletedAt.Valid || ro.PausedReason != "" {
			continue
		}
		target := ro.Lang + " " + ro.Version
		if reached := ro.Updated + ro.Failed; ro.Failed > 0 && ro.Failed*100 > reached*rolloutFailShare {
			reason := fmt.Sprintf("%d of the %d igloos it reached failed.", ro.Failed, reached)
			if n, err := q.PauseRollout(ctx, store.PauseRolloutParams{Lang: ro.Lang, Version: ro.Version, Reason: reason}); err != nil || n == 0 {
				return err
			}
			if err := s.audit.Write(ctx, audit.Event{Action: "runtime.rollout.pause", TargetType: "runtime", TargetID: target, Outcome: audit.Success,
				Details: map[string]any{"stage": ro.Stage, "reason": reason, "automatic": true}}); err != nil {
				return err
			}
			continue
		}
		i := slices.Index(rolloutStages, ro.Stage)
		if i < 0 || i == len(rolloutStages)-1 || s.Now().Before(ro.StageAt.Time.Add(soak)) {
			continue
		}
		next := rolloutStages[i+1]
		if err := q.SetRolloutStage(ctx, store.SetRolloutStageParams{Lang: ro.Lang, Version: ro.Version, Stage: next}); err != nil {
			return err
		}
		if err := s.audit.Write(ctx, audit.Event{Action: "runtime.rollout.advance", TargetType: "runtime", TargetID: target, Outcome: audit.Success,
			Details: map[string]any{"from": ro.Stage, "stage": next}}); err != nil {
			return err
		}
	}
	return nil
}

// dropReplacedPatches takes the patches rollouts replaced out of a running
// igloo, at its Finish ("the old patch stays until the next Finish").
// Nothing is lost if it fails: the patch stays until the next Finish.
func (s *Service) dropReplacedPatches(ctx context.Context, ig Igloo) {
	q := store.New(s.pool)
	old, err := q.ReplacedPatches(ctx, ig.ID)
	if err == nil && len(old) > 0 {
		err = s.dropPatches(ctx, ig, old)
	}
	if err != nil {
		slog.WarnContext(ctx, "replaced patches could not be taken out", "event", "igloo.runtime_patch_cleanup_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

func (s *Service) dropPatches(ctx context.Context, ig Igloo, old []store.ReplacedPatchesRow) error {
	q := store.New(s.pool)
	chosen := map[string]runtimes.Choice{}
	if err := json.Unmarshal(ig.RuntimesJson, &chosen); err != nil {
		return err
	}
	installed, err := q.IglooRuntimeArtifacts(ctx, ig.ID)
	if err != nil {
		return err
	}
	req := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{}, Defaults: map[string]string{}}
	var gone []store.ReplacedPatchesRow
	for _, o := range old {
		if c, ok := chosen[o.Lang]; ok && c.Version == o.FromVersion {
			continue // the default again, after an upgrade back or a switch
		}
		gone = append(gone, o)
		req.Remove = append(req.Remove, agentapi.Runtime{Lang: o.Lang, Version: o.FromVersion})
	}
	if len(gone) == 0 {
		return nil
	}
	for _, r := range installed {
		if !slices.ContainsFunc(gone, func(o store.ReplacedPatchesRow) bool { return o.Lang == r.Lang && o.FromVersion == r.Version }) {
			req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: r.Lang, Version: r.Version, SHA256: r.Sha256})
		}
	}
	for lang, c := range chosen {
		req.Defaults[lang] = c.Version
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return err
	}
	if _, err := installLanguages(ctx, agent, req); err != nil {
		return err
	}
	for _, o := range gone {
		if err := q.ForgetIglooRuntime(ctx, store.ForgetIglooRuntimeParams{IglooID: ig.ID, Lang: o.Lang, Version: o.FromVersion}); err != nil {
			return err
		}
	}
	return nil
}

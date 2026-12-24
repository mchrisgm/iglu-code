package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// quarantinable are the statuses an igloo can be quarantined from: any that
// is settled and not gone.
var quarantinable = []string{"running", "stopped", "saved", "archived", "error"}

// Quarantine is what a quarantined igloo's record keeps (igloos.quarantine_json).
type Quarantine struct {
	Reason string    `json:"reason"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
	// Was is the status before, Snapshots the forensic save points taken.
	Was       string   `json:"was"`
	Snapshots []string `json:"snapshots"`
	// SecretsCleared is false when the agent could not be asked to delete
	// them; tmpfs empties at the next stop.
	SecretsCleared bool `json:"secrets_cleared"`
	// TokenRevoked says the agent token no longer works (spec §12.3).
	TokenRevoked bool `json:"token_revoked"`
	// Problems are the steps that did not work; the quarantine holds anyway.
	Problems []string `json:"problems,omitempty"`
	// QuotaExcluded is set when an admin stops it counting toward the
	// owner's igloo limit.
	QuotaExcluded bool `json:"quota_excluded,omitempty"`
}

// QuarantineOf reads an igloo's quarantine record, or nil when it has none.
func QuarantineOf(ig Igloo) *Quarantine {
	var q Quarantine
	if json.Unmarshal(ig.QuarantineJson, &q) != nil || q.At.IsZero() {
		return nil
	}
	return &q
}

// Quarantine takes an igloo out of its owner's hands for investigation
// (spec §15.2), in the spec's order: the firewall cut but for Iglu's agent
// access (the egress proxy and anything checking the cut deny it from then
// on), its secrets and data credentials deleted from tmpfs, its jobs frozen where they stand, a live forensic-<time> snapshot, and,
// when stop is set, a graceful stop and a second snapshot of the still disk;
// then legal hold and the status quarantined. A step that fails is recorded
// and the rest go on: an igloo under review must not stay open because one
// step failed. An igloo another action holds is cut off at once and then
// waited for, up to quarantineWait; if it never settles the answer is Busy
// and the cut stays. Quarantining an igloo again runs the cut, the token revocation
// and the secrets wipe that failed, and with stop stops a container still
// running and snapshots it; with neither, it is returned as it is.
func (s *Service) Quarantine(ctx context.Context, id, reason string, stop bool, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.Status == "creating" || slices.Contains(transitional, ig.Status) {
		if ig, err = s.cutAndSettle(ctx, ig, reason, by); err != nil {
			return Igloo{}, err
		}
	}
	if ig.Status == "quarantined" {
		return s.requarantine(ctx, ig, stop, by)
	}
	if !slices.Contains(quarantinable, ig.Status) {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	q := Quarantine{Reason: reason, By: by.Actor.UserID, At: s.Now().UTC(), Was: ig.Status, Snapshots: []string{}}
	if s.Settings != nil {
		// Unreadable leaves it counting, which is the stricter choice.
		_ = s.Settings.Decode("quarantine.exclude_from_quota", &q.QuotaExcluded)
	}
	problem := func(step string, err error) { q.Problems = append(q.Problems, step+": "+err.Error()) }
	cut := by
	cut.Details = map[string]any{"reason": reason, "quarantine": true}
	if err := s.cutNetwork(ctx, id, cut); err != nil {
		problem("firewall", err)
	}
	if err := revokeAgentToken(ctx, store.New(s.pool), ig); err != nil {
		problem("agent token", err)
	} else {
		q.TokenRevoked = true
	}
	running, known := ig.Status == "running", true
	if ig.Status == "error" && ig.Vmid.Valid && ig.Node != "" {
		if running, err = s.containerRuns(ctx, ig); err != nil {
			known = false
			problem("container state", err)
		}
	}
	if running {
		if q.SecretsCleared, err = s.wipeSecrets(ctx, ig); err != nil {
			problem("secrets", err)
		}
		if err := s.freezeJobs(ctx, ig); err != nil {
			problem("jobs", err)
		}
	} else if known {
		q.SecretsCleared = true // tmpfs is empty while the container is stopped
	}
	if ig.Vmid.Valid && ig.Node != "" {
		snap := func(suffix, what string) {
			name := forensicPrefix + s.Now().UTC().Format("20060102-150405") + suffix
			if err := s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, "Forensic snapshot by Iglu ("+what+"): "+reason)
			}); err != nil {
				problem("snapshot", err)
				return
			}
			q.Snapshots = append(q.Snapshots, name)
		}
		snap("", "live")
		if stop && running {
			if err := s.stopHeld(ctx, ig); err != nil {
				problem("stop", err)
			} else {
				snap("-stopped", "stopped")
			}
		}
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return Igloo{}, err
	}
	var publishes []store.TemplatePublish
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		qs := store.New(tx)
		done, err := qs.QuarantineIgloo(ctx, store.QuarantineIglooParams{ID: ig.ID, QuarantineJson: raw, ExpectedStatus: ig.Status})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Busy{Status: "changed while it was being quarantined"}
		}
		if err != nil {
			return err
		}
		ig = done
		// Nobody else is to work with what is in it.
		if publishes, err = qs.OpenPublishesOf(ctx, ig.ID); err != nil {
			return err
		}
		for _, x := range publishes {
			if err := s.endPublishIn(ctx, tx, x, "failed", "The igloo it is made from is under review.", audit.Event{}); err != nil {
				return err
			}
		}
		if err := event(ctx, qs, ig.ID, "action.quarantine", map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		given := by.Details
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.quarantine", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "from": q.Was, "reason": reason, "snapshots": q.Snapshots, "secrets_cleared": q.SecretsCleared, "token_revoked": q.TokenRevoked, "problems": q.Problems}
		maps.Copy(by.Details, given)
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, err
	}
	if !ig.NetworkCutAt.Valid { // an emergency stop's restore let go of it meanwhile
		if err := s.cutNetwork(ctx, id, cut); err != nil {
			problem("firewall", err)
			raw, _ := json.Marshal(q) // marshalled above
			if _, err := store.New(s.pool).SetQuarantineJSON(ctx, store.SetQuarantineJSONParams{ID: ig.ID, QuarantineJson: raw}); err != nil {
				return Igloo{}, err
			}
		}
		if ig, err = s.Get(ctx, id); err != nil {
			return ig, err
		}
	}
	for _, p := range publishes {
		s.wakePublishes() // its copies go from the cluster
		if x, err := s.Publishing(ctx, p.ID.String()); err != nil {
			slog.WarnContext(ctx, "an author was not told that their team template ended", "event", "team_template.notice_failed", "publish_id", p.ID.String(), "error", err.Error())
		} else {
			s.tellOutcome(ctx, x)
		}
	}
	return ig, nil
}

// quarantineWait bounds how long Quarantine waits for a busy igloo, as an
// emergency stop does.
const quarantineWait = 10 * time.Minute

// cutAndSettle cuts a busy igloo's network now, so it can do no more harm
// while its action runs, and waits for the action to end.
func (s *Service) cutAndSettle(ctx context.Context, ig Igloo, reason string, by audit.Event) (Igloo, error) {
	cut := by
	cut.Details = map[string]any{"reason": reason, "quarantine": true}
	if err := s.cutNetwork(ctx, ig.ID.String(), cut); err != nil {
		// The quarantine cuts again once the igloo has settled, and records that.
		slog.WarnContext(ctx, "a busy igloo could not be cut off yet", "event", "igloo.early_cut_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	ctx, cancel := context.WithTimeout(ctx, quarantineWait)
	defer cancel()
	for ig.Status == "creating" || slices.Contains(transitional, ig.Status) {
		select {
		case <-ctx.Done():
			return Igloo{}, &Busy{Status: ig.Status}
		case <-time.After(haltWait):
		}
		var err error
		if ig, err = s.Get(ctx, ig.ID.String()); err != nil {
			return Igloo{}, err
		}
	}
	return ig, nil
}

// freezeJobs has the agent stop an igloo's jobs where they stand, so they can
// be examined (spec §15.2); the container's stop ends them.
func (s *Service) freezeJobs(ctx context.Context, ig Igloo) error {
	if runs, err := store.New(s.pool).IglooHasRuns(ctx, ig.ID); err != nil || !runs {
		return err
	}
	agent, err := s.AgentOf(ig)
	if err != nil {
		return err
	}
	return agent.FreezeJobs(ctx)
}

// wipeSecrets has the agent delete an igloo's secrets and its cached data
// credentials from tmpfs. It reports true once the agent has, whatever
// recording that then does.
func (s *Service) wipeSecrets(ctx context.Context, ig Igloo) (bool, error) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return false, err
	}
	if err := agent.ApplySecrets(ctx, agentapi.Secrets{Secrets: []agentapi.Secret{}}); err != nil {
		return false, err
	}
	// No sources drops the iglu-data helpers' cache and the connection files;
	// the reconciler sends them again after a release.
	if err := agent.ApplyData(ctx, agentapi.Data{Sources: []agentapi.DataSource{}}); err != nil {
		return false, fmt.Errorf("data credentials: %w", err)
	}
	if ig.WorkspaceKind != KindWindowsVM { // which has no editor of Iglu's
		s.editorUnderReview(ctx, ig, agent)
	}
	return true, store.New(s.pool).SetDeliveredSecrets(ctx, store.SetDeliveredSecretsParams{ID: ig.ID, Ids: []string{}})
}

// requarantine runs again the steps of a quarantine that failed and left the
// igloo open: the cut, the token revocation, the secrets wipe and the jobs'
// freeze. With stop
// it also stops a container left running, which a drain waits for.
func (s *Service) requarantine(ctx context.Context, ig Igloo, stop bool, by audit.Event) (Igloo, error) {
	q := QuarantineOf(ig)
	if q == nil {
		return ig, nil
	}
	var again, problems []string
	for _, p := range q.Problems {
		switch step, _, _ := strings.Cut(p, ": "); step {
		case "firewall", "agent token", "secrets", "jobs", "container state":
			again = append(again, step)
		default:
			problems = append(problems, p) // a save point or a stop: not retried
		}
	}
	if stop && ig.Vmid.Valid && ig.Node != "" {
		running, err := s.containerRuns(ctx, ig)
		if err != nil {
			return Igloo{}, err
		}
		if running {
			again = append(again, "stop")
		}
	}
	if len(again) == 0 {
		return ig, nil
	}
	problem := func(step string, err error) { problems = append(problems, step+": "+err.Error()) }
	if slices.Contains(again, "firewall") {
		cut := by
		cut.Details = map[string]any{"quarantine": true}
		if err := s.cutNetwork(ctx, ig.ID.String(), cut); err != nil {
			problem("firewall", err)
		}
	}
	if !q.TokenRevoked {
		if err := revokeAgentToken(ctx, store.New(s.pool), ig); err != nil {
			problem("agent token", err)
		} else {
			q.TokenRevoked = true
		}
	}
	if slices.Contains(again, "jobs") {
		if err := s.freezeJobs(ctx, ig); err != nil {
			problem("jobs", err)
		}
	}
	if !q.SecretsCleared {
		running, err := true, error(nil)
		if ig.Vmid.Valid && ig.Node != "" {
			running, err = s.containerRuns(ctx, ig)
		}
		switch {
		case err != nil:
			problem("container state", err)
		case !running:
			q.SecretsCleared = true // tmpfs is empty while the container is stopped
		default:
			if q.SecretsCleared, err = s.wipeSecrets(ctx, ig); err != nil {
				problem("secrets", err)
			}
		}
	}
	if slices.Contains(again, "stop") {
		if err := s.stopHeld(ctx, ig); err != nil {
			problem("stop", err)
		} else {
			name := forensicPrefix + s.Now().UTC().Format("20060102-150405") + "-stopped"
			if err := s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, "Forensic snapshot by Iglu (stopped): "+q.Reason)
			}); err != nil {
				problem("snapshot", err)
			} else {
				q.Snapshots = append(q.Snapshots, name)
			}
		}
	}
	q.Problems = problems
	raw, err := json.Marshal(q)
	if err != nil {
		return Igloo{}, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := store.New(tx).SetQuarantineJSON(ctx, store.SetQuarantineJSONParams{ID: ig.ID, QuarantineJson: raw}); err != nil {
			return err
		}
		given := by.Details
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.quarantine", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "retried": again, "secrets_cleared": q.SecretsCleared, "token_revoked": q.TokenRevoked, "problems": q.Problems}
		maps.Copy(by.Details, given)
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, err
	}
	ig.QuarantineJson = raw
	return ig, nil
}

// Release ends a quarantine (spec §15.2): the igloo stops if it still runs
// and becomes saved, or archived again, never running, with its network cut lifted for its next
// start. Its forensic snapshots and its legal hold stay. The agent token,
// revoked by the quarantine, is re-issued with a new control token by that
// start, as every start does, before anything else talks to the agent.
func (s *Service) Release(ctx context.Context, id, reason string, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.Status != "quarantined" {
		return Igloo{}, &Refusal{"not_quarantined", "This igloo is not quarantined."}
	}
	if ig.Vmid.Valid && ig.Node != "" {
		if err := s.stopIfRunning(ctx, ig); err != nil {
			return Igloo{}, err
		}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		qs := store.New(tx)
		n, err := qs.ReleaseIgloo(ctx, ig.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return &Refusal{"not_quarantined", "This igloo is not quarantined."}
		}
		if err := event(ctx, qs, ig.ID, "action.release", map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.release", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "reason": reason, "new_token": "at the next start"}
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, err
	}
	return s.Get(ctx, id)
}

// stopHeld stops an igloo under review, which gives its GPUs back by that.
func (s *Service) stopHeld(ctx context.Context, ig Igloo) error {
	if err := s.shutDown(ctx, ig); err != nil {
		return err
	}
	return store.New(s.pool).ReleaseGPUs(ctx, ig.ID)
}

// stopIfRunning shuts the container down when Proxmox says it runs.
func (s *Service) stopIfRunning(ctx context.Context, ig Igloo) error {
	running, err := s.containerRuns(ctx, ig)
	if err != nil || !running {
		return err
	}
	return s.shutDown(ctx, ig)
}

// containerRuns asks Proxmox whether the igloo's container runs, for an
// igloo whose status does not say (one in error).
func (s *Service) containerRuns(ctx context.Context, ig Igloo) (bool, error) {
	guests, err := s.pve.Resources(ctx, "vm")
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(guests, func(g proxmox.Resource) bool {
		return g.VMID == int(ig.Vmid.Int32) && g.Status == "running"
	}), nil
}

// kept refuses, under the igloo's row lock, what would remove its disk or its
// save points while they are to be kept: on legal hold, or cut off from the
// network, which is a quarantine's first step where its hold is the last.
func kept(ctx context.Context, q *store.Queries, ig Igloo) error {
	ig, err := q.IglooByID(ctx, ig.ID)
	switch {
	case err != nil:
		return err
	case ig.LegalHold:
		return &Refusal{"kept", "This igloo is on legal hold, so its disk and save points are kept as they are."}
	case ig.NetworkCutAt.Valid:
		return &Refusal{"kept", "IT has cut this igloo off from the network, so its disk and save points are kept as they are."}
	}
	return nil
}

// keptJobs refuses to do away with an igloo's jobs, and their runs with them,
// while a legal hold on any igloo of their owner keeps them.
func keptJobs(ctx context.Context, q *store.Queries, ig Igloo) error {
	held, err := q.JobsOnHold(ctx, ig.ID)
	if err == nil && held {
		err = &Refusal{"kept", "Another igloo of the same owner is on legal hold, so this one is kept for its jobs and their history."}
	}
	return err
}

// Destroy deletes a quarantined igloo once its legal hold is removed (spec
// §15.2). It is Delete from quarantined.
func (s *Service) Destroy(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "destroy", from: []string{"quarantined"}, to: "deleting", detail: "Destroying",
		still: func(ctx context.Context, q *store.Queries, ig Igloo) error {
			if now, err := q.IglooByID(ctx, ig.ID); err != nil {
				return err
			} else if now.LegalHold {
				return &Refusal{"kept", "Remove the legal hold first. That needs a second admin's approval."}
			}
			return keptJobs(ctx, q, ig)
		},
		work: s.deleteWork,
	})
}

// SetLegalHold sets or removes an igloo's legal hold (spec §12.8), which
// keeps it and its save points from deletion and pruning. It reports
// whether anything changed. An igloo already being deleted cannot be kept.
func (s *Service) SetLegalHold(ctx context.Context, id string, on bool, reason string, by audit.Event) (bool, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	changed := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if status, err := q.LockIglooStatus(ctx, ig.ID); err != nil {
			return err
		} else if on && status == "deleting" {
			return &Busy{Status: status}
		}
		n, err := q.SetLegalHold(ctx, store.SetLegalHoldParams{ID: ig.ID, LegalHold: on})
		if err != nil || n == 0 {
			return err
		}
		changed = true
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.legal_hold", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "on": on, "reason": reason}
		return s.audit.Record(ctx, tx, by)
	})
	return changed, err
}

// ExcludeFromQuota stops a quarantined igloo counting toward its owner's
// igloo limit, or makes it count again (spec §15.2).
func (s *Service) ExcludeFromQuota(ctx context.Context, id string, excluded bool, by audit.Event) error {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	q := QuarantineOf(ig)
	if ig.Status != "quarantined" || q == nil {
		return &Refusal{"not_quarantined", "This igloo is not quarantined."}
	}
	q.QuotaExcluded = excluded
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := store.New(tx).SetQuarantineJSON(ctx, store.SetQuarantineJSONParams{ID: ig.ID, QuarantineJson: raw}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.quota_exclusion", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "excluded": excluded}
		return s.audit.Record(ctx, tx, by)
	})
}

// QuarantinedIgloos lists the quarantined igloos, newest first.
func (s *Service) QuarantinedIgloos(ctx context.Context) ([]store.QuarantinedRow, error) {
	return store.New(s.pool).Quarantined(ctx)
}

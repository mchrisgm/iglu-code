package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// keptAutosaves is how many rolling autosaves an igloo keeps (spec §12.8).
const keptAutosaves = 3

// Park saves and stops a running igloo because a rule says so, not a
// person (spec §12.8: a lifetime-expiry or suspension stop, and later idle,
// budget and blocked-template stops). It stops as for stop, takes the
// autosave auto-<timestamp> of the stopped disk, keeps the newest three
// autosaves, and is saved. why names the rule for the audit record.
func (s *Service) Park(ctx context.Context, id, why string) (Igloo, error) {
	return s.ParkAs(ctx, id, why, audit.Event{})
}

// ParkAs is Park asked by someone, such as a group owner stopping an idle
// team igloo (spec §5.8); by is recorded with the action.
func (s *Service) ParkAs(ctx context.Context, id, why string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, s.parking(why))
}

func (s *Service) parking(why string) *action {
	name := autoPrefix + s.Now().UTC().Format("20060102-150405")
	return &action{
		name: "park", from: []string{"running"}, to: "saving", detail: "Saving and stopping", done: "saved",
		already: []string{"saving", "saved"},
		details: map[string]any{"reason": why, "save_point": name},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			programs := s.savePrograms(ctx, ig, name, "Saved by Iglu: "+why)
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
			if err := s.saveStopped(ctx, ig, name, "Saved by Iglu: "+why, programs); err != nil {
				return intact("stopped", fmt.Errorf("the autosave was not taken: %w", err))
			}
			return intact("stopped", s.pruneAutosaves(ctx, ig))
		},
	}
}

// Autosave takes the live autosave auto-<UTC time> of a running igloo,
// after the agent flushes its disks, keeps the newest three and goes back to
// running (spec §12.8, saving.autosave_interval_hours). Iglu asks, not a
// person.
func (s *Service) Autosave(ctx context.Context, id string) (Igloo, error) {
	name := autoPrefix + s.Now().UTC().Format("20060102-150405")
	return s.act(ctx, id, audit.Event{}, &action{
		name: "autosave", from: []string{"running"}, to: "saving", detail: "Autosaving",
		details: map[string]any{"save_point": name},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			s.flush(ctx, ig)
			if err := s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, "Autosaved by Iglu")
			}); err != nil {
				return intact("running", fmt.Errorf("the autosave was not taken: %w", err))
			}
			return intact("running", s.pruneAutosaves(ctx, ig))
		},
	})
}

// autosaveDue says whether an igloo that has been running since since is
// due an autosave: every save, stop or start moves since, so the interval
// counts from the last of them.
func autosaveDue(settings []byte, since, now time.Time) (bool, error) {
	var s struct {
		Hours int `json:"saving.autosave_interval_hours"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		return false, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return s.Hours > 0 && !now.Before(since.Add(time.Duration(s.Hours)*time.Hour)), nil
}

// pruneAutosaves deletes the oldest autosaves beyond keptAutosaves, each
// audited (spec §12.8: pruning is never silent). An igloo on legal hold or
// cut off from the network keeps them all, also when that is newer than ig.
func (s *Service) pruneAutosaves(ctx context.Context, ig Igloo) error {
	if now, err := store.New(s.pool).IglooByID(ctx, ig.ID); err != nil || now.LegalHold || now.NetworkCutAt.Valid {
		return err
	}
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return err
	}
	var autos []string
	for _, p := range points {
		if p.Kind == "auto" {
			autos = append(autos, p.Name)
		}
	}
	for _, name := range autos[:max(len(autos)-keptAutosaves, 0)] {
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, int(ig.Vmid.Int32), name) }); err != nil {
			return fmt.Errorf("autosave %s could not be pruned: %w", name, err)
		}
		if err := s.audit.Write(ctx, audit.Event{
			Action: "igloo.save_point.prune", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"owner": ig.OwnerID.String(), "save_point": name},
		}); err != nil {
			return err
		}
	}
	return nil
}

// lifetimeEnd is when an igloo reaches its maximum lifetime
// (igloos.max_lifetime_days from its creation); false when it has none.
func lifetimeEnd(settings []byte, created time.Time) (time.Time, bool, error) {
	var s struct {
		Days int `json:"igloos.max_lifetime_days"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		return time.Time{}, false, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return created.AddDate(0, 0, s.Days), s.Days > 0, nil
}

// over reports whether an igloo has reached its maximum lifetime, after which
// it does not start again.
func (s *Service) over(ig Igloo) (bool, error) {
	end, limited, err := lifetimeEnd(ig.SettingsJson, ig.CreatedAt.Time)
	return limited && !s.Now().Before(end), err
}

// idleEnd is when a running igloo is stopped for being idle (spec §12.5,
// igloos.idle_stop_minutes): that long after its last use, which a start counts
// as. minutes is 0 when it is never stopped for that.
func idleEnd(settings []byte, lastActive time.Time) (end time.Time, minutes int, err error) {
	var s struct {
		Minutes int `json:"igloos.idle_stop_minutes"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		return time.Time{}, 0, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return lastActive.Add(time.Duration(s.Minutes) * time.Minute), s.Minutes, nil
}

// days reads a global whole-number setting (days, or the GB of
// igloos.migrate_max_gb), or its default.
func (s *Service) days(key string) int {
	if s.Settings != nil {
		var n int
		if err := s.Settings.Decode(key, &n); err == nil {
			return n
		} else {
			slog.Error("a setting could not be read; using its default", "event", "settings.read_failed", "key", key, "error", err.Error())
		}
	}
	def, _ := registry.Lookup(key)
	n, _ := def.Default.(int)
	return n
}

// graceEnd is when igloos on a template version blocked at blocked must
// stop (igloos.blocked_template_grace_days, spec §12.7).
func (s *Service) graceEnd(blocked time.Time) time.Time {
	return blocked.AddDate(0, 0, s.days("igloos.blocked_template_grace_days"))
}

// startable refuses to start an igloo that a rule keeps stopped: its owner
// is suspended, it has reached its maximum lifetime, or its template
// version is blocked and the grace period is over.
func (s *Service) startable(ctx context.Context, ig Igloo) error {
	if err := s.frozen(ctx, ig.OwnerID, ig.TemplateID); err != nil {
		return err
	}
	status, err := store.New(s.pool).UserStatus(ctx, ig.OwnerID)
	if err != nil {
		return err
	}
	if status != "active" {
		return &Refusal{"owner_suspended", "The igloo's owner is suspended, so it stays stopped."}
	}
	over, err := s.over(ig)
	if err != nil {
		return err
	}
	if over {
		where := "save points"
		if ig.Status == "archived" {
			where = "archive"
		}
		return &Refusal{"expired", "This igloo has reached its maximum lifetime, so it cannot start again. Its files are kept in its " + where + "."}
	}
	blocked, err := store.New(s.pool).TemplateBlockedAt(ctx, store.TemplateBlockedAtParams{TemplateID: ig.TemplateID, Version: ig.TemplateVersion})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if blocked.Valid && !s.Now().Before(s.graceEnd(blocked.Time)) {
		return &Refusal{"template_blocked", "This igloo's template version " + ig.TemplateVersion + " is blocked, so it cannot start until it moves to a newer version."}
	}
	return nil
}

// frozen refuses while a freeze covers the owner's igloo from template.
func (s *Service) frozen(ctx context.Context, owner pgtype.UUID, template string) error {
	if s.Frozen == nil {
		return nil
	}
	msg, err := s.Frozen(ctx, owner, template)
	if err != nil || msg == "" {
		return err
	}
	return &Refusal{"frozen", "Iglu is frozen: " + msg}
}

// withinBudget refuses a new start billed to a group whose budget is used
// up, where a hard stop holds for the owner (spec §14.4).
func (s *Service) withinBudget(ctx context.Context, owner, group pgtype.UUID) error {
	if s.Budget == nil {
		return nil
	}
	msg, err := s.Budget(ctx, owner, group)
	if err != nil || msg == "" {
		return err
	}
	return &Refusal{"budget_used_up", msg}
}

// budgetStops says why a running igloo stops because of its team's budget,
// or "": only with usage.budget_stop_running on (spec §14.4).
func (s *Service) budgetStops(ctx context.Context, t store.ReconcileTargetsRow) (string, error) {
	stops := false
	if s.Budget == nil || s.Settings == nil || t.Practice {
		return "", nil
	}
	if err := s.Settings.Decode("usage.budget_stop_running", &stops); err != nil || !stops {
		return "", err
	}
	return s.Budget(ctx, t.OwnerID, t.BillingGroupID)
}

// IdleStopAt is when a running igloo is stopped for being idle; false when
// it is not running or is never stopped for that.
func IdleStopAt(ig Igloo) (time.Time, bool) {
	end, minutes, err := idleEnd(ig.SettingsJson, ig.LastActiveAt.Time)
	return end, err == nil && minutes > 0 && ig.Status == "running"
}

// keptAwake says whether an igloo skips its idle stop: a hosted site keeps
// it awake (spec §24.5), a job runs in it (§23.3), or a guest is in it (§12.19).
func (s *Service) keptAwake(ctx context.Context, id pgtype.UUID) (bool, error) {
	q := store.New(s.pool)
	site := s.KeptAwake
	if site == nil {
		site = func(ctx context.Context, id pgtype.UUID) (bool, error) {
			return q.IglooKeptAwake(ctx, store.IglooKeptAwakeParams{IglooID: id})
		}
	}
	if kept, err := site(ctx, id); err != nil || kept {
		return kept, err
	}
	if runs, err := q.IglooHasRuns(ctx, id); err != nil || runs {
		return runs, err
	}
	return q.IglooHasGuests(ctx, store.IglooHasGuestsParams{IglooID: id, Now: pgtype.Timestamptz{Time: s.Now(), Valid: true}})
}

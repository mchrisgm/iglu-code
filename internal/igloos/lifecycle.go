package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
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
	name := autoPrefix + s.Now().UTC().Format("20060102-150405")
	return s.act(ctx, id, audit.Event{}, &action{
		name: "park", from: []string{"running"}, to: "saving", detail: "Saving and stopping", done: "saved",
		already: []string{"saving", "saved"},
		details: map[string]any{"reason": why, "save_point": name},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
			if err := s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, "Saved by Iglu: "+why)
			}); err != nil {
				return fmt.Errorf("the autosave was not taken: %w", err)
			}
			return s.pruneAutosaves(ctx, ig)
		},
	})
}

// pruneAutosaves deletes the oldest autosaves beyond keptAutosaves, each
// audited (spec §12.8: pruning is never silent). An igloo on legal hold
// keeps them all.
func (s *Service) pruneAutosaves(ctx context.Context, ig Igloo) error {
	if ig.LegalHold {
		return nil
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

// startable refuses to start an igloo that a rule keeps stopped: its owner
// is suspended, or it has reached its maximum lifetime.
func (s *Service) startable(ctx context.Context, ig Igloo) error {
	status, err := store.New(s.pool).UserStatus(ctx, ig.OwnerID)
	if err != nil {
		return err
	}
	if status != "active" {
		return &Refusal{"owner_suspended", "The igloo's owner is suspended, so it stays stopped."}
	}
	end, limited, err := lifetimeEnd(ig.SettingsJson, ig.CreatedAt.Time)
	if err != nil {
		return err
	}
	if limited && !s.Now().Before(end) {
		return &Refusal{"expired", "This igloo has reached its maximum lifetime, so it cannot start again. Its files are kept in its save points."}
	}
	return nil
}

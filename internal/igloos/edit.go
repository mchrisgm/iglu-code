package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// editable are the statuses an igloo's settings may be edited in (spec §5.4:
// a saved or running igloo, and a stopped one as well).
var editable = []string{"running", "stopped", "saved"}

// EditSettings stores an igloo's new settings, already checked against its
// owner's entitlements, with an audit record of what changed (spec §5.4,
// §12.6). It returns the changed keys that wait for a restart: those whose
// registry entry says so, on a running igloo. A stopped igloo takes them all
// at its next start, and the reconciler pushes the rest to a running one.
func (s *Service) EditSettings(ctx context.Context, id string, by audit.Event, settings map[string]json.RawMessage) (Igloo, []string, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, nil, err
	}
	if !slices.Contains(editable, ig.Status) {
		return Igloo{}, nil, &Busy{Status: ig.Status}
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &stored); err != nil {
		return Igloo{}, nil, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	changes, restart := map[string]any{}, []string{}
	for _, d := range registry.All() {
		before, after := stored[d.Key], settings[d.Key]
		if after == nil || same(before, after) {
			continue
		}
		changes[d.Key] = map[string]json.RawMessage{"before": before, "after": after}
		if ig.Status == "running" && d.Restart == registry.RestartIgloo {
			restart = append(restart, d.Key)
		}
	}
	if len(changes) == 0 {
		return ig, restart, nil
	}
	var was, now sizes
	_ = json.Unmarshal(ig.SettingsJson, &was) // checked above as an object
	if raw, ok := settings["igloos.disk_gb"]; ok && json.Unmarshal(raw, &now.DiskGB) == nil && now.DiskGB < was.DiskGB {
		return Igloo{}, nil, &Refusal{Code: "disk_shrink",
			Message: fmt.Sprintf("A disk can grow but not shrink. Keep it at %d GB or more.", was.DiskGB)}
	}
	maps.Copy(stored, settings)
	raw, err := json.Marshal(stored)
	if err != nil {
		return Igloo{}, nil, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		edited, err := q.EditIglooSettings(ctx, store.EditIglooSettingsParams{ID: ig.ID, SettingsJson: raw, Was: ig.SettingsJson})
		if errors.Is(err, pgx.ErrNoRows) {
			return &Busy{Status: "changing"} // moved or edited meanwhile
		}
		if err != nil {
			return err
		}
		ig = edited
		if err := event(ctx, q, ig.ID, "settings.edited", map[string]any{"by": by.Actor.UserID, "keys": slices.Sorted(maps.Keys(changes))}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.settings", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "status": ig.Status, "changes": changes}
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil {
		return Igloo{}, nil, err
	}
	return ig, restart, nil
}

// same says whether two JSON values are equal, whatever their spacing.
func same(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

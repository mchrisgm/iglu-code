package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"time"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Value is the global value of one setting, as the Settings screens show it.
type Value struct {
	Key   string
	Value json.RawMessage // the value in force: the stored one, or the default
	// Changed says the value in force is not the built-in default.
	Changed   bool
	UpdatedBy string     // the person's name; empty for a first-start value
	UpdatedAt *time.Time // nil when nothing is stored
	// DiffersFromSeed says the environment still names a first-start value and
	// the value in force is no longer it (spec §5.7).
	DiffersFromSeed bool
	// Ceiling is the setting's global ceiling; nil when it has none.
	Ceiling json.RawMessage
}

// Values lists the settings of a category in registry order, or every setting
// when category is empty. It reads the database, so it shows a change made
// through another server instance at once.
func (s *Service) Values(ctx context.Context, category string) ([]Value, error) {
	rows, err := s.queries.ListSettingValues(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: values: %w", err)
	}
	stored := make(map[string]store.ListSettingValuesRow, len(rows))
	for _, row := range rows {
		stored[row.Key] = row
	}
	ceilings, err := s.Ceilings(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Value
	for _, def := range registry.All() {
		if category != "" && def.Category != category || !def.Global() {
			continue
		}
		fallback, err := json.Marshal(def.Default)
		if err != nil {
			return nil, fmt.Errorf("settings: default of %q: %w", def.Key, err)
		}
		v := Value{Key: def.Key, Value: fallback, Ceiling: ceilings[def.Key]}
		// As in Load: a stored value that is no longer valid is not in force.
		if row, ok := stored[def.Key]; ok && def.Validate(row.ValueJson) == nil {
			at := row.UpdatedAt.Time
			v.Value, v.UpdatedBy, v.UpdatedAt = row.ValueJson, row.UpdatedBy, &at
			v.Changed = !sameJSON(row.ValueJson, fallback)
		}
		if seed, ok := s.seeds[def.Key]; ok {
			v.DiffersFromSeed = !sameJSON(v.Value, seed)
		}
		out = append(out, v)
	}
	return out, nil
}

// sameJSON compares two valid JSON texts by value, not by spelling.
func sameJSON(a, b json.RawMessage) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// Ceilings returns the global ceilings by key (spec §5.3 step 5). Like
// Values it reads the database; a stored ceiling that is no longer valid,
// or for a setting that no longer has one, is left out.
func (s *Service) Ceilings(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.queries.ListCeilings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: ceilings: %w", err)
	}
	out := make(map[string]json.RawMessage, len(rows))
	for _, row := range rows {
		if def, ok := registry.Lookup(row.Key); ok && def.HasCeiling() && def.Validate(row.ValueJson) == nil {
			out[row.Key] = row.ValueJson
		} else {
			slog.WarnContext(ctx, "stored ceiling ignored", "event", "settings.ceiling_ignored", "key", row.Key)
		}
	}
	return out, nil
}

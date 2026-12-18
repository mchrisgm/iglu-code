package settings

import (
	"context"
	"encoding/json"
	"fmt"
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
		v := Value{Key: def.Key, Value: fallback}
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

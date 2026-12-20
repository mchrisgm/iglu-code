package entitlements

import (
	"encoding/json"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

// Direction says which way a field's value moved for one person, by the
// field's own ceiling rule (spec §5.3 step 4): "lost" when the new value is
// the less permissive of the two, "gained" when the old one is, "changed"
// when the rule cannot rank them (a preference, rules, or values that cap
// each other), and "" when the value did not move.
func Direction(def registry.Definition, before, after json.RawMessage) string {
	a, errA := decode(before)
	b, errB := decode(after)
	if errA != nil || errB != nil {
		if string(before) == string(after) {
			return ""
		}
		return "changed"
	}
	if same(a, b) {
		return ""
	}
	if def.Merge == registry.MergePreference || def.Merge == registry.MergeRules || def.Merge == "" {
		return "changed"
	}
	switch c := capWith(def, a, b, false); {
	case same(c, b):
		return "lost"
	case same(c, a):
		return "gained"
	}
	return "changed"
}

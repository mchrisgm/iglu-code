package entitlements

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

// Violation is one igloo setting that cannot be had as asked.
type Violation struct {
	Field string
	// Code is unknown (no such igloo setting), invalid (not a value the
	// field takes) or not_entitled (beyond the person's entitlement).
	Code    string
	Message string
	// Allowed is the person's entitlement for the field, when there is one.
	Allowed json.RawMessage
}

const dialogDefaults = "defaults.dialog"

// ValidateSettings checks an igloo's settings against a person's
// entitlements (spec §5.4): settings may be stricter, never wider. It
// returns every igloo setting normalised (a setting left out starts from the
// policy's dialog default held within the entitlement, or the entitlement
// itself, or for one to opt in to its own default) and the violations, each clamped in the result. It is pure, so the
// dry run, creation and the reconcile loop all judge alike.
func ValidateSettings(defs []registry.Definition, ents map[string]Field, settings map[string]json.RawMessage) (map[string]json.RawMessage, []Violation, error) {
	var violations []Violation
	refuse := func(key, code, message string, allowed json.RawMessage) {
		violations = append(violations, Violation{Field: key, Code: code, Message: message, Allowed: allowed})
	}
	byKey := map[string]registry.Definition{}
	for _, d := range defs {
		if slices.Contains(d.Scopes, registry.ScopeIgloo) {
			byKey[d.Key] = d
		}
	}
	for key := range settings {
		if _, ok := byKey[key]; !ok {
			refuse(key, "unknown", "There is no such igloo setting.", nil)
		}
	}
	suggested, _ := decode(ents[dialogDefaults].Value) // absent or an object Compute wrote
	dialog, _ := suggested.(map[string]any)
	out := map[string]json.RawMessage{}
	for key, def := range byKey {
		entRaw := ents[key].Value
		if entRaw == nil {
			raw, err := json.Marshal(def.Default)
			if err != nil {
				return nil, nil, fmt.Errorf("entitlements: default of %s: %w", key, err)
			}
			entRaw = raw
		}
		ent, err := decode(entRaw)
		if err != nil {
			return nil, nil, fmt.Errorf("entitlements: %s: %w", key, err)
		}
		raw, chosen := settings[key]
		var v any
		switch {
		case chosen && def.Validate(raw) != nil:
			refuse(key, "invalid", sentence(def.Validate(raw).Error()), entRaw)
			v = ent
		case chosen:
			asked, _ := decode(raw) // valid JSON: Validate passed
			v = within(def, asked, ent)
			if !same(v, asked) {
				refuse(key, "not_entitled", "This is beyond what you may choose.", entRaw)
			}
		case def.PickFromGlobs:
			v = []any{}
		default:
			if v = ent; def.OptIn {
				v = def.Default
			}
			if d, ok := dialog[key]; ok {
				v = within(def, d, ent)
			}
		}
		if out[key], err = json.Marshal(v); err != nil {
			return nil, nil, err
		}
	}
	// The rules between fields hold for the igloo's own values too: a person who
	// may use both, but turns downloads off here, gets no way round that.
	get := func(key string) any {
		v, _ := decode(out[key]) // marshalled above
		return v
	}
	for _, r := range crossRules {
		if _, ok := byKey[r.field]; !ok || r.needs(get) || same(get(r.field), r.off) {
			continue
		}
		if _, chosen := settings[r.field]; chosen {
			refuse(r.field, "not_entitled", r.why, nil)
		}
		raw, err := json.Marshal(r.off)
		if err != nil {
			return nil, nil, err
		}
		out[r.field] = raw
	}
	slices.SortFunc(violations, func(a, b Violation) int { return cmp.Compare(a.Field, b.Field) })
	return out, violations, nil
}

// within holds v to the entitlement ent: the cap a restriction would apply,
// plus, for an object keyed by name, only the names the entitlement has.
func within(def registry.Definition, v, ent any) any {
	if def.PickFromGlobs {
		var patterns []string
		for _, p := range list(ent) {
			if s, ok := p.(string); ok {
				patterns = append(patterns, s)
			}
		}
		kept := []any{}
		for _, e := range list(v) {
			if s, ok := e.(string); ok && globMatch(patterns, s) {
				kept = append(kept, e)
			}
		}
		return kept
	}
	if def.Merge == registry.MergeRules {
		// shortcut: a data access rule is kept only when the entitlement holds
		// the same rule; matching narrower rules needs data sources (spec §8.3, P1).
		return intersect(registry.Definition{}, v, ent)
	}
	if m, ok := v.(map[string]any); ok && def.Values != nil {
		e, _ := ent.(map[string]any)
		kept := map[string]any{}
		for k, part := range m {
			if _, ok := e[k]; ok {
				kept[k] = part
			}
		}
		v = kept
	}
	return capWith(def, v, ent, false)
}

// sentence makes a reason a sentence: capital first, full stop last.
func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[n:]
	if !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

// globMatch reports whether name matches one of patterns. A malformed
// pattern matches nothing.
func globMatch(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, err := path.Match(p, name); ok && err == nil {
			return true
		}
	}
	return false
}

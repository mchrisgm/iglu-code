// Package entitlements works out what a person may do from the policies on
// their groups (spec §5.3): grants merged by each field's rule, then
// restrictions and global ceilings as caps, with every step kept for the
// explanation map.
package entitlements

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

// Source is one policy as it reaches a person: through a group, Depth levels
// above the group they are in (0 for the group itself).
type Source struct {
	Policy, PolicyID string
	Version          int
	Group, GroupID   string
	Depth            int
	Fields           map[string]json.RawMessage
}

// Input is everything the merge reads.
type Input struct {
	// Global holds the stored global values; a field without one uses its
	// registry default.
	Global map[string]json.RawMessage
	// Grants and Restricts are the person's grant and restrict policies.
	Grants, Restricts []Source
	// Override is the person's user override, if they have one in force.
	Override *Override
	// Temporary are the person's temporary grants in force, oldest first.
	Temporary []Temporary
	// Ceilings cap numbers and enums whatever a policy says (spec §5.3 step 5).
	Ceilings map[string]json.RawMessage
	// Flags hold features back from a release channel (spec §15.4).
	Flags []Flag
}

// Override sets fields for one person (spec §5.1). It comes after every
// policy, restrictions included, so it can loosen one for them; only the
// global ceilings cap it (D-102).
type Override struct {
	Fields map[string]json.RawMessage
	Reason string
}

// Temporary is one temporary grant from an approved access request (spec
// §5.5). It comes after the override and merges with what the person has by
// the field's grant rule, so it only ever adds; only the global ceilings cap it.
type Temporary struct {
	Field  string
	Value  json.RawMessage
	Reason string // the request's justification
}

// Layer names where a step's value came from.
type Layer string

// The layers of spec §5.7, "How a value is resolved".
const (
	LayerDefault  Layer = "default"
	LayerGlobal   Layer = "global"
	LayerGrant    Layer = "grant"
	LayerRestrict Layer = "restrict"
	LayerOverride Layer = "override"
	// LayerTemporary is a temporary grant (spec §5.5).
	LayerTemporary Layer = "temporary_grant"
	LayerCeiling   Layer = "ceiling"
	// LayerRule is a cross-field rule (spec §5.3 step 6).
	LayerRule Layer = "rule"
)

// Step is one layer's say on a field. Changed is true when it moved the
// value; Value is what that layer offered, not the result.
type Step struct {
	Layer            Layer
	Policy, PolicyID string
	Version          int
	Group, GroupID   string
	Value            json.RawMessage
	Changed          bool
	// Reason says in words why a cross-field rule changed the value, or why
	// the person has their override.
	Reason string
}

// Field is one entitlement: its value and how it was reached.
type Field struct {
	Value json.RawMessage
	Steps []Step
}

// From is the step that decided the value: the last one that changed it.
func (f Field) From() Step {
	for i := len(f.Steps) - 1; i >= 0; i-- {
		if f.Steps[i].Changed {
			return f.Steps[i]
		}
	}
	return f.Steps[0]
}

// Compute merges in for every definition with policy scope (spec §5.3 steps
// 2 to 5). Grants replace the global value; among themselves they merge
// by the field's rule, and a preference comes from the nearest group.
func Compute(defs []registry.Definition, in Input) (map[string]Field, error) {
	grants := ordered(in.Grants)
	restricts := ordered(in.Restricts)
	out := map[string]Field{}
	for _, def := range defs {
		if !slices.Contains(def.Scopes, registry.ScopePolicy) {
			continue
		}
		f, err := field(def, in, grants, restricts)
		if err != nil {
			return nil, fmt.Errorf("entitlements: %s: %w", def.Key, err)
		}
		out[def.Key] = f
	}
	if err := holdBack(out, in.Flags); err != nil {
		return nil, err
	}
	return out, crossField(out)
}

// ordered sorts sources nearest group first, so a preference is the first
// one that sets it, and the same input always gives the same steps.
func ordered(sources []Source) []Source {
	out := slices.Clone(sources)
	slices.SortStableFunc(out, func(a, b Source) int {
		return cmp.Or(cmp.Compare(a.Depth, b.Depth), cmp.Compare(a.Group, b.Group), cmp.Compare(a.Policy, b.Policy))
	})
	return out
}

func field(def registry.Definition, in Input, grants, restricts []Source) (Field, error) {
	var f Field
	var v any
	raw, err := json.Marshal(def.Default)
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return f, err
	}
	f.Steps = append(f.Steps, Step{Layer: LayerDefault, Value: raw, Changed: true})
	if g, ok := in.Global[def.Key]; ok {
		next, err := decode(g)
		if err != nil {
			return f, err
		}
		v = f.step(Step{Layer: LayerGlobal, Value: g}, v, next)
	}
	base := v
	var merged any
	for i, s := range grants {
		value, ok := s.Fields[def.Key]
		if !ok {
			continue
		}
		next, err := decode(value)
		if err != nil {
			return f, err
		}
		if merged == nil {
			merged = next
		} else {
			merged = grant(def, merged, next)
		}
		after := fill(def, merged, base)
		v = f.step(sourceStep(LayerGrant, grants[i], value), v, after)
	}
	for _, s := range restricts {
		value, ok := s.Fields[def.Key]
		if !ok {
			continue
		}
		next, err := decode(value)
		if err != nil {
			return f, err
		}
		v = f.step(sourceStep(LayerRestrict, s, value), v, capWith(def, v, next, false))
	}
	if value, ok := in.Override.field(def.Key); ok {
		next, err := decode(value)
		if err != nil {
			return f, err
		}
		v = f.step(Step{Layer: LayerOverride, Value: value, Reason: in.Override.Reason}, v, fill(def, next, v))
	}
	for _, t := range in.Temporary {
		if t.Field != def.Key {
			continue
		}
		next, err := decode(t.Value)
		if err != nil {
			return f, err
		}
		v = f.step(Step{Layer: LayerTemporary, Value: t.Value, Reason: t.Reason}, v, grant(def, v, next))
	}
	if c, ok := in.Ceilings[def.Key]; ok {
		next, err := decode(c)
		if err != nil {
			return f, err
		}
		v = f.step(Step{Layer: LayerCeiling, Value: c}, v, capWith(def, v, next, true))
	}
	f.Value, err = json.Marshal(v)
	return f, err
}

// field is the override's value for key, if it sets one.
func (o *Override) field(key string) (json.RawMessage, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.Fields[key]
	return v, ok
}

// step records s, marking it changed when after differs from before.
func (f *Field) step(s Step, before, after any) any {
	s.Changed = !same(before, after)
	f.Steps = append(f.Steps, s)
	return after
}

func sourceStep(layer Layer, s Source, value json.RawMessage) Step {
	return Step{Layer: layer, Policy: s.Policy, PolicyID: s.PolicyID, Version: s.Version, Group: s.Group, GroupID: s.GroupID, Value: value}
}

func decode(raw json.RawMessage) (any, error) {
	var v any
	err := json.Unmarshal(raw, &v)
	return v, err
}

func same(a, b any) bool {
	x, _ := json.Marshal(a) // values decoded from JSON always marshal
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// fill gives an object with fixed parts the parts no grant set, from base.
func fill(def registry.Definition, merged, base any) any {
	m, ok := merged.(map[string]any)
	b, isMap := base.(map[string]any)
	if !ok || !isMap || len(def.Fields) == 0 {
		return merged
	}
	out := make(map[string]any, len(m))
	for k, v := range b {
		out[k] = v
	}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// grant merges two grant values by the field's rule (spec §5.3 step 2).
func grant(def registry.Definition, a, b any) any {
	switch def.Merge {
	case registry.MergeOr:
		return truthy(a) || truthy(b)
	case registry.MergeAnd:
		return truthy(a) && truthy(b)
	case registry.MergeMax:
		return pick(def, a, b, true)
	case registry.MergeMin:
		return pick(def, a, b, false)
	case registry.MergeUnion:
		return union(def, a, b)
	case registry.MergeIntersect:
		return intersect(def, a, b)
	case registry.MergeMostPermissive:
		return rank(def, a, b, true)
	case registry.MergeLeastPermissive:
		return rank(def, a, b, false)
	case registry.MergeStrictest:
		return strictest(def, a, b)
	case registry.MergeFieldwise:
		return parts(def, a, b, true, grant)
	case registry.MergeRules:
		return union(registry.Definition{}, a, b)
	}
	return a // a preference: the nearest group's, which came first
}

// capWith applies c to v as a ceiling (spec §5.3 step 4): booleans AND,
// numbers min, lists intersect, enums the less permissive. A requirement
// stays the strictest. With numeric set only numbers and enums are capped,
// as global ceilings do (step 5).
func capWith(def registry.Definition, v, c any, numeric bool) any {
	switch def.Type {
	case registry.TypeInt, registry.TypeNumber, registry.TypeEnum, registry.TypeObject:
	default:
		if numeric {
			return v
		}
	}
	switch def.Merge {
	case registry.MergeOr, registry.MergeAnd:
		return truthy(v) && truthy(c)
	case registry.MergeMax, registry.MergeMin:
		return pick(def, v, c, false)
	case registry.MergeUnion, registry.MergeIntersect:
		return intersect(def, v, c)
	case registry.MergeMostPermissive, registry.MergeLeastPermissive:
		return rank(def, v, c, false)
	case registry.MergeStrictest:
		return strictest(def, v, c)
	case registry.MergeFieldwise:
		return parts(def, v, c, false, func(d registry.Definition, x, y any) any { return capWith(d, x, y, numeric) })
	case registry.MergeRules:
		// Rules stay a list here: datasources.Options applies the restrict
		// entries to the rules whose sources they match (spec §8.3, D-170).
		return union(registry.Definition{}, v, c)
	}
	return v // a preference is never capped
}

func truthy(v any) bool { b, _ := v.(bool); return b }

// number reads a number, with 0 as no limit where the field says so.
func number(def registry.Definition, v any) float64 {
	n, _ := v.(float64)
	if n == 0 && def.ZeroIsUnlimited {
		return math.Inf(1)
	}
	return n
}

func pick(def registry.Definition, a, b any, larger bool) any {
	if (number(def, b) > number(def, a)) == larger && number(def, b) != number(def, a) {
		return b
	}
	return a
}

// rank compares enum values by their place in Allowed.
func rank(def registry.Definition, a, b any, higher bool) any {
	x, y := slices.Index(def.Allowed, str(a)), slices.Index(def.Allowed, str(b))
	if (y > x) == higher && x != y {
		return b
	}
	return a
}

func str(v any) string { s, _ := v.(string); return s }

// strictest keeps a requirement's stricter value: true for a boolean, the
// larger number, everything either list names, and the later place in Allowed
// for an enum.
func strictest(def registry.Definition, a, b any) any {
	switch def.Type {
	case registry.TypeBool:
		return truthy(a) || truthy(b)
	case registry.TypeInt, registry.TypeNumber:
		return pick(def, a, b, true)
	case registry.TypeList:
		return union(def, a, b)
	}
	return rank(def, a, b, true)
}

func list(v any) []any { l, _ := v.([]any); return l }

func union(def registry.Definition, a, b any) any {
	x, y := list(a), list(b)
	if def.EmptyMeansAll && (len(x) == 0 || len(y) == 0) {
		return []any{}
	}
	out := slices.Clone(x)
	for _, e := range y {
		if !slices.ContainsFunc(out, func(o any) bool { return same(o, e) }) {
			out = append(out, e)
		}
	}
	if out == nil {
		out = []any{}
	}
	return out
}

func intersect(def registry.Definition, a, b any) any {
	x, y := list(a), list(b)
	if def.EmptyMeansAll {
		if len(x) == 0 {
			return slices.Clone(y)
		}
		if len(y) == 0 {
			return slices.Clone(x)
		}
		return overlap(x, y)
	}
	out := []any{}
	for _, e := range x {
		if slices.ContainsFunc(y, func(o any) bool { return same(o, e) }) {
			out = append(out, e)
		}
	}
	return out
}

// matchesNothing is what is left of two lists that share nothing when an empty
// list would mean everything: no repository and no file type is called this.
const matchesNothing = "/"

// overlap is what two lists of names or globs both allow, never empty. Of two
// entries where one lies within the other the narrower stays; two globs that
// only partly overlap leave nothing, since no one glob says what they share.
func overlap(x, y []any) []any {
	out := []any{}
	keep := func(from, within []any) {
		for _, e := range from {
			inside := func(o any) bool { return same(o, e) || covers(o, e) }
			if slices.ContainsFunc(within, inside) && !slices.ContainsFunc(out, func(o any) bool { return same(o, e) }) {
				out = append(out, e)
			}
		}
	}
	keep(x, y)
	keep(y, x)
	if len(out) == 0 {
		return []any{matchesNothing}
	}
	return out
}

// covers says whether everything narrow matches is matched by wide too. When
// both are globs it says so only where * is all that wide has and narrow has
// no [ ], so reading narrow as a name proves it.
func covers(wide, narrow any) bool {
	w, _ := wide.(string)
	n, _ := narrow.(string)
	if strings.ContainsAny(n, `*?[\`) && (strings.ContainsAny(w, `?[\`) || strings.ContainsAny(n, `[\`)) {
		return false
	}
	ok, err := path.Match(strings.ToLower(w), strings.ToLower(n))
	return ok && err == nil
}

// parts merges two objects part by part. b's parts are applied to a's; a
// part only a has stays as it is, and a part only b has is added when add
// is set (a grant) but not by a cap, which must never open anything. The
// exceptions are a part where 0 or missing means no limit, which a cap sets or
// it would not cap at all, and a requirement, which opens nothing.
func parts(def registry.Definition, a, b any, add bool, merge func(registry.Definition, any, any) any) any {
	x, _ := a.(map[string]any)
	y, _ := b.(map[string]any)
	out := make(map[string]any, len(x)+len(y))
	for k, v := range x {
		out[k] = v
	}
	for k, v := range y {
		part, ok := partDef(def, k)
		old, had := out[k]
		switch {
		case !ok:
			continue // a part the registry does not know
		case had:
			out[k] = merge(part, old, v)
		case add || part.ZeroIsUnlimited || part.Merge == registry.MergeStrictest:
			out[k] = v
		}
	}
	return out
}

func partDef(def registry.Definition, key string) (registry.Definition, bool) {
	if def.Values != nil {
		return *def.Values, true
	}
	i := slices.IndexFunc(def.Fields, func(p registry.Definition) bool { return p.Key == key })
	if i < 0 {
		return registry.Definition{}, false
	}
	return def.Fields[i], true
}

// PolicyVersion names one version of a policy.
type PolicyVersion struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
}

// Policies lists the policies, at the versions read, that had a say on any
// field: what shaped the entitlements (spec §13.2). Sorted by name.
func Policies(fields map[string]Field) []PolicyVersion {
	seen := map[string]PolicyVersion{}
	for _, f := range fields {
		for _, s := range f.Steps {
			if s.PolicyID != "" {
				seen[s.PolicyID] = PolicyVersion{ID: s.PolicyID, Name: s.Policy, Version: s.Version}
			}
		}
	}
	out := make([]PolicyVersion, 0, len(seen))
	for _, p := range seen {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b PolicyVersion) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID))
	})
	return out
}

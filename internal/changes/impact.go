package changes

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// namesShown is how many names each part of an impact lists; the counts
// stay whole.
const namesShown = 20

// Sources is how a snapshot reads what a change can move. A nil func leaves
// its part out.
type Sources struct {
	// Entitlements is a person's entitlements (entitlements.Service.For).
	Entitlements func(ctx context.Context, userID string) (map[string]entitlements.Field, error)
	// Group is a group's effective settings (entitlements.Service.ForGroup).
	Group func(ctx context.Context, groupID string) (map[string]entitlements.Field, error)
	// Permissions names what a person may do (roles.Service.Effective).
	Permissions func(ctx context.Context, userID string) ([]string, error)
}

// Snapshot is what a change could move, read at one moment: everyone's
// entitlements and permissions, each group's effective settings, and the
// igloos with their settings.
type Snapshot struct {
	people      []named
	entitled    map[string]map[string]json.RawMessage
	permissions map[string][]string
	groups      []named
	groupValues map[string]map[string]json.RawMessage
	igloos      []igloo
	byKey       map[string]map[string]entitlements.Field // the people's full fields, for igloo checks
}

type named struct{ id, name string }

type igloo struct {
	id, name, owner, ownerName, status, kind string
	settings                                 map[string]json.RawMessage
}

// Snapshot reads the present state, or the state inside the caller's
// transaction (store.WithTx), which is how a change's effect is seen before
// it is kept.
//
// shortcut: it works everyone out one person at a time, which is fine for
// hundreds of people; past a few thousand, read the global values and the
// policies once and compute in memory.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	snap := Snapshot{entitled: map[string]map[string]json.RawMessage{}, permissions: map[string][]string{},
		groupValues: map[string]map[string]json.RawMessage{}, byKey: map[string]map[string]entitlements.Field{}}
	q := store.New(s.db)
	people, err := q.ImpactPeople(ctx)
	if err != nil {
		return snap, fmt.Errorf("changes: impact: people: %w", err)
	}
	for _, p := range people {
		id := p.ID.String()
		snap.people = append(snap.people, named{id, p.DisplayName})
		if s.Sources.Entitlements != nil {
			fields, err := s.Sources.Entitlements(ctx, id)
			if err != nil {
				return snap, fmt.Errorf("changes: impact: entitlements: %w", err)
			}
			snap.byKey[id], snap.entitled[id] = fields, values(fields)
		}
		if s.Sources.Permissions != nil {
			if snap.permissions[id], err = s.Sources.Permissions(ctx, id); err != nil {
				return snap, fmt.Errorf("changes: impact: permissions: %w", err)
			}
		}
	}
	if s.Sources.Group != nil {
		groups, err := q.ImpactGroups(ctx)
		if err != nil {
			return snap, fmt.Errorf("changes: impact: groups: %w", err)
		}
		for _, g := range groups {
			id := g.ID.String()
			snap.groups = append(snap.groups, named{id, g.Name})
			fields, err := s.Sources.Group(ctx, id)
			if err != nil {
				return snap, fmt.Errorf("changes: impact: group: %w", err)
			}
			snap.groupValues[id] = values(fields)
		}
	}
	igloos, err := q.ImpactIgloos(ctx)
	if err != nil {
		return snap, fmt.Errorf("changes: impact: igloos: %w", err)
	}
	for _, i := range igloos {
		ig := igloo{id: i.ID.String(), name: i.Name, owner: i.OwnerID.String(), ownerName: i.OwnerName, status: i.Status, kind: i.WorkspaceKind}
		if err := json.Unmarshal(i.SettingsJson, &ig.settings); err != nil {
			return snap, fmt.Errorf("changes: impact: igloo %s settings: %w", ig.id, err)
		}
		snap.igloos = append(snap.igloos, ig)
	}
	return snap, nil
}

func values(fields map[string]entitlements.Field) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(fields))
	for k, f := range fields {
		out[k] = f.Value
	}
	return out
}

// Impact is what a change does (spec §13.1): who and what it reaches, the
// features it adds or removes, and the running igloos it tightens.
type Impact struct {
	People      Names         `json:"people"`
	Groups      Names         `json:"groups"`
	Igloos      Names         `json:"igloos"`
	Fields      []FieldImpact `json:"fields"`
	Permissions []PermImpact  `json:"permissions"`
	// TightenedNow are running igloos the reconcile loop brings within the
	// new limits at once; TightenedOnRestart those whose tightened settings
	// take effect when the igloo restarts.
	TightenedNow       Names `json:"tightened_now"`
	TightenedOnRestart Names `json:"tightened_on_restart"`
}

// Names counts what an impact reaches and names the first of them.
type Names struct {
	Count int      `json:"count"`
	Names []string `json:"names"`
}

// FieldImpact counts the people for whom one entitlement moves each way.
type FieldImpact struct {
	Key     string `json:"key"`
	Gained  int    `json:"gained"`
	Lost    int    `json:"lost"`
	Changed int    `json:"changed"`
}

// PermImpact counts the people who gain or lose one permission.
type PermImpact struct {
	Permission string `json:"permission"`
	Gained     int    `json:"gained"`
	Lost       int    `json:"lost"`
}

// Compare works out what moved between two snapshots.
func Compare(before, after Snapshot) Impact {
	out := Impact{Fields: []FieldImpact{}, Permissions: []PermImpact{}}
	fields := map[string]*FieldImpact{}
	perms := map[string]*PermImpact{}
	moved := map[string]bool{}
	var people []string
	for _, p := range after.people {
		hit := false
		was, now := before.entitled[p.id], after.entitled[p.id]
		for key := range now {
			def, ok := registry.Lookup(key)
			if !ok {
				continue
			}
			dir := entitlements.Direction(def, was[key], now[key])
			if dir == "" {
				continue
			}
			hit = true
			f := fields[key]
			if f == nil {
				f = &FieldImpact{Key: key}
				fields[key] = f
			}
			switch dir {
			case "gained":
				f.Gained++
			case "lost":
				f.Lost++
			default:
				f.Changed++
			}
		}
		had, has := before.permissions[p.id], after.permissions[p.id]
		for _, perm := range has {
			if !slices.Contains(had, perm) {
				hit = true
				entry(perms, perm).Gained++
			}
		}
		for _, perm := range had {
			if !slices.Contains(has, perm) {
				hit = true
				entry(perms, perm).Lost++
			}
		}
		if hit {
			moved[p.id] = true
			people = append(people, p.name)
		}
	}
	out.People = list(people)

	var groups []string
	for _, g := range after.groups {
		was, now := before.groupValues[g.id], after.groupValues[g.id]
		for key, v := range now {
			if string(was[key]) != string(v) {
				groups = append(groups, g.name)
				break
			}
		}
	}
	out.Groups = list(groups)

	var reached, now, onRestart []string
	for _, ig := range after.igloos {
		if !moved[ig.owner] {
			continue
		}
		label := ig.name + " (" + ig.ownerName + ")"
		reached = append(reached, label)
		if ig.status != "running" {
			continue
		}
		newly := tightened(entitlements.ForKind(before.byKey[ig.owner], ig.kind), entitlements.ForKind(after.byKey[ig.owner], ig.kind), ig.settings)
		switch {
		case len(newly) == 0:
		case slices.ContainsFunc(newly, func(k string) bool { d, _ := registry.Lookup(k); return d.Restart == registry.RestartIgloo }):
			onRestart = append(onRestart, label)
		default:
			now = append(now, label)
		}
	}
	out.Igloos, out.TightenedNow, out.TightenedOnRestart = list(reached), list(now), list(onRestart)

	for _, key := range slices.Sorted(maps.Keys(fields)) {
		out.Fields = append(out.Fields, *fields[key])
	}
	for _, perm := range slices.Sorted(maps.Keys(perms)) {
		out.Permissions = append(out.Permissions, *perms[perm])
	}
	return out
}

func entry(m map[string]*PermImpact, perm string) *PermImpact {
	if m[perm] == nil {
		m[perm] = &PermImpact{Permission: perm}
	}
	return m[perm]
}

// tightened names the igloo settings that the new entitlements refuse and
// the old ones allowed: what the reconcile loop will clamp.
func tightened(was, now map[string]entitlements.Field, settings map[string]json.RawMessage) []string {
	if now == nil {
		return nil
	}
	_, before, err := entitlements.ValidateSettings(registry.All(), was, settings)
	if err != nil {
		return nil
	}
	_, after, err := entitlements.ValidateSettings(registry.All(), now, settings)
	if err != nil {
		return nil
	}
	refused := map[string]bool{}
	for _, v := range before {
		refused[v.Field] = true
	}
	var out []string
	for _, v := range after {
		if !refused[v.Field] {
			out = append(out, v.Field)
		}
	}
	sort.Strings(out)
	return out
}

func list(names []string) Names {
	shown := names[:min(len(names), namesShown)]
	return Names{Count: len(names), Names: append([]string{}, shown...)}
}

package home

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// PolicyName is the policy that holds what the owner may do (§46).
const PolicyName = "Home"

// Switch is a feature as it is now.
type Switch struct {
	Feature
	On bool
	// Needs is what is missing before the feature works, or empty.
	Needs string
}

// Switches returns the features as they are now.
func (s *Service) Switches(ctx context.Context) ([]Switch, error) {
	c, off, err := s.features(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Switch, len(Features))
	for i, f := range Features {
		out[i] = Switch{Feature: f, On: !slices.Contains(off, f.ID)}
		if f.needs != nil {
			out[i].Needs = f.needs(c)
		}
	}
	return out, nil
}

// features reads the catalogues and the features that are off.
func (s *Service) features(ctx context.Context) (catalogues, []string, error) {
	q := store.New(s.db)
	now, err := q.Installation(ctx)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && now.Kind != "home" {
		return catalogues{}, nil, ErrNotHome
	}
	if err != nil {
		return catalogues{}, nil, fmt.Errorf("home: %w", err)
	}
	c, err := q.HomeCatalogues(ctx)
	if err != nil {
		return catalogues{}, nil, fmt.Errorf("home: catalogues: %w", err)
	}
	return catalogues(c), now.FeaturesOff, nil
}

// SetFeatures switches the features in off off and all others on.
func (s *Service) SetFeatures(ctx context.Context, off []string) error {
	if err := CheckFeatures(off); err != nil {
		return err
	}
	n, err := store.New(s.db).SetFeaturesOff(ctx, append([]string{}, off...))
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}
	if n == 0 {
		return ErrNotHome
	}
	_, err = s.SyncPolicy(ctx)
	return err
}

// SyncPolicy makes the "Home" policy what the features and the catalogues say
// (§46.2), and reports whether it changed. It belongs in a transaction, so that
// it does not write what a change at the same moment has just replaced.
func (s *Service) SyncPolicy(ctx context.Context) (bool, error) {
	if err := store.New(s.db).LockInstallation(ctx); err != nil {
		return false, fmt.Errorf("home: %w", err)
	}
	c, off, err := s.features(ctx)
	if err != nil {
		return false, err
	}
	draft := policies.Draft{Name: PolicyName, Kind: policies.Grant, Fields: map[string]json.RawMessage{},
		Description: "What you may do at home. Iglu writes this policy from Home settings."}
	for key, value := range homeFields(c, off) {
		if draft.Fields[key], err = json.Marshal(value); err != nil {
			return false, fmt.Errorf("home: %s: %w", key, err)
		}
	}
	all, err := s.policies.List(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(all, func(p policies.Policy) bool { return p.Name == PolicyName && !p.Builtin })
	if i >= 0 {
		if same(all[i].Fields, draft.Fields) {
			return false, nil
		}
		_, err := s.policies.Change(ctx, all[i].ID, all[i].Version, draft)
		return err == nil, err
	}
	p, err := s.policies.Create(ctx, draft)
	if err != nil {
		return false, err
	}
	everyone, err := store.New(s.db).GetBuiltinGroupID(ctx, groups.Everyone)
	if err != nil {
		return false, fmt.Errorf("home: %w", err)
	}
	return true, s.policies.Attach(ctx, everyone.String(), p.ID)
}

// same compares fields by what they mean: the database writes JSON its own way.
func same(a, b map[string]json.RawMessage) bool {
	if len(a) != len(b) {
		return false
	}
	for key, raw := range a {
		var x, y any
		if json.Unmarshal(raw, &x) != nil || json.Unmarshal(b[key], &y) != nil || !reflect.DeepEqual(x, y) {
			return false
		}
	}
	return true
}

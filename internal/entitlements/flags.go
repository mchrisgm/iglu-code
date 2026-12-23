package entitlements

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ChannelField is the policy field that says which release channel a person
// is on: "stable" or "preview" (spec §15.4).
const ChannelField = "upgrades.release_channel"

// Channels says on which release channels a feature is on.
type Channels struct {
	Stable  bool `json:"stable"`
	Preview bool `json:"preview"`
}

// Flag is a feature flag: a policy field that has the value Off for people on a
// channel where the flag is off, whatever their policies give. A new feature
// starts with Channels{Preview: true}, and a later release turns it on for all.
type Flag struct {
	Field string
	Off   any
	Channels
	// UpdatedBy and UpdatedAt say who set it last; empty as the release has it.
	UpdatedBy string
	UpdatedAt *time.Time
}

// flags are the features that can be held back.
var flags = []Flag{
	{Field: "jobs.jobs", Off: "off", Channels: Channels{true, true}},
	{Field: "sharing.share_view", Off: false, Channels: Channels{true, true}},
	{Field: "collab.collaboration", Off: "off", Channels: Channels{true, true}},
	{Field: "sync.local_ide", Off: "off", Channels: Channels{true, true}},
	{Field: "ai.mcp", Off: "off", Channels: Channels{true, true}},
	{Field: "source.pr_environments", Off: false, Channels: Channels{true, true}},
	{Field: "source.repo_config", Off: "off", Channels: Channels{true, true}},
}

// Flags lists the feature flags as they are set.
func (s *Service) Flags(ctx context.Context) ([]Flag, error) {
	rows, err := s.queries.FeatureFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("entitlements: feature flags: %w", err)
	}
	out := slices.Clone(flags)
	for _, r := range rows {
		// A row whose feature has no flag any more is left alone.
		if i := slices.IndexFunc(out, func(f Flag) bool { return f.Field == r.Key }); i >= 0 {
			if err := json.Unmarshal(r.ChannelStatesJson, &out[i].Channels); err != nil {
				return nil, fmt.Errorf("entitlements: feature flag %s: %w", r.Key, err)
			}
			out[i].UpdatedBy, out[i].UpdatedAt = r.UpdatedBy, &r.UpdatedAt.Time
		}
	}
	return out, nil
}

// SetFlag turns a feature on or off by channel. ok is false when it has no flag.
func (s *Service) SetFlag(ctx context.Context, field string, to Channels, by pgtype.UUID) (before Channels, ok bool, err error) {
	all, err := s.Flags(ctx)
	if err != nil {
		return before, false, err
	}
	i := slices.IndexFunc(all, func(f Flag) bool { return f.Field == field })
	if i < 0 {
		return before, false, nil
	}
	raw, err := json.Marshal(to)
	if err != nil {
		return before, false, err
	}
	return all[i].Channels, true, s.queries.SetFeatureFlag(ctx, store.SetFeatureFlagParams{Key: field, ChannelStatesJson: raw, UpdatedBy: by})
}

// holdBack applies the flags to out after every policy, and before the rules
// between fields. A flag whose field is absent (a test with a few definitions)
// is skipped.
func holdBack(out map[string]Field, flags []Flag) error {
	channel, _ := decode(out[ChannelField].Value) // a value Compute marshalled
	for _, fl := range flags {
		f, ok := out[fl.Field]
		if on := fl.Stable && channel != "preview" || fl.Preview && channel == "preview"; !ok || on {
			continue
		}
		off, err := json.Marshal(fl.Off)
		if err != nil {
			return err
		}
		if string(f.Value) == string(off) {
			continue
		}
		f.Steps = append(f.Steps, Step{Layer: LayerRule, Value: off, Changed: true, Reason: fmt.Sprintf("not on for the %s release channel", channel)})
		f.Value = off
		out[fl.Field] = f
	}
	return nil
}

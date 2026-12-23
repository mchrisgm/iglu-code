package api

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

// ListFeatureFlags lists what can be held back from a release channel (spec §15.4).
func (s *Server) ListFeatureFlags(ctx context.Context, _ ListFeatureFlagsRequestObject) (ListFeatureFlagsResponseObject, error) {
	flags, err := s.entitlements.Flags(ctx)
	if err != nil {
		return nil, err
	}
	out := ListFeatureFlags200JSONResponse{}
	for _, f := range flags {
		out = append(out, featureFlag(f))
	}
	return out, nil
}

func featureFlag(f entitlements.Flag) FeatureFlag {
	def, _ := registry.Lookup(f.Field) // a test looks each up
	return FeatureFlag{Field: f.Field, Label: def.Label, Help: def.Help, Stable: f.Stable, Preview: f.Preview, UpdatedBy: f.UpdatedBy, UpdatedAt: f.UpdatedAt}
}

// SetFeatureFlag turns a feature on or off by release channel.
func (s *Server) SetFeatureFlag(ctx context.Context, request SetFeatureFlagRequestObject) (SetFeatureFlagResponseObject, error) {
	session, _ := currentSession(ctx)
	var by pgtype.UUID
	if err := by.Scan(session.UserID); err != nil {
		return nil, err
	}
	to := entitlements.Channels{Stable: request.Body.Stable, Preview: request.Body.Preview}
	before, ok, err := s.entitlements.SetFlag(ctx, request.Field, to, by)
	if err != nil {
		return nil, err
	}
	if !ok {
		return SetFeatureFlag404JSONResponse{Error: "not_found", Message: "There is no feature flag for that setting."}, nil
	}
	s.record(ctx, audit.Event{Action: "feature_flag.update", TargetType: "feature_flag", TargetID: request.Field, Outcome: audit.Success,
		Details: map[string]any{"before": before, "after": to}})
	flags, err := s.entitlements.Flags(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(flags, func(f entitlements.Flag) bool { return f.Field == request.Field })
	return SetFeatureFlag200JSONResponse(featureFlag(flags[i])), nil
}

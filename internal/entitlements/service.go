package entitlements

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Service works out a person's entitlements from what the database holds.
type Service struct {
	queries  *store.Queries
	settings *settings.Service
}

// NewService returns a Service that reads policies through pool and global
// values and ceilings through settings.
func NewService(pool *pgxpool.Pool, s *settings.Service) *Service {
	return &Service{queries: store.New(pool), settings: s}
}

// For returns a person's entitlements by field key (spec §5.3).
// shortcut: computed on every call; the per-person cache with invalidation is row 11g5.
func (s *Service) For(ctx context.Context, userID string) (map[string]Field, error) {
	var person pgtype.UUID
	if err := person.Scan(userID); err != nil {
		return nil, fmt.Errorf("entitlements: user id: %w", err)
	}
	rows, err := s.queries.PolicySourcesOf(ctx, person)
	if err != nil {
		return nil, fmt.Errorf("entitlements: policies: %w", err)
	}
	var in Input
	for _, row := range rows {
		src := Source{Policy: row.Policy, PolicyID: row.PolicyID.String(), Version: int(row.Version), Group: row.GroupName, GroupID: row.GroupID.String(), Depth: int(row.Depth)}
		if src.Fields, err = valid(row.Fields); err != nil {
			return nil, fmt.Errorf("entitlements: policy %s: %w", src.PolicyID, err)
		}
		if row.Kind == "restrict" {
			in.Restricts = append(in.Restricts, src)
		} else {
			in.Grants = append(in.Grants, src)
		}
	}
	values, err := s.settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	in.Global = map[string]json.RawMessage{}
	for _, v := range values {
		if v.UpdatedAt != nil { // stored; otherwise the registry default applies
			in.Global[v.Key] = v.Value
		}
	}
	if in.Ceilings, err = s.settings.Ceilings(ctx); err != nil {
		return nil, err
	}
	return Compute(registry.All(), in)
}

// valid keeps the fields of a stored policy that still pass their field's
// check: a field that left the registry, or whose rules tightened since the
// policy was saved, is left out rather than stopping everyone's entitlements.
func valid(raw []byte) (map[string]json.RawMessage, error) {
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(stored))
	for key, v := range stored {
		if def, ok := registry.Lookup(key); ok && def.Validate(v) == nil {
			out[key] = v
		}
	}
	return out, nil
}

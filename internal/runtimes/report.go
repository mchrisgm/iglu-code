package runtimes

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reach is whose igloos a report covers: everyone, or the owners in some
// cost centres or groups, as a role's scope says.
type Reach struct {
	Everywhere  bool
	CostCentres []string
	Groups      []string
}

// Report is Admin → Runtimes → Report (spec §12.22), for the igloos a role
// reaches: versions installed by group, and igloos on deprecated or blocked
// versions. Upcoming end-of-life dates come from the catalogue itself.
type Report struct {
	ByGroup []store.RuntimeUseByGroupRow
	AtRisk  []store.RuntimeIgloosAtRiskRow
}

// Report builds the report for reach.
func (s *Service) Report(ctx context.Context, reach Reach) (Report, error) {
	groups := make([]pgtype.UUID, 0, len(reach.Groups))
	for _, g := range reach.Groups {
		var id pgtype.UUID
		if err := id.Scan(g); err != nil {
			return Report{}, fmt.Errorf("runtimes: report: group %q: %w", g, err)
		}
		groups = append(groups, id)
	}
	costCentres := reach.CostCentres
	if costCentres == nil {
		costCentres = []string{}
	}
	q := store.New(s.pool)
	by, err := q.RuntimeUseByGroup(ctx, store.RuntimeUseByGroupParams{Everywhere: reach.Everywhere, CostCentres: costCentres, Groups: groups})
	if err != nil {
		return Report{}, fmt.Errorf("runtimes: report by group: %w", err)
	}
	risk, err := q.RuntimeIgloosAtRisk(ctx, store.RuntimeIgloosAtRiskParams{Everywhere: reach.Everywhere, CostCentres: costCentres, Groups: groups})
	if err != nil {
		return Report{}, fmt.Errorf("runtimes: report at risk: %w", err)
	}
	return Report{ByGroup: by, AtRisk: risk}, nil
}

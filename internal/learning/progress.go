package learning

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Progress keeps where each person is in each tutorial (spec §29.3).
type Progress struct{ pool *store.DB }

// NewProgress keeps progress in pool.
func NewProgress(pool *pgxpool.Pool) *Progress { return &Progress{pool: store.Route(pool)} }

// Of is a person's progress by tutorial id.
func (p *Progress) Of(ctx context.Context, userID string) (map[string]store.TutorialProgress, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("learning: progress: %w", err)
	}
	rows, err := store.New(p.pool).TutorialProgressOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("learning: progress: %w", err)
	}
	out := make(map[string]store.TutorialProgress, len(rows))
	for _, r := range rows {
		out[r.TutorialID] = r
	}
	return out, nil
}

// Save records a person's progress.
func (p *Progress) Save(ctx context.Context, params store.SaveTutorialProgressParams) (store.TutorialProgress, error) {
	row, err := store.New(p.pool).SaveTutorialProgress(ctx, params)
	if err != nil {
		return row, fmt.Errorf("learning: save progress: %w", err)
	}
	return row, nil
}

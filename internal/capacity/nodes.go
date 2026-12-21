package capacity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// OfflineAfter is how long a node may go unseen before it is offline (spec §15.3).
const OfflineAfter = 2 * time.Minute

// ErrNoNode is a node the sampler has not seen.
var ErrNoNode = errors.New("capacity: no such node")

// Nodes lists the cluster's nodes for Admin → Cluster (spec §15.3).
func (s *Service) Nodes(ctx context.Context, now time.Time) ([]store.ClusterNodesRow, error) {
	return store.New(s.pool).ClusterNodes(ctx, pgtype.Timestamptz{Time: now.Add(-OfflineAfter), Valid: true})
}

// SetLabels sets a node's labels and GPU count.
func (s *Service) SetLabels(ctx context.Context, node string, labels []string, gpus int) error {
	_, err := store.New(s.pool).SetClusterNodeLabels(ctx, store.SetClusterNodeLabelsParams{Node: node, Labels: labels, Gpus: int32(min(max(gpus, 0), 64))}) // #nosec G115 -- clamped to 0..64
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoNode
	}
	return err
}

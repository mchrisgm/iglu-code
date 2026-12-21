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

// Drain starts draining a node, its running igloos moving from at (spec
// §15.3), and returns when they will. A node not active or draining is
// ErrNoNode.
func (s *Service) Drain(ctx context.Context, node, reason string, at time.Time) (time.Time, error) {
	r, err := store.New(s.pool).DrainNode(ctx, store.DrainNodeParams{Node: node, Reason: reason, DrainAt: pgtype.Timestamptz{Time: at, Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, ErrNoNode
	}
	return r.DrainAt.Time, err
}

// Return puts a draining or maintenance node back in service. Any other is
// ErrNoNode.
func (s *Service) Return(ctx context.Context, node string) error {
	_, err := store.New(s.pool).ReturnNode(ctx, node)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoNode
	}
	return err
}

// Recover marks a failed node for recovery of its igloos (spec §15.3). A
// node Iglu has not seen is ErrNoNode.
func (s *Service) Recover(ctx context.Context, node, reason string) error {
	_, err := store.New(s.pool).RecoverNode(ctx, store.RecoverNodeParams{Node: node, Reason: reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoNode
	}
	return err
}

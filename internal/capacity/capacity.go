// Package capacity samples the cluster's size and what igloos have taken
// of it (spec §12.9), for admission control and the admin capacity page.
package capacity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	keep   = 90 * 24 * time.Hour // spec §12.9: kept 90 days
	minute = 7 * 24 * time.Hour  // then hourly
)

// Resources reads /cluster/resources of one kind, as proxmox.API does.
type Resources func(ctx context.Context, kind string) ([]proxmox.Resource, error)

// Service samples capacity and reads it back.
type Service struct{ pool *store.DB }

// New returns the service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

const gib = 1 << 30

// Sample reads each node and the igloo storage (named storage), records the
// nodes for admission, and writes one cluster sample with what igloos have
// committed. Minutes older than 7 days fold into hours; samples older than
// 90 days go.
func (s *Service) Sample(ctx context.Context, read Resources, storage string, now time.Time) error {
	nodes, err := read(ctx, "node")
	if err != nil {
		return fmt.Errorf("capacity: nodes: %w", err)
	}
	stores, err := read(ctx, "storage")
	if err != nil {
		return fmt.Errorf("capacity: storage: %w", err)
	}
	guests, err := read(ctx, "vm")
	if err != nil {
		return fmt.Errorf("capacity: guests: %w", err)
	}
	templates := map[string][]int32{}
	for _, g := range guests {
		if g.Template {
			templates[g.Node] = append(templates[g.Node], int32(g.VMID)) // #nosec G115 -- Proxmox ids are below 1e9
		}
	}
	type disk struct{ size, used int64 }
	disks := map[string]disk{}
	ids, shared := map[string][]string{}, map[string][]string{} // each node's storages, for placement (spec §15.3)
	for _, st := range stores {
		ids[st.Node] = append(ids[st.Node], st.Storage)
		if st.Shared {
			shared[st.Node] = append(shared[st.Node], st.Storage)
		}
		if st.Storage == storage {
			disks[st.Node] = disk{st.MaxDisk / gib, st.Disk / gib}
		}
	}
	at := pgtype.Timestamptz{Time: now, Valid: true}
	p := store.InsertCapacitySampleParams{At: at}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// Whoever creates or starts an igloo locks the nodes in this order too.
		// Taking them as Proxmox lists them could end in a deadlock.
		if _, err := q.LockCapacityNodes(ctx); err != nil {
			return err
		}
		for _, n := range nodes {
			online := n.Status == "online"
			d := disks[n.Node]
			if err := q.UpsertCapacityNode(ctx, store.UpsertCapacityNodeParams{Node: n.Node, Online: online,
				Cores: int32(n.MaxCPU), MemoryMb: n.MaxMem >> 20, StorageGb: d.size, StorageUsedGb: d.used, SampledAt: at,
				StorageIds: append([]string{}, ids[n.Node]...), SharedStorageIds: append([]string{}, shared[n.Node]...),
				TemplateVmids: append([]int32{}, templates[n.Node]...)}); err != nil {
				return err
			}
			if !online {
				continue
			}
			p.Cores += int32(n.MaxCPU)
			p.CoresUsed += float32(n.CPU * n.MaxCPU)
			p.MemoryMb += n.MaxMem >> 20
			p.MemoryUsedMb += n.Mem >> 20
			p.DiskGb += d.size
			p.DiskUsedGb += d.used
		}
		if err := q.DeleteCapacityNodesBefore(ctx, at); err != nil {
			return err
		}
		c, err := q.ClusterCommitment(ctx)
		if err != nil {
			return err
		}
		p.CoresCommitted, p.MemoryCommittedMb, p.DiskCommittedGb, p.RunningIgloos = c.Cores, c.MemoryMb, c.DiskGb, c.RunningIgloos
		if err := q.InsertCapacitySample(ctx, p); err != nil {
			return err
		}
		if err := q.FoldCapacitySamples(ctx, pgtype.Timestamptz{Time: now.Add(-minute), Valid: true}); err != nil {
			return err
		}
		return q.DeleteCapacitySamplesBefore(ctx, pgtype.Timestamptz{Time: now.Add(-keep), Valid: true})
	})
}

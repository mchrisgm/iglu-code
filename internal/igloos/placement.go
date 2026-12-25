package igloos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// unknownSize is why no igloo goes on a node whose cores and memory Proxmox
// leaves out.
const unknownSize = "size unknown: Iglu's Proxmox token may not audit nodes"

// spot is what placement must match besides size (spec §15.3): the labels
// the template needs, and where the disk is: the template a new igloo is
// cloned from, or the node holding a stopped igloo's disk.
type spot struct {
	labels   []string
	template int32
	current  string
	// vm: it is a virtual machine, which a node labelled noVMs cannot run.
	vm bool
	// near is the node of the igloo that a new one is copied from, where its
	// disk is made before any move.
	near string
	// drives: it has network drives attached, so only a node with
	// iglu-hostd can take it.
	drives bool
	// driver is the version of the GPU driver in its template.
	driver string
	// archive is the storage an archived igloo is restored from, which its
	// node must reach: holder, where the archive was made, or any node when
	// the storage is shared.
	archive, holder string
	// stays: it runs on current, and what it asks for more must be there.
	stays bool
}

// placement is the node an igloo goes to and why, for its events.
type placement struct {
	node string
	why  string
	gpus []gpuUnit
}

// nodeLoad is one node as placement weighs it.
type nodeLoad struct {
	store.CapacityNode
	cores, mine int
	memoryMB    int64
	// gpus are the cards the igloo would get there; noGPU is why it cannot.
	gpus  []gpuUnit
	noGPU string
	// hostd: the node has an iglu-hostd to mount drives with.
	hostd bool
	// open: encrypted storage is required, and this node's was not found so.
	open bool
}

// noVMs is the label of a node that cannot run virtual machines, such as one
// without hardware virtualisation. Proxmox does not say so itself unless Iglu
// may audit the node.
const noVMs = "no-vms"

// nodeLabel is a node label's form, as Admin → Cluster checks it.
var nodeLabel = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// offlineAfter matches capacity.OfflineAfter: a node unseen this long takes nothing.
const offlineAfter = 2 * time.Minute

// place picks a node for n (spec §15.3). Hard filters: the node is active and
// online, has the labels and free GPUs, the igloo storage, encrypted if that
// is required (spec §18), and room within the overcommit ratios. Then the lowest committed share after placing,
// then the fewest of the owner's igloos, then the node holding the disk (a
// new igloo's is the template's node, where it is cloned before any move).
// On local storage the node holding the disk is kept whenever it passes,
// because moving copies the disk (D-247). With no node passing, wait says why.
func place(nodes []nodeLoad, n need, storage string, cpu, mem float64, now time.Time) (p placement, wait string) {
	type fit struct {
		nodeLoad
		share float64
	}
	var fits []fit
	there := n.current // the node an existing igloo's disk is on; a copy's is new
	n.current = cmp.Or(n.current, n.near)
	for _, nd := range nodes {
		if n.current == "" && n.template != 0 && slices.Contains(nd.TemplateVmids, n.template) {
			n.current = nd.Node
		}
	}
	skipped := map[string][]string{} // reason -> nodes
	roomless := 0
	for _, nd := range nodes {
		reason := ""
		switch {
		case n.stays && nd.Node != there:
			continue
		case !nd.LastSeen.Valid || now.Sub(nd.LastSeen.Time) > offlineAfter || !nd.Online:
			reason = "offline"
		case nd.Cores == 0 || nd.MemoryMb == 0:
			reason = unknownSize
		case nd.State != "active":
			reason = nd.State
		case missing(nd.Labels, n.labels) != "":
			reason = "no " + missing(nd.Labels, n.labels) + " label"
		case n.vm && slices.Contains(nd.Labels, noVMs):
			reason = "takes no virtual machines"
		case nd.noGPU != "":
			reason = nd.noGPU
		case storage != "" && !slices.Contains(nd.StorageIds, storage):
			reason = "no " + storage + " storage"
		case nd.open && nd.Node != there:
			reason = "storage not found encrypted in the last 7 days"
		case n.archive != "" && !slices.Contains(nd.StorageIds, n.archive):
			reason = "no " + n.archive + " storage"
		case n.archive != "" && nd.Node != n.holder && !slices.Contains(nd.SharedStorageIds, n.archive):
			reason = "its archive is on " + n.holder
		case n.drives && !nd.hostd:
			reason = "no iglu-hostd to mount its drives"
		}
		if reason != "" {
			skipped[reason] = append(skipped[reason], nd.Node)
			continue
		}
		coreLimit, memLimit := float64(nd.Cores)*cpu, float64(nd.MemoryMb)*mem
		cores, memMB := float64(nd.cores+n.cores), float64(nd.memoryMB+int64(n.memoryMB))
		if cores > coreLimit || memMB > memLimit {
			roomless++
			skipped["full"] = append(skipped["full"], nd.Node)
			continue
		}
		fits = append(fits, fit{nd, max(cores/max(coreLimit, 1), memMB/max(memLimit, 1))})
	}
	if len(fits) == 0 {
		if roomless > 0 && n.stays {
			return p, fmt.Sprintf("Waiting for capacity: its server has no room for %d more cores and %d GB more memory.", n.cores, (n.memoryMB+1023)/1024)
		}
		if roomless > 0 {
			return p, fmt.Sprintf("Waiting for capacity: no node has room for %d cores and %d GB of memory.", n.cores, (n.memoryMB+1023)/1024)
		}
		return p, "Waiting for a node that can take it: " + summary(skipped) + "."
	}
	slices.SortFunc(fits, func(a, b fit) int {
		return cmp.Or(cmp.Compare(a.share, b.share), cmp.Compare(a.mine, b.mine),
			cmp.Compare(boolRank(a.Node != n.current), boolRank(b.Node != n.current)), strings.Compare(a.Node, b.Node))
	})
	best := fits[0]
	for _, f := range fits { // a local disk stays put
		if f.Node == n.current && !slices.Contains(f.SharedStorageIds, storage) {
			best = f
		}
	}
	p.node, p.gpus = best.Node, best.gpus
	p.why = fmt.Sprintf("%s: %.0f%% committed after placing it, %d of the owner's igloos there", best.Node, best.share*100, best.mine)
	if len(skipped) > 0 {
		p.why += "; skipped " + summary(skipped)
	}
	return p, ""
}

// missing is the first label in want that have lacks.
func missing(have, want []string) string {
	for _, l := range want {
		if !slices.Contains(have, l) {
			return l
		}
	}
	return ""
}

// summary says which nodes were skipped and why, in a stable order.
func summary(skipped map[string][]string) string {
	var parts []string
	for reason, nodes := range skipped {
		parts = append(parts, strings.Join(nodes, ", ")+" ("+reason+")")
	}
	slices.Sort(parts)
	if len(parts) == 0 {
		return "the cluster has no nodes"
	}
	return strings.Join(parts, "; ")
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// spotOf is where igloo id of this template version may go: the template's
// labels, whether it is a VM or has drives, and its number on Proxmox for a
// new igloo or current for an existing one. A template Iglu does not know places with no
// labels.
// shortcut: a brand-new igloo's data is attached after it is placed, so the
// drive filter reaches it from its first start or wait on; until then its
// drives fail with "no helper" on a node without iglu-hostd.
func spotOf(ctx context.Context, q *store.Queries, id pgtype.UUID, template, version, current string) (spot, error) {
	drives := false
	if id.Valid {
		var err error
		if drives, err = q.IglooHasDrives(ctx, id); err != nil {
			return spot{}, err
		}
	}
	t, err := q.TemplatePlacement(ctx, store.TemplatePlacementParams{ID: template, Version: version})
	if errors.Is(err, pgx.ErrNoRows) {
		return spot{current: current, drives: drives}, nil
	}
	sp := spot{labels: t.NodeLabels, vm: IsVM(t.Kind), current: current, drives: drives, driver: t.GpuDriver}
	if current == "" {
		sp.template = t.Vmid
	}
	return sp, err
}

// placed gives the igloo the GPUs placement chose, and records the node, and
// why, in its events (spec §15.3); for a new igloo it also becomes the node the
// provisioner puts its container on. A placement with no node, before the
// sampler has seen one, records none.
func (s *Service) placed(ctx context.Context, q *store.Queries, id pgtype.UUID, p placement, fresh bool) error {
	if err := s.allocate(ctx, q, id, p); err != nil {
		return err
	}
	if p.node == "" {
		return nil
	}
	if fresh {
		if err := q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: id, Node: p.node}); err != nil {
			return err
		}
	}
	return event(ctx, q, id, "placement", map[string]any{"node": p.node, "what": p.why})
}

// movingFirst moves a stopped igloo's container to the node placement chose,
// then does the work there (spec §15.3). On shared storage only the
// configuration moves; on local storage Proxmox copies the disk.
func (s *Service) movingFirst(node string, work func(context.Context, Igloo, string) error) func(context.Context, Igloo, string) error {
	return func(ctx context.Context, ig Igloo, was string) error {
		if err := s.move(ctx, &ig, node, false); err != nil {
			return err
		}
		return work(ctx, ig, was)
	}
}

// move migrates ig to node and records where it now is. It must have stopped,
// unless it is a VM that moves online, while its programs run. Its GPU stays
// behind: Proxmox does not move a VM that has one.
func (s *Service) move(ctx context.Context, ig *Igloo, node string, online bool) error {
	q := store.New(s.pool)
	if !online {
		have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
		if err != nil {
			return err
		}
		if err := s.setGPUs(ctx, ig.Node, int(ig.Vmid.Int32), pgtype.UUID{}, have); err != nil {
			return err
		}
	}
	err := s.telling(ctx, *ig, "Moving to "+node, func() (string, error) {
		return s.pve.Migrate(ctx, proxmox.MigrateRequest{Node: ig.Node, VMID: int(ig.Vmid.Int32), Target: node, Online: online})
	})
	if err != nil {
		return fmt.Errorf("the igloo did not move to %s: %w", node, err)
	}
	from := ig.Node
	ig.Node = node
	if err := q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: ig.ID, Node: node}); err != nil {
		return err
	}
	return event(ctx, q, ig.ID, "moved", map[string]any{"from": from, "node": node, "what": from + " to " + node})
}

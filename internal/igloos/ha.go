package igloos

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// haSteady are the statuses an igloo is added to Proxmox HA from; one in
// another status that is already a resource stays one.
var haSteady = []string{"running", "stopped", "saved"}

// ErrHARecovers refuses a manual recovery Proxmox HA does itself.
var ErrHARecovers = &Refusal{"ha_recovers", "Proxmox HA restarts this igloo on another node once it has fenced the failed one."}

// autoRecover tells whether igloos on the igloo storage are left to Proxmox
// HA: ha.auto_recover is on and the storage is shared, so another node can
// start the disk (spec §15.3, D-252).
func (s *Service) autoRecover(nodes []store.CapacityNode) bool {
	on := false
	if s.Settings != nil {
		_ = s.Settings.Decode("ha.auto_recover", &on)
	}
	storage, _, _ := s.placing()
	return on && storage != "" && slices.ContainsFunc(nodes, func(n store.CapacityNode) bool {
		return slices.Contains(n.SharedStorageIds, storage)
	})
}

// SyncHA keeps Iglu's Proxmox HA resources in step with ha.auto_recover,
// and follows igloos that Proxmox moved on its own (spec §15.3, D-252). It
// only adds and removes resources marked as Iglu's, never an admin's own,
// and never changes one's requested state: a start or stop of an HA guest
// goes through the HA manager already.
func (s *Service) SyncHA(ctx context.Context) error {
	q := store.New(s.pool)
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return err
	}
	on := s.autoRecover(nodes)
	igs, err := q.HAIgloos(ctx)
	if err != nil {
		return err
	}
	if err := s.followMoves(ctx, q, igs); err != nil {
		return err
	}
	have, err := s.pve.HAResources(ctx)
	var pe *proxmox.Error
	if !on && errors.As(err, &pe) && pe.Kind == proxmox.Denied {
		return nil // a token that cannot read HA resources never added any
	}
	if err != nil {
		return err
	}
	ours, taken := map[int]bool{}, map[int]bool{}
	for _, r := range have {
		taken[r.VMID()] = true
		ours[r.VMID()] = r.Comment == proxmox.HAComment
	}
	keep := map[int]bool{}
	for _, ig := range igs {
		vmid := int(ig.Vmid)
		if !on || ig.Gpu || ig.Status == "error" {
			continue
		}
		keep[vmid] = true
		if taken[vmid] || !slices.Contains(haSteady, ig.Status) {
			continue
		}
		state := "stopped"
		if ig.Status == "running" {
			state = "started"
		}
		if err := s.pve.AddHAResource(ctx, vmid, state); err != nil {
			return err
		}
		slog.Info("an igloo is now a Proxmox HA resource", "event", "cluster.ha_added", "igloo_id", ig.ID.String(), "vmid", vmid)
	}
	for vmid, mine := range ours {
		if mine && !keep[vmid] {
			if err := s.pve.DeleteHAResource(ctx, vmid); err != nil {
				return err
			}
			slog.Info("an igloo is no longer a Proxmox HA resource", "event", "cluster.ha_removed", "vmid", vmid)
		}
	}
	return nil
}

// followMoves records the node of each settled igloo, or one in error, whose
// container Proxmox now lists elsewhere, such as after an HA recovery or a move
// Iglu did not see the end of, and resettles a running one there. An igloo without network drives needs none of Iglu's
// start steps: its agent reconnects and the firewall moves with the container.
func (s *Service) followMoves(ctx context.Context, q *store.Queries, igs []store.HAIgloosRow) error {
	guests, err := s.pve.Resources(ctx, "vm")
	if err != nil {
		return err
	}
	at := map[int]string{}
	for _, g := range guests {
		at[g.VMID] = g.Node
	}
	for _, ig := range igs {
		node := at[int(ig.Vmid)]
		if node == "" || node == ig.Node || ig.Status != "error" && !slices.Contains(haSteady, ig.Status) {
			continue
		}
		var why string
		if ig.Status == "running" { // before the igloo counts as one of the node's own
			if why, err = s.unplaceable(ctx, q, ig.ID.String(), node); err != nil {
				return err
			}
		}
		n, err := q.FollowIglooNode(ctx, store.FollowIglooNodeParams{ID: ig.ID, Node: node, Was: ig.Node, Status: ig.Status})
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if err := event(ctx, q, ig.ID, "moved", map[string]any{"from": ig.Node, "node": node, "what": ig.Node + " to " + node + " by Proxmox"}); err != nil {
			return err
		}
		slog.Info("Proxmox moved an igloo", "event", "cluster.igloo_followed", "igloo_id", ig.ID.String(), "from", ig.Node, "node", node)
		if ig.Status == "running" {
			if err := s.resettle(ctx, q, ig.ID.String(), why); err != nil {
				return err
			}
		}
	}
	return nil
}

// unplaceable says why placement would not have put a running igloo on the
// node Proxmox chose (spec §15.3), and is empty when it would.
func (s *Service) unplaceable(ctx context.Context, q *store.Queries, id, node string) (string, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return "", err
	}
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return "", err
	}
	committed, err := q.NodeCommitments(ctx, ig.OwnerID)
	if err != nil {
		return "", err
	}
	n := needOf(ig.SettingsJson, false)
	if n.spot, err = spotOf(ctx, q, ig.ID, ig.TemplateID, ig.TemplateVersion, ig.Node); err != nil {
		return "", err
	}
	loads, err := s.loadsOf(ctx, q, nodes, committed)
	if err == nil {
		err = s.withGPUs(ctx, q, loads, n, ig.ID)
	}
	if err != nil {
		return "", err
	}
	chosen := slices.DeleteFunc(loads, func(l nodeLoad) bool { return l.Node != node })
	storage, cpu, mem := s.placing()
	_, why := place(chosen, n, storage, cpu, mem, s.Now())
	why = strings.TrimPrefix(strings.TrimPrefix(why, "Waiting for capacity: "), "Waiting for a node that can take it: ")
	return why, nil
}

// resettle starts an igloo that Proxmox moved again when it has network
// drives, because its new node has not mounted them, and tells the admins
// when the node cannot, or when placement would not have chosen it (why).
func (s *Service) resettle(ctx context.Context, q *store.Queries, id, why string) error {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	drives, err := q.IglooHasDrives(ctx, ig.ID)
	if err != nil {
		return err
	}
	if drives {
		if err := s.reachDrives(ctx, ig, ig.Node); err != nil {
			why = strings.TrimSpace(why + " Its network drives are not mounted: " + err.Error() + ".")
		} else if _, err := s.Restart(ctx, id, audit.Event{Actor: audit.Actor{Display: "Iglu (moved by Proxmox HA)"}}); err != nil {
			return err
		}
	}
	if why != "" {
		s.misplaced(ctx, ig, why)
	}
	return nil
}

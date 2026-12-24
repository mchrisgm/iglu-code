package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// recoverable are the statuses an igloo on a failed node is recovered from:
// the last ones Iglu knew, or error once recovery of a stuck action gave up.
// A quarantined one comes back only on shared storage, and stays stopped and
// quarantined.
var recoverable = []string{"running", "stopped", "saved", "error", "quarantined"}

// recoverAgain is how long an igloo whose recovery failed waits for the next
// try: each writes to the audit log.
const recoverAgain = 10 * time.Minute

// ErrNodeOnline refuses recovery from a node that still answers.
var ErrNodeOnline = &Refusal{"node_online", "Its node is online. Drain the node to move the igloo instead."}

// RecoverIgloo brings an igloo on a failed node back on another node (spec
// §15.3), once an admin has confirmed that node is powered off: the target
// node's iglu-hostd adopts the container's configuration, as Proxmox
// documents for a failed node. On shared storage the disk is as it was when
// the node failed, and a running igloo starts again; on local storage the
// disk went with the node, so the newest backup is restored. Either way,
// whatever was not on disk, or since the backup, is lost (D-251).
func (s *Service) RecoverIgloo(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	var to placement
	var b *Backup
	var from string
	a := &action{name: "recover", from: recoverable, to: "moving", detail: "Recovering on another node", details: map[string]any{}, chosen: &to, limit: longTask + time.Hour}
	a.check = func(ctx context.Context, ig Igloo) error {
		if !ig.Vmid.Valid || ig.Node == "" {
			return &Refusal{"no_container", "This igloo has no container to recover."}
		}
		dead, err := s.failedNode(ctx, ig.Node)
		if err != nil {
			return err
		}
		// Proxmox HA never holds a quarantined igloo or one with a GPU, so those
		// are by hand.
		if ig.Status != "quarantined" && !hasGPU(ig) && s.autoRecover([]store.CapacityNode{dead}) {
			return ErrHARecovers
		}
		storage, _, _ := s.placing()
		shared := storage != "" && slices.Contains(dead.SharedStorageIds, storage)
		var gpu gpuAsk
		if ig.Status == "running" {
			gpu = heldGPU(ig.GpuJson)
		} else if !shared { // it starts from its backup
			if gpu, err = s.gpuAllowed(ctx, ig.OwnerID, ig.SettingsJson); err != nil {
				return err
			}
		}
		if to, err = s.placeAway(ctx, ig, gpu); err != nil {
			return err
		}
		if s.Drives == nil {
			return &Refusal{"no_hostd", "Recovery needs iglu-hostd on the nodes (IGLU_HOSTD_NODES)."}
		}
		if _, err := s.Drives.Hosts.For(to.node); err != nil {
			return &Refusal{"no_hostd", to.node + " has no iglu-hostd to take the igloo over."}
		}
		from = ig.Node
		a.details["node"], a.details["to"] = from, to.node
		// Recovery starts a running igloo, and any it restores from a backup,
		// so a freeze or a suspension refuses it as it refuses a start.
		if !shared || ig.Status == "running" {
			if err := s.startable(ctx, ig); err != nil {
				return err
			}
		}
		if shared {
			return nil
		}
		if ig.Status == "quarantined" {
			return &Refusal{"kept", "It is quarantined and its disk was on " + from + "'s own storage. Restoring a backup would replace the evidence, so it waits for the node."}
		}
		on := ig
		on.Node = to.node // the backup storage is read through a live node
		all, err := s.Backups(ctx, on)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			return &Refusal{"no_backup", "Its disk was on " + from + "'s own storage and it has no backup, so it can only come back with its node."}
		}
		b = &all[0]
		a.done, a.details["backup"], a.details["taken"] = "starting", b.Volid, b.Time
		return nil
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		host, err := s.Drives.Hosts.For(to.node)
		if err != nil {
			return err
		}
		if err := host.AdoptGuest(ctx, hostapi.Adopt{VMID: int(ig.Vmid.Int32), From: from}); err != nil {
			return fmt.Errorf("%s did not take the igloo over: %w", to.node, err)
		}
		q := store.New(s.pool)
		ig.Node = to.node
		if err := q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: ig.ID, Node: to.node}); err != nil {
			return err
		}
		if err := event(ctx, q, ig.ID, "moved", map[string]any{"from": from, "node": to.node, "what": from + " to " + to.node + " after " + from + " failed"}); err != nil {
			return err
		}
		if b != nil {
			return s.restoreHere(ctx, ig, *b)
		}
		if was == "running" {
			return s.startWork(ctx, ig)
		}
		return nil
	}
	work := a.work
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		if err := work(ctx, ig, was); was != "quarantined" {
			return err
		} else {
			return intact(was, err) // a failed recovery must not end the quarantine
		}
	}
	return s.act(ctx, id, by, a)
}

// failedNode is the node's row if it has not been seen online for
// offlineAfter, and ErrNodeOnline otherwise.
func (s *Service) failedNode(ctx context.Context, node string) (store.CapacityNode, error) {
	nodes, err := store.New(s.pool).CapacityNodes(ctx)
	if err != nil {
		return store.CapacityNode{}, err
	}
	for _, n := range nodes {
		if n.Node == node {
			if n.Online && n.LastSeen.Valid && s.Now().Sub(n.LastSeen.Time) <= offlineAfter {
				return n, ErrNodeOnline
			}
			return n, nil
		}
	}
	return store.CapacityNode{}, ErrNodeOnline // a node Iglu has not seen: nothing says it failed
}

// restoreHere replaces ig's container on its node with backup b, which then
// enrols again as after any restore (spec §15.3).
func (s *Service) restoreHere(ctx context.Context, ig Igloo, b Backup) error {
	storage, _, _ := s.placing()
	if err := s.noteWork(ctx, ig.ID, WorkUnknown); err != nil {
		return err
	}
	// Proxmox replaces the disk from the start, so Iglu waits it out.
	err := s.telling(ctx, ig, "Restoring a backup", func() (string, error) {
		return s.pve.Restore(ctx, proxmox.RestoreRequest{Node: ig.Node, VMID: int(ig.Vmid.Int32), Volid: b.Volid, Storage: storage, Force: true})
	})
	if err != nil {
		return fmt.Errorf("the backup could not be restored: %w", err)
	}
	q := store.New(s.pool)
	if err := q.SetIglooRestoredFrom(ctx, store.SetIglooRestoredFromParams{ID: ig.ID, Volid: pgtype.Text{String: b.Volid, Valid: true}}); err != nil {
		return err
	}
	if err := q.ForgetAgent(ctx, ig.ID); err != nil {
		return err
	}
	have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
	if err == nil {
		err = s.setGPUs(ctx, ig.Node, int(ig.Vmid.Int32), ig.ID, have)
	}
	if err == nil {
		err = s.task(ctx, func() (string, error) { return s.pve.Start(ctx, ig.Node, int(ig.Vmid.Int32)) })
	}
	if err == nil {
		s.restored(ctx, ig.ID, b.Time)
	}
	return s.release(ctx, ig.ID, err)
}

// RecoverNodes recovers the igloos of failed nodes an admin marked for
// recovery, one at a time per node, from the drain worker (spec §15.3). A
// node seen online again stops recovering; what moved stays moved.
func (s *Service) RecoverNodes(ctx context.Context) error {
	q := store.New(s.pool)
	nodes, err := q.RecoveringNodes(ctx)
	if err != nil {
		return err
	}
	for _, nd := range nodes {
		if _, err := s.failedNode(ctx, nd.Node); errors.Is(err, ErrNodeOnline) {
			if err := q.EndRecovery(ctx, nd.Node); err != nil {
				return err
			}
			continue
		} else if err != nil {
			return err
		}
		igs, err := q.IgloosOnNode(ctx, nd.Node)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(igs, func(ig store.IgloosOnNodeRow) bool { return ig.Status == "moving" }) {
			continue
		}
		left, note := 0, ""
		for _, ig := range igs { // those that may have failed before come last
			if !slices.Contains(recoverable, ig.Status) {
				continue
			}
			left++
			if ig.Error != "" && s.Now().Sub(ig.StatusAt.Time) < recoverAgain {
				note = ig.Name + ": " + ig.Error
				continue
			}
			_, err := s.RecoverIgloo(ctx, ig.ID.String(), audit.Event{Details: map[string]any{"recovering": nd.Node}})
			if err == nil {
				note = ""
				break
			}
			note = ig.Name + ": " + err.Error() // a refused one is passed over for the next
			slog.Warn("a failed node's igloo could not be recovered", "event", "cluster.recover_blocked", "node", nd.Node, "igloo_id", ig.ID.String(), "error", err.Error())
		}
		if left == 0 {
			if err := q.EndRecovery(ctx, nd.Node); err != nil {
				return err
			}
			slog.Info("a failed node's igloos are recovered", "event", "cluster.node_recovered", "node", nd.Node)
			continue
		}
		if err := q.SetDrainNote(ctx, store.SetDrainNoteParams{Node: nd.Node, Note: clip(note, 500)}); err != nil {
			return err
		}
	}
	return nil
}

// OnNode lists the igloos on a node, for Admin → Cluster's recovery.
func (s *Service) OnNode(ctx context.Context, node string) ([]store.IgloosOnNodeRow, error) {
	return store.New(s.pool).IgloosOnNode(ctx, node)
}

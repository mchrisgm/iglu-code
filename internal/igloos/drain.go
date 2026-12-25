package igloos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// DrainNotice is how long owners of running igloos have between being told
// a node is draining and their igloo restarting elsewhere (spec §15.3).
const DrainNotice = 10 * time.Minute

// drainable are the statuses a drain moves an igloo from. A quarantined one
// moves only once its container has stopped, and stays quarantined.
var drainable = []string{"running", "stopped", "saved", "quarantined"}

// errRunningQuarantine holds a drain on a quarantined igloo left running.
var errRunningQuarantine = &Refusal{"kept", "It is quarantined and still running. Stop it in Operations → Quarantine, and the drain moves it."}

// MoveOff moves an igloo off its node to the node placement picks among the
// others (spec §15.3 drain). A running container stops, moves and starts again,
// so its agent comes back with fresh secrets as at any start (D-248). A running
// VM moves while its programs run, and does as a container where Proxmox cannot
// do that, such as with save points on a node's own storage. A stopped or saved
// igloo only moves. It shows as moving throughout and ends where it was, unless
// no other node has a free GPU for it: then it waits for one, stopped.
func (s *Service) MoveOff(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	var to placement
	a := &action{name: "move_off", from: drainable, to: "moving", detail: "Moving to another node", chosen: &to, limit: longTask + time.Hour}
	a.check = func(ctx context.Context, ig Igloo) (err error) {
		if ig.Status == "quarantined" {
			// Moving it would mean stopping it: that is security's call.
			if running, err := s.containerRuns(ctx, ig); err != nil || running {
				return cmp.Or(err, error(errRunningQuarantine))
			}
			// It cannot start before a release, so no drive is mounted for it.
			to, err = s.placeAway(ctx, ig, gpuAsk{})
			return err
		}
		var held gpuAsk
		if ig.Status == "running" {
			held = heldGPU(ig.GpuJson)
		}
		var no *Refusal
		if to, err = s.placeWithDrives(ctx, ig, held); held.count == 0 || !errors.As(err, &no) {
			return err
		}
		if to, err = s.placeWithDrives(ctx, ig, gpuAsk{}); err == nil {
			a.done, a.next = "stopped", s.startNext(id, by)
		}
		return err
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		if was == "running" && IsVM(ig.WorkspaceKind) && !hasGPU(ig) {
			err := s.move(ctx, &ig, to.node, true)
			if err == nil {
				return nil
			}
			slog.WarnContext(ctx, "a virtual machine could not move while it runs, so it restarts on the other node", "event", "cluster.live_move_failed", "node", to.node, "igloo_id", ig.ID.String(), "error", err.Error())
		}
		if was == "running" {
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
		}
		if err := s.move(ctx, &ig, to.node, false); err != nil {
			if was == "quarantined" {
				return intact(was, err) // a failed move must not end the quarantine
			}
			return err
		}
		if was == "running" && a.next == nil {
			return s.startWork(ctx, ig)
		}
		return nil
	}
	return s.act(ctx, id, by, a)
}

// placeWithDrives picks a node as placeAway does, and has it mount the
// igloo's drives before anything moves; one that cannot is passed over.
func (s *Service) placeWithDrives(ctx context.Context, ig Igloo, gpu gpuAsk) (placement, error) {
	var tried []string
	var why error
	for {
		to, err := s.placeAway(ctx, ig, gpu, tried...)
		if err != nil {
			if why != nil {
				err = &Refusal{"no_node", why.Error() + ". " + err.Error()}
			}
			return placement{}, err
		}
		if why = s.reachDrives(ctx, ig, to.node); why == nil {
			return to, nil
		}
		// With no node seen yet there is nothing else to try.
		if to.node == "" {
			return placement{}, why
		}
		slog.WarnContext(ctx, "a node cannot take an igloo's drives", "event", "cluster.drive_unreachable", "node", to.node, "igloo_id", ig.ID.String(), "error", why.Error())
		tried = append(tried, to.node)
	}
}

// placeAway picks the node an igloo moves to, never its own (spec §15.3), one
// with gpu free.
// shortcut: the choice is not held until the move ends, so a start placed in
// between can take the same room; admission's ratios still bound each node.
// Holding it needs a reservation row per move.
func (s *Service) placeAway(ctx context.Context, ig Igloo, gpu gpuAsk, not ...string) (p placement, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		nodes, err := q.LockCapacityNodes(ctx)
		if err != nil {
			return err
		}
		committed, err := q.NodeCommitments(ctx, ig.OwnerID)
		if err != nil {
			return err
		}
		n := needOf(ig.SettingsJson, false)
		n.gpu = gpu
		if n.spot, err = spotOf(ctx, q, ig.ID, ig.TemplateID, ig.TemplateVersion, ig.Node); err != nil {
			return err
		}
		loads, err := s.loadsOf(ctx, q, nodes, committed)
		if err != nil {
			return err
		}
		if err := s.withGPUs(ctx, q, loads, n, ig.ID); err != nil {
			return err
		}
		others := slices.DeleteFunc(loads, func(l nodeLoad) bool { return l.Node == ig.Node || slices.Contains(not, l.Node) })
		storage, cpu, mem := s.placing()
		var why string
		if p, why = place(others, n, storage, cpu, mem, s.Now()); why != "" {
			return &Refusal{"no_node", why}
		}
		return nil
	})
	return p, err
}

// DrainNodes moves igloos off draining nodes, one at a time per node, and
// puts a node with nothing left to move in maintenance (spec §15.3). Running
// igloos wait until the node's drain_at. It runs from a ticker.
func (s *Service) DrainNodes(ctx context.Context) error {
	q := store.New(s.pool)
	nodes, err := q.DrainingNodes(ctx)
	if err != nil {
		return err
	}
	for _, nd := range nodes {
		igs, err := q.IgloosOnNode(ctx, nd.Node)
		if err != nil {
			return err
		}
		left, busy, held := 0, false, ""
		var may []store.IgloosOnNodeRow
		for _, ig := range igs {
			if ig.Status == "quarantined" {
				one, err := s.Get(ctx, ig.ID.String())
				if err != nil {
					return err
				}
				if !one.Vmid.Valid {
					continue
				}
				running, err := s.containerRuns(ctx, one)
				if err != nil { // held, so one igloo cannot stop the other nodes' drains
					left, held = left+1, ig.Name+": it is not known whether it runs: "+err.Error()
					continue
				}
				if running {
					left, held = left+1, ig.Name+": "+errRunningQuarantine.Message
					continue
				}
			}
			switch {
			case slices.Contains(transitional, ig.Status):
				left, busy = left+1, true
			case slices.Contains(drainable, ig.Status):
				left++
				if ig.Status != "running" || !s.Now().Before(nd.DrainAt.Time) {
					may = append(may, ig)
				}
			}
		}
		if left == 0 {
			if err := q.SetNodeMaintenance(ctx, nd.Node); err != nil {
				return err
			}
			slog.Info("a drained node is in maintenance", "event", "cluster.node_drained", "node", nd.Node)
			continue
		}
		if busy || len(may) == 0 {
			if held != "" {
				if err := q.SetDrainNote(ctx, store.SetDrainNoteParams{Node: nd.Node, Note: clip(held, 500)}); err != nil {
					return err
				}
			}
			continue
		}
		by := audit.Event{Details: map[string]any{"drain": nd.Node}}
		note := held
		for _, ig := range may { // a refused one is passed over for the next
			_, err := s.MoveOff(ctx, ig.ID.String(), by)
			if err == nil {
				break
			}
			note = cmp.Or(note, ig.Name+": "+err.Error())
			slog.Warn("a draining node could not move an igloo", "event", "cluster.drain_blocked", "node", nd.Node, "igloo_id", ig.ID.String(), "error", err.Error())
		}
		if err := q.SetDrainNote(ctx, store.SetDrainNoteParams{Node: nd.Node, Note: clip(note, 500)}); err != nil {
			return err
		}
	}
	return nil
}

// WarnDrain tells the owners of a node's running igloos when they will
// restart on another node, or move there in the case of a VM (spec §15.3
// "after notifying").
func (s *Service) WarnDrain(ctx context.Context, node string, at time.Time) error {
	igs, err := store.New(store.Route(s.pool)).IgloosOnNode(ctx, node)
	if err != nil {
		return err
	}
	for _, ig := range igs {
		if ig.Status != "running" {
			continue
		}
		when := "in a few seconds"
		if wait := at.Sub(s.Now()).Round(time.Minute); wait >= time.Minute {
			when = fmt.Sprintf("in about %d minutes", int(wait.Minutes()))
		}
		s.tell(ctx, ig.ID, func(name string) notify.Notice {
			if IsVM(ig.WorkspaceKind) && !ig.HasGpu {
				return notify.Notice{Kind: notify.IglooHostMaintenance, Severity: "info", Title: name + " will move " + when,
					Body: "Its server needs maintenance, so Iglu will move it to another server while your programs run. If that is not possible, Iglu stops it, moves it and starts it again. Commit or save your work before then; files on its disk are kept."}
			}
			body := "Its server needs maintenance, so Iglu will stop it, move it to another server and start it again. Commit or save your work before then; files on its disk are kept."
			if ig.HasGpu {
				body += " If no other server has a free GPU for it, it starts once one is free."
			}
			return notify.Notice{Kind: notify.IglooHostMaintenance, Severity: "warning", Title: name + " will restart " + when, Body: body}
		})
	}
	return nil
}

// clip shortens s to at most n bytes.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

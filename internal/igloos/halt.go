package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The modes of an emergency stop (spec §15.1).
const (
	SaveAndStop = "save_and_stop"
	HardStop    = "hard_stop"
	NetworkCut  = "network_cut"
)

// haltWait is how often Halt looks again at an igloo another action holds.
var haltWait = 2 * time.Second

// transitional are the statuses an action passes through; Halt waits for an
// igloo in one of them to settle.
var transitional = []string{"starting", "configuring", "cloning", "stopping", "saving", "restoring", "moving"}

// Settled says whether an igloo stays in a status until someone or a rule
// acts on it.
func Settled(status string) bool {
	return status != "creating" && !slices.Contains(transitional, status)
}

// Halt does one igloo's part of an emergency stop and waits for it to end
// (spec §15.1). It reports false when there was nothing to do: a stop mode on
// an igloo that is not running. An igloo busy with another action is waited
// for until ctx ends. by joins the igloo's audit record, so each igloo is a
// child of the stop.
func (s *Service) Halt(ctx context.Context, id, mode string, by audit.Event) (bool, error) {
	for {
		did, err := s.haltOnce(ctx, id, mode, by)
		var busy *Busy
		if !errors.As(err, &busy) || !slices.Contains(transitional, busy.Status) {
			return did, err
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("the igloo stayed %s: %w", busy.Status, ctx.Err())
		case <-time.After(haltWait):
		}
	}
}

func (s *Service) haltOnce(ctx context.Context, id, mode string, by audit.Event) (bool, error) {
	if mode == NetworkCut {
		return true, s.cutNetwork(ctx, id, by)
	}
	ig, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	if slices.Contains(transitional, ig.Status) {
		return false, &Busy{Status: ig.Status}
	}
	if ig.Status == "error" && ig.Vmid.Valid && ig.Node != "" {
		return s.haltStray(ctx, ig, mode, by)
	}
	if ig.Status != "running" {
		return false, nil
	}
	var a *action
	switch mode {
	case SaveAndStop:
		a = s.parking("emergency stop")
	case HardStop:
		a = &action{
			name: "hard_stop", from: []string{"running"}, to: "stopping", detail: "Stopping at once", done: "stopped",
			work: func(ctx context.Context, ig Igloo, _ string) error {
				if err := s.task(ctx, func() (string, error) { return s.pve.Stop(ctx, ig.Node, int(ig.Vmid.Int32)) }); err != nil {
					return fmt.Errorf("the igloo did not stop: %w", err)
				}
				return nil
			},
		}
	default:
		return false, fmt.Errorf("unknown stop mode %q", mode)
	}
	a.ended = make(chan error, 1)
	if _, err := s.act(ctx, id, by, a); err != nil || !a.started {
		return false, err
	}
	select {
	case err := <-a.ended:
		return err == nil, err
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// haltStray stops the container an igloo in error still runs: a failed
// action leaves it up. The igloo stays in error with its reason, so what may
// bring it back does not change, and nothing is saved.
func (s *Service) haltStray(ctx context.Context, ig Igloo, mode string, by audit.Event) (bool, error) {
	running, err := s.containerRuns(ctx, ig)
	if err == nil && !running {
		// Proxmox knows nothing of a node it has lost, so an igloo there may still run.
		err = s.nodeAnswers(ctx, ig.Node)
	}
	if err != nil || !running {
		return false, err
	}
	name := "stop"
	switch mode {
	case SaveAndStop:
		err = s.shutDown(ctx, ig)
	case HardStop:
		name = "hard_stop"
		err = s.task(ctx, func() (string, error) { return s.pve.Stop(ctx, ig.Node, int(ig.Vmid.Int32)) })
	default:
		return false, fmt.Errorf("unknown stop mode %q", mode)
	}
	if err != nil {
		return false, fmt.Errorf("the igloo did not stop: %w", err)
	}
	return true, pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := event(ctx, store.New(tx), ig.ID, "action."+name, map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo."+name, "igloo", ig.ID.String(), audit.Success
		given := by.Details
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "from": ig.Status}
		maps.Copy(by.Details, given)
		return s.audit.Record(ctx, tx, by)
	})
}

// nodeAnswers fails when Proxmox lists the node as anything but online.
func (s *Service) nodeAnswers(ctx context.Context, node string) error {
	nodes, err := s.pve.Resources(ctx, "node")
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(nodes, func(n proxmox.Resource) bool { return n.Node == node && n.Status == "online" }) {
		return fmt.Errorf("its node %s is offline, so Iglu cannot tell whether it still runs", node)
	}
	return nil
}

// cutNetwork marks the igloo's network cut and, if its container exists,
// replaces its firewall with the cut one at once: only Iglu reaches the agent
// and the igloo reaches nothing. It then ends the connections the igloo
// already has open, which the firewall alone lets carry on. It keeps running. The mark makes the
// reconciler keep the cut, and a start bring it back.
func (s *Service) cutNetwork(ctx context.Context, id string, by audit.Event) error {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		was, err := q.CutIglooNetwork(ctx, ig.ID)
		if err != nil || was {
			return err
		}
		if err := event(ctx, q, ig.ID, "action.network_cut", map[string]any{"by": by.Actor.UserID}); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.network_cut", "igloo", ig.ID.String(), audit.Success
		given := by.Details
		by.Details = map[string]any{"owner": ig.OwnerID.String(), "status": ig.Status}
		maps.Copy(by.Details, given)
		return s.audit.Record(ctx, tx, by)
	})
	if err != nil || !ig.Vmid.Valid || ig.Node == "" {
		return err
	}
	return s.sever(ctx, ig)
}

// sever puts the cut firewall on the igloo's container and ends its open
// connections.
func (s *Service) sever(ctx context.Context, ig Igloo) error {
	if _, err := network.Apply(ctx, s.pve, ig.Node, int(ig.Vmid.Int32), network.Cut(network.Config{Internal: s.Internal, Servers: s.Servers}, ig.ID)); err != nil {
		return fmt.Errorf("the firewall was not cut: %w", err)
	}
	return s.endFlows(ctx, ig)
}

// endFlows has the node's iglu-hostd forget every connection the igloo
// started (spec §15.1 conntrack_flush). A node without one cannot: its open
// connections last until they end by themselves, which is logged.
func (s *Service) endFlows(ctx context.Context, ig Igloo) error {
	if ig.Ip == nil {
		return nil
	}
	err := hostapi.ErrNoHelper
	if s.Drives != nil {
		var host hostapi.Host
		if host, err = s.Drives.Hosts.For(ig.Node); err == nil {
			err = host.FlushFlows(ctx, hostapi.Flows{Igloo: ig.Ip.String()})
		}
	}
	if errors.Is(err, hostapi.ErrNoHelper) {
		slog.WarnContext(ctx, "a cut igloo's open connections were not ended: its node has no iglu-hostd", "event", "igloo.flush_skipped", "igloo_id", ig.ID.String(), "node", ig.Node)
		return nil
	}
	if err != nil {
		return fmt.Errorf("its open connections were not ended: %w", err)
	}
	return nil
}

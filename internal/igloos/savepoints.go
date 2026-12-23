package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Save point names (spec §12.8): Proxmox snapshot names, so letters, digits,
// "-" and "_", at most 40 characters.
const (
	// BaseSnapshot is the igloo as first configured, what Reset goes back to.
	BaseSnapshot = "base"
	savePrefix   = "save-"
	autoPrefix   = "auto-"
	// Forensic snapshots are evidence (spec §12.8, quarantine): never pruned.
	forensicPrefix = "forensic-"
)

// Refusal refuses a save point action for a reason the person can act on.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

// SavePoint is one snapshot of an igloo.
type SavePoint struct {
	Name, Note string
	// Kind is base, save, auto, forensic or other (taken outside Iglu).
	Kind  string
	Taken time.Time
	// Programs: it holds the programs that ran (spec §12.18).
	Programs bool
}

func kindOf(name string) string {
	switch {
	case name == BaseSnapshot:
		return "base"
	case strings.HasPrefix(name, savePrefix):
		return "save"
	case strings.HasPrefix(name, autoPrefix):
		return "auto"
	case strings.HasPrefix(name, forensicPrefix):
		return "forensic"
	}
	return "other"
}

// SavePoints lists an igloo's save points, oldest first. An igloo with no
// container yet has none.
func (s *Service) SavePoints(ctx context.Context, ig Igloo) ([]SavePoint, error) {
	if !ig.Vmid.Valid || ig.Node == "" {
		return []SavePoint{}, nil
	}
	snaps, err := s.pve.Snapshots(ctx, ig.Node, int(ig.Vmid.Int32))
	if err != nil {
		return nil, err
	}
	out := make([]SavePoint, len(snaps))
	for i, sn := range snaps {
		out[i] = SavePoint{Name: sn.Name, Note: sn.Description, Kind: kindOf(sn.Name), Taken: sn.Time, Programs: sn.RAM}
	}
	return out, nil
}

// evidence is a snapshot that Iglu never deletes by itself: a forensic one, or
// one that somebody took outside Iglu.
func (p SavePoint) evidence() bool { return p.Kind == "forensic" || p.Kind == "other" }

// savable are the statuses a save point action may start from.
var savable = []string{"running", "stopped"}

// Snapshot takes a named save point of a running or stopped igloo, after
// the agent flushes the disks (spec §12.6, §12.8). A live one keeps the disk
// as it was at that moment (crash-consistent). keep is how many named save
// points the owner's policy allows (saving.save_points_max).
func (s *Service) Snapshot(ctx context.Context, id, note string, keep int, by audit.Event) (Igloo, error) {
	name := savePrefix + s.Now().UTC().Format("20060102-150405")
	return s.act(ctx, id, by, &action{
		name: "snapshot", from: savable, to: "saving", detail: "Taking a save point",
		details: map[string]any{"save_point": name},
		check: func(ctx context.Context, ig Igloo) error {
			points, err := s.SavePoints(ctx, ig)
			if err != nil {
				return err
			}
			named := 0
			for _, p := range points {
				if p.Kind == "save" {
					named++
				}
				if p.Name == name {
					return &Refusal{"busy", "A save point was taken a moment ago. Try again in a second."}
				}
			}
			if named >= keep {
				return &Refusal{"save_points_full", fmt.Sprintf("This igloo keeps %d named save points, as many as your policy allows. Delete one first.", named)}
			}
			return nil
		},
		work: func(ctx context.Context, ig Igloo, was string) error {
			if was == "running" {
				s.flush(ctx, ig)
			}
			return intact(was, s.task(ctx, func() (string, error) {
				return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, note)
			}))
		},
	})
}

// DeleteSavePoint removes a named save point or an autosave. The base,
// forensic snapshots, snapshots Iglu did not take, and everything of an
// igloo on legal hold are kept.
func (s *Service) DeleteSavePoint(ctx context.Context, id, name string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "save_point.delete", from: savable, to: "saving", detail: "Deleting a save point",
		details: map[string]any{"save_point": name},
		check: func(ctx context.Context, ig Igloo) error {
			if _, err := s.find(ctx, ig, name); err != nil {
				return err
			}
			if k := kindOf(name); k != "save" && k != "auto" {
				return &Refusal{"kept", "Iglu keeps this save point: only named save points and autosaves can be deleted."}
			}
			if ig.LegalHold {
				return &Refusal{"kept", "This igloo is on legal hold, so its save points are kept."}
			}
			return nil
		},
		work: func(ctx context.Context, ig Igloo, was string) error {
			return intact(was, s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, int(ig.Vmid.Int32), name) }))
		},
	})
}

// Restore returns an igloo's disk to a save point (spec §12.6). Proxmox on
// ZFS rolls back only to the most recent snapshot, so the save points taken
// after it are deleted first, on every storage alike; the confirmation
// shows which. A running igloo is stopped first and started again after,
// with its current settings pushed to the agent.
func (s *Service) Restore(ctx context.Context, id, name string, by audit.Event) (Igloo, error) {
	return s.rollback(ctx, id, name, "restore", by)
}

// Reset returns an igloo to its base snapshot: the igloo as first
// configured (spec §12.6).
func (s *Service) Reset(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.rollback(ctx, id, BaseSnapshot, "reset", by)
}

// Later lists the save points a restore to name would delete.
func (s *Service) Later(ctx context.Context, ig Igloo, name string) ([]string, error) {
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(points, func(p SavePoint) bool { return p.Name == name })
	if i < 0 {
		return nil, &Refusal{"no_save_point", "This igloo has no save point called " + name + "."}
	}
	var later []string
	for _, p := range points[i+1:] {
		later = append(later, p.Name)
	}
	return later, nil
}

// rollback restores a running or stopped igloo, which then runs or stays
// stopped as before; a saved one is resumed from the save point (spec §12.8),
// so it must be startable and ends running.
func (s *Service) rollback(ctx context.Context, id, name, verb string, by audit.Event) (Igloo, error) {
	now, err := s.Get(ctx, id)
	if err != nil {
		return now, err
	}
	var later []string
	var programs bool
	a := &action{
		name: verb, from: savable, to: "restoring", detail: "Restoring " + name,
		details: map[string]any{"save_point": name},
	}
	if now.Status == "saved" {
		a.from, a.done = []string{"saved"}, "running" // the CAS refuses if it moved meanwhile
	}
	a.check = func(ctx context.Context, ig Igloo) error {
		p, err := s.find(ctx, ig, name)
		if err != nil {
			return err
		}
		programs = p.Programs
		// Going back to running programs runs them, also in a stopped igloo,
		// for as long as it takes to shut it down again.
		// shortcut: that half minute at most counts against no running limit
		// and no capacity; admit it like a start if nodes feel it.
		if a.done == "running" || programs && ig.Status == "stopped" {
			if err := s.startable(ctx, ig); err != nil {
				return err
			}
		}
		if later, err = s.Later(ctx, ig, name); err != nil {
			return err
		}
		for _, l := range later {
			if kindOf(l) == "forensic" || kindOf(l) == "other" || ig.LegalHold {
				return &Refusal{"kept", "Restoring " + name + " would delete " + l + ", which Iglu keeps."}
			}
		}
		// Pruning is audited, never silent (spec §12.8).
		a.details["discarded"] = later
		return nil
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		vmid := int(ig.Vmid.Int32)
		if was == "running" {
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
		}
		for _, l := range slices.Backward(later) {
			if err := s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, vmid, l) }); err != nil {
				return fmt.Errorf("save point %s could not be deleted: %w", l, err)
			}
		}
		if err := s.noteWork(ctx, ig.ID, WorkUnknown); err != nil {
			return err
		}
		// Before, as a virtual machine's memory comes back with the disk.
		if err := store.New(s.pool).AgentRolledBack(ctx, ig.ID); err != nil {
			return err
		}
		if err := s.telling(ctx, ig, a.detail, func() (string, error) { return s.pve.Rollback(ctx, ig.Node, vmid, name) }); err != nil {
			return fmt.Errorf("the igloo could not go back to %s: %w", name, err)
		}
		if err := store.New(s.pool).IglooPersonalRolledBack(ctx, store.IglooPersonalRolledBackParams{IglooID: ig.ID, Reset: name == BaseSnapshot}); err != nil {
			return err
		}
		if name == BaseSnapshot { // taken before anything was cloned
			if err := s.noteWork(ctx, ig.ID, WorkNone); err != nil {
				return err
			}
			if err := store.New(s.pool).UndoIglooSetup(ctx, store.UndoIglooSetupParams{IglooID: ig.ID, Now: s.stamp()}); err != nil {
				return err
			}
		}
		if was == "stopped" {
			if programs { // the rollback started it
				return s.shutDown(ctx, ig)
			}
			return nil
		}
		// The disk holds the agent's configuration as it was then; the start pushes today's.
		return s.start(ctx, ig, programs)
	}
	return s.act(ctx, id, by, a)
}

// find returns the save point with the name.
func (s *Service) find(ctx context.Context, ig Igloo, name string) (SavePoint, error) {
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return SavePoint{}, err
	}
	for _, p := range points {
		if p.Name == name {
			return p, nil
		}
	}
	return SavePoint{}, &Refusal{"no_save_point", "This igloo has no save point called " + name + "."}
}

// flush asks the agent to write the igloo's disks out, best effort: a
// snapshot or a shutdown goes ahead without it.
func (s *Service) flush(ctx context.Context, ig Igloo) {
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err == nil {
		err = agent.Sync(ctx)
	}
	if err != nil {
		slog.Warn("the igloo's disks were not flushed", "event", "igloo.flush_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// MeasureSavePoints records what each igloo's save points take on its node's
// disk, which team quotas and the cluster's committed disk count with the
// igloo's own (spec §5.8). They grow as the igloo changes after them, so this
// runs on a clock, not only when one is taken. A node without iglu-hostd, or
// that does not answer, keeps what was read last.
func (r *Reconciler) MeasureSavePoints(ctx context.Context) error {
	q := store.New(r.svc.pool)
	nodes, err := q.IglooNodes(ctx)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		host, err := r.Hosts.For(node)
		if errors.Is(err, hostapi.ErrNoHelper) {
			continue
		}
		var sizes []hostapi.SavePoints
		if err == nil {
			sizes, err = host.SavePointSizes(ctx)
		}
		if err != nil {
			slog.WarnContext(ctx, "the save point sizes could not be read", "event", "igloo.save_point_sizes_failed", "node", node, "error", err.Error())
			continue
		}
		now := store.RecordSavePointsParams{Node: node}
		for _, s := range sizes {
			now.Vmids = append(now.Vmids, int32(s.VMID)) //nolint:gosec // G115: Proxmox ids end at 999999999
			now.Bytes = append(now.Bytes, s.Bytes)
		}
		if err := q.RecordSavePoints(ctx, now); err != nil {
			return err
		}
	}
	return nil
}

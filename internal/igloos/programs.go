package igloos

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// savePrograms takes the save point name of a running virtual machine with its
// memory, so that its programs still run when it resumes (spec §12.18), where
// saving.vm_ram_snapshots lets it. False when it did not: the igloo is then
// saved as a container is, by its disk once it has stopped.
func (s *Service) savePrograms(ctx context.Context, ig Igloo, name, note string) bool {
	var settings struct {
		Keep bool `json:"saving.vm_ram_snapshots"`
	}
	// Proxmox cannot keep the memory of a machine that has a card of the node.
	if !IsVM(ig.WorkspaceKind) || hasGPU(ig) || json.Unmarshal(ig.SettingsJson, &settings) != nil || !settings.Keep {
		return false
	}
	s.flush(ctx, ig) // for a start without the memory, should that fail
	err := s.telling(ctx, ig, "Saving running programs", func() (string, error) {
		return s.pve.SnapshotRAM(ctx, ig.Node, int(ig.Vmid.Int32), name, note)
	})
	if err != nil {
		slog.WarnContext(ctx, "an igloo's running programs could not be saved, only its disk", "event", "igloo.programs_not_saved", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	return err == nil
}

// saveStopped finishes saving an igloo that has stopped: it notes the save
// point that holds its programs, or takes one of its disk.
func (s *Service) saveStopped(ctx context.Context, ig Igloo, name, note string, programs bool) error {
	if programs {
		return store.New(s.pool).SetProgramsPoint(ctx, store.SetProgramsPointParams{ID: ig.ID, Name: name})
	}
	return s.task(ctx, func() (string, error) { return s.pve.Snapshot(ctx, ig.Node, int(ig.Vmid.Int32), name, note) })
}

// resumePrograms brings a virtual machine that was saved with its programs
// back as it was then: Proxmox starts it from the save point's memory. False
// when there is nothing to go back to or it failed, and the igloo has to start
// afresh, from the same files.
func (s *Service) resumePrograms(ctx context.Context, ig Igloo) bool {
	if !ig.ProgramsPoint.Valid {
		return false
	}
	name := ig.ProgramsPoint.String
	points, err := s.SavePoints(ctx, ig)
	if err == nil {
		// Proxmox on ZFS goes back to the newest snapshot only.
		if last := len(points) - 1; last < 0 || points[last].Name != name || !points[last].Programs {
			return false
		}
		err = s.telling(ctx, ig, "Bringing back running programs", func() (string, error) {
			return s.pve.Rollback(ctx, ig.Node, int(ig.Vmid.Int32), name)
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "an igloo's running programs could not be brought back, so it starts afresh", "event", "igloo.programs_not_resumed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	return err == nil
}

// telling runs a Proxmox task that takes as long as the igloo's memory is
// large, and says what the igloo is doing meanwhile.
func (s *Service) telling(ctx context.Context, ig Igloo, detail string, start func() (string, error)) error {
	if err := store.New(s.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: ig.ID, Status: ig.Status, Detail: detail}); err != nil {
		return err
	}
	upid, err := start()
	if err != nil {
		return err
	}
	return s.follow(ctx, ig.ID, ig.Status, detail, upid)
}

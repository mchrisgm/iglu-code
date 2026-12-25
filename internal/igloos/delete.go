package igloos

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// deletable are the statuses an igloo may be deleted from: settled ones, or
// broken, or not yet built.
var deletable = []string{"queued", "running", "stopped", "saved", "archived", "error"}

// Delete removes an igloo, its container, every save point, its backups and
// its archive (spec §12.6, §12.8, §15.3). The container is renamed iglu-deleting-<short id> first, so one
// left behind by a crash part way says what it was; the igloo then stays in
// deleting until recovery puts it in error, and deleting it again finishes
// the job. An igloo on legal hold is kept, and so is one whose jobs are.
func (s *Service) Delete(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, s.deletion())
}

func (s *Service) deletion() *action {
	return &action{
		name: "delete", from: deletable, to: "deleting", detail: "Deleting",
		still: func(ctx context.Context, q *store.Queries, ig Igloo) error {
			return cmp.Or(kept(ctx, q, ig), keptJobs(ctx, q, ig))
		},
		check: func(ctx context.Context, ig Igloo) error {
			if awaited, err := s.awaited(ctx, ig); err != nil || !awaited {
				return err
			}
			return &Refusal{"in_use", "Another igloo is waiting to be made from this one or from one of its backups, and deleting this one removes them. Delete it once that igloo is built, or delete that one first."}
		},
		work: s.deleteWork,
	}
}

// awaited says whether a new igloo is still to be built from this one's disk
// or from one of its backups, which go with its container.
func (s *Service) awaited(ctx context.Context, ig Igloo) (bool, error) {
	if n, err := store.New(s.pool).IgloosAwaitingCopy(ctx, ig.ID.String()); err != nil || n > 0 {
		return n > 0, err
	}
	own, err := s.Backups(ctx, ig)
	if err != nil || len(own) == 0 {
		return false, err
	}
	volids := make([]string, len(own))
	for i, b := range own {
		volids[i] = b.Volid
	}
	n, err := store.New(s.pool).IgloosAwaitingBackups(ctx, volids)
	return n > 0, err
}

func (s *Service) deleteWork(ctx context.Context, ig Igloo, _ string) error {
	if err := s.removeContainer(ctx, ig, s.stopWork); err != nil {
		return err
	}
	switch {
	case ig.ArchiveIsBackup:
		node, _, err := s.archiveVia(ctx, ig)
		if err != nil {
			return err
		}
		all := ig
		all.Vmid, all.Node, all.ArchiveRef = ig.ArchiveVmid, node, ""
		if err := s.removeBackups(ctx, all); err != nil {
			return err
		}
	case ig.ArchiveRef != "":
		if err := s.removeArchive(ctx, ig); err != nil {
			return err
		}
	}
	// An archiving that a crash cut short left a backup no record names.
	if storage, err := s.ArchiveStorage(); err != nil {
		return err
	} else if storage != "" && ig.Vmid.Valid && strings.HasPrefix(ig.ArchiveNotice, archiveDue) {
		if err := s.dropMarked(ctx, ig, storage, archiveNote(ig)); err != nil {
			return err
		}
	}
	if s.EndSites != nil {
		if err := s.EndSites(ctx, ig.ID, "Its igloo was deleted."); err != nil {
			return err
		}
	}
	if err := network.Release(ctx, s.pool, ig.ID); err != nil {
		return err
	}
	_, err := store.New(s.pool).DeleteIgloo(ctx, ig.ID)
	return err
}

// removeContainer deletes the igloo's container, if it has one, with its save
// points and backups. stop shuts it down should it run.
func (s *Service) removeContainer(ctx context.Context, ig Igloo, stop func(context.Context, Igloo) error) error {
	here := false // whether Proxmox still has the container
	if ig.Vmid.Valid && ig.Node != "" {
		vmid := int(ig.Vmid.Int32)
		guests, err := s.pve.Resources(ctx, "vm")
		if err != nil {
			return err
		}
		for _, g := range guests {
			if g.VMID != vmid {
				continue
			}
			if err := s.pve.Configure(ctx, ig.Node, vmid, url.Values{nameKey(IsVM(ig.WorkspaceKind)): {"iglu-deleting-" + ig.ShortID.String}}); err != nil {
				return fmt.Errorf("the igloo could not be renamed before deleting: %w", err)
			}
			running, err := s.pve.Running(ctx, ig.Node, vmid)
			if err != nil {
				return fmt.Errorf("it is not known whether the igloo runs, so it was not deleted: %w", err)
			}
			if running {
				if err := stop(ctx, ig); err != nil {
					return err
				}
			}
			here = true
		}
		// Before the container: the API token may only touch a backup while
		// the container it belongs to exists.
		// An igloo brought back at another site has its backups under this
		// number too, and keeps them for the next try.
		if !ig.ArchiveIsBackup {
			if err := s.removeBackups(ctx, ig); err != nil {
				return err
			}
		}
		if here {
			if err := s.task(ctx, func() (string, error) { return s.pve.Delete(ctx, ig.Node, vmid) }); err != nil {
				return fmt.Errorf("the igloo could not be deleted from Proxmox: %w", err)
			}
		}
	}
	return nil
}

// removeBackups removes every backup filed under the igloo's number, whatever
// its age: Proxmox keeps them after the container goes, and the number goes to
// the next igloo. An archive may be on the same storage, and stays.
func (s *Service) removeBackups(ctx context.Context, ig Igloo) error {
	storage := ""
	if s.Settings != nil {
		if err := s.Settings.Decode("backup.storage", &storage); err != nil {
			return err
		}
	}
	if storage == "" {
		return nil
	}
	all, err := s.pve.Backups(ctx, ig.Node, storage, int(ig.Vmid.Int32))
	if err != nil {
		return fmt.Errorf("the backups could not be listed, so the igloo was not deleted: %w", err)
	}
	for _, b := range all {
		if b.Volid == ig.ArchiveRef {
			continue
		}
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteBackup(ctx, ig.Node, storage, b.Volid) }); err != nil {
			return fmt.Errorf("a backup could not be removed, so the igloo was not deleted: %w", err)
		}
	}
	return nil
}

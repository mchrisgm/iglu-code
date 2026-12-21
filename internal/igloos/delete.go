package igloos

import (
	"context"
	"fmt"
	"net/url"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// deletable are the statuses an igloo may be deleted from: settled ones, or
// broken, or not yet built.
var deletable = []string{"queued", "running", "stopped", "saved", "error"}

// Delete removes an igloo, its container, every save point and its backups
// (spec §12.6, §15.3). The container is renamed iglu-deleting-<short id> first, so one
// left behind by a crash part way says what it was; the igloo then stays in
// deleting until recovery puts it in error, and deleting it again finishes
// the job. An igloo on legal hold is kept.
func (s *Service) Delete(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	return s.act(ctx, id, by, &action{
		name: "delete", from: deletable, to: "deleting", detail: "Deleting",
		check: func(_ context.Context, ig Igloo) error {
			if ig.LegalHold {
				return &Refusal{"kept", "This igloo is on legal hold, so it can't be deleted."}
			}
			return nil
		},
		work: s.deleteWork,
	})
}

func (s *Service) deleteWork(ctx context.Context, ig Igloo, _ string) error {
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
			if err := s.pve.Configure(ctx, ig.Node, vmid, url.Values{"hostname": {"iglu-deleting-" + ig.ShortID.String}}); err != nil {
				return fmt.Errorf("the container could not be renamed before deleting: %w", err)
			}
			if g.Status == "running" {
				if err := s.stopWork(ctx, ig); err != nil {
					return err
				}
			}
			here = true
		}
		// Before the container: the API token may only touch a backup while
		// the container it belongs to exists.
		if err := s.removeBackups(ctx, ig); err != nil {
			return err
		}
		if here {
			if err := s.task(ctx, func() (string, error) { return s.pve.Delete(ctx, ig.Node, vmid) }); err != nil {
				return fmt.Errorf("the container could not be deleted: %w", err)
			}
		}
	}
	if s.EndSites != nil {
		if err := s.EndSites(ctx, ig.ID); err != nil {
			return err
		}
	}
	if err := network.Release(ctx, s.pool, ig.ID); err != nil {
		return err
	}
	_, err := store.New(s.pool).DeleteIgloo(ctx, ig.ID)
	return err
}

// removeBackups removes every backup filed under the igloo's number, whatever
// its age: Proxmox keeps them after the container goes, and the number goes to
// the next igloo.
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
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteBackup(ctx, ig.Node, storage, b.Volid) }); err != nil {
			return fmt.Errorf("a backup could not be removed, so the igloo was not deleted: %w", err)
		}
	}
	return nil
}

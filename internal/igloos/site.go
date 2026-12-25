package igloos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Disaster recovery (spec §15.3): Iglu's database was brought to another site,
// whose cluster has the igloos' backups but none of their containers. Each
// igloo's newest backup becomes its archive, and the provisioner restores it as
// it resumes an archived igloo: placed, sized, behind its firewall, and waiting
// for capacity in the admission queue. iglu-admin dr drives this. At home the
// page Backups does, for igloos that Proxmox does not have (home spec §49.4).

// returnDays is how long an igloo waits for its turn before its owner has to
// resume it.
const returnDays = 7

// SiteIgloo is an igloo as the recovery finds it.
type SiteIgloo struct {
	ID          pgtype.UUID
	Name, Owner string
	Status      string
	// Ran: it was running, or on its way there, so it is started again.
	Ran bool
	// Priority: its owner is in one of capacity.priority_groups.
	Priority bool
	Active   time.Time
	// Backup is the one it comes back from; without one, Why says what keeps it
	// from coming back. Both are empty for one that needs nothing.
	Backup *Backup
	Why    string
	via    string // the node the backup was read through
}

// containerMissing is the error Recover gives an igloo without its container.
const containerMissing = "container missing"

// SiteIgloos says what would become of every igloo on the cluster Iglu points
// at now, in the order they come back: priority groups first, then the most
// recently used. An igloo whose container is on this cluster needs nothing, so
// at the site it came from this changes nothing.
func (s *Service) SiteIgloos(ctx context.Context) ([]SiteIgloo, error) {
	return s.siteIgloos(ctx, false)
}

// siteIgloos is SiteIgloos. With anyStorage, a storage that the cluster does
// not have is one without backups, and not an error.
func (s *Service) siteIgloos(ctx context.Context, anyStorage bool) ([]SiteIgloo, error) {
	guests, err := s.pve.Resources(ctx, "vm")
	if err != nil {
		return nil, err
	}
	here := map[int]proxmox.Resource{}
	for _, g := range guests {
		here[g.VMID] = g
	}
	storage, archive := "", ""
	if s.Settings != nil {
		if err := errors.Join(s.Settings.Decode("backup.storage", &storage), s.Settings.Decode("saving.archive_storage", &archive)); err != nil {
			return nil, err
		}
	}
	unread := func(err error) bool { return err != nil && (!anyStorage || !errors.Is(err, errNoStorage)) }
	backups, via, err := s.backupsOn(ctx, storage)
	if unread(err) {
		return nil, err
	}
	archives, _, err := s.backupsOn(ctx, archive)
	if unread(err) {
		return nil, err
	}
	there := map[string]bool{}
	for _, b := range slices.Concat(backups, archives) {
		there[b.Volid] = true
	}
	q := store.New(s.pool)
	rows, err := q.SiteIgloos(ctx)
	if err != nil {
		return nil, err
	}
	first := map[pgtype.UUID]bool{}
	out := make([]SiteIgloo, 0, len(rows))
	for _, r := range rows {
		if _, known := first[r.OwnerID]; !known {
			p, err := s.priority(ctx, q, r.OwnerID)
			if err != nil {
				return nil, err
			}
			first[r.OwnerID] = p > 0
		}
		ig := SiteIgloo{ID: r.ID, Name: r.Name, Owner: r.OwnerName, Status: r.Status, Priority: first[r.OwnerID], Active: r.LastActiveAt.Time}
		switch vmid := int(r.Vmid.Int32); {
		case r.ArchivedAt.Valid:
			if !there[r.ArchiveRef] {
				ig.Why = "its archive " + r.ArchiveRef + " is not on this cluster"
			}
		case here[vmid].VMID == vmid && tagged(here[vmid].Tags):
		case here[vmid].VMID == vmid:
			ig.Why = fmt.Sprintf("container id %d belongs to something else on this cluster", vmid)
		case r.Status == "quarantined":
			ig.Why = "it is quarantined, and its disk, the evidence, is at the site it was on"
		default:
			ig.Ran = r.Status == "error" && r.Error == containerMissing || !slices.Contains([]string{"error", "stopped", "stopping", "saved", "saving"}, r.Status) || r.WaitAction.Valid
			ig.Why = "it has no backup on this cluster"
			for _, b := range backups { // newest first
				if b.VMID != vmid || b.Time.Before(r.VmidAt.Time) {
					continue
				}
				if b.Verification == "failed" {
					ig.Why = "the check of its backup on this cluster failed"
					continue
				}
				ig.Backup, ig.via, ig.Why = &b, via, ""
				break
			}
		}
		out = append(out, ig)
	}
	// The query has them by last use.
	slices.SortStableFunc(out, func(a, b SiteIgloo) int { return cmp.Compare(boolRank(b.Priority), boolRank(a.Priority)) })
	return out, nil
}

// Lost is SiteIgloos for a home, on a server that runs: without the igloos that
// need nothing, and those that it works on, which may have no container yet. The
// Proxmox server may be a new one, whose storages have other names.
func (s *Service) Lost(ctx context.Context) ([]SiteIgloo, error) {
	list, err := s.siteIgloos(ctx, true)
	return slices.DeleteFunc(list, func(ig SiteIgloo) bool {
		return ig.Backup == nil && ig.Why == "" || ig.Status != "archived" && !slices.Contains(recoverable, ig.Status)
	}), err
}

var errNoStorage = errors.New("no node of this cluster has the storage")

// backupsOn lists every backup on storage, newest first, and names the node
// they were read through: the first of those with the storage that answers.
func (s *Service) backupsOn(ctx context.Context, storage string) ([]Backup, string, error) {
	if storage == "" {
		return nil, "", nil
	}
	all, err := s.pve.Resources(ctx, "storage")
	if err != nil {
		return nil, "", err
	}
	err = fmt.Errorf("%w %s", errNoStorage, storage)
	for _, r := range all {
		if r.Storage != storage {
			continue
		}
		var out []Backup
		if out, err = s.pve.Backups(ctx, r.Node, storage, 0); err == nil {
			slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
			return out, r.Node, nil
		}
		err = fmt.Errorf("%s could not be read through %s: %w", storage, r.Node, err)
	}
	return nil, "", err
}

// BringBack has the igloos of SiteIgloos that have a backup come back from it.
// Those that ran, or with all every one, start in the order given; the rest
// wait in the archive for their owners. It returns how many of each.
func (s *Service) BringBack(ctx context.Context, igloos []SiteIgloo, all bool, by audit.Event) (started, resting int, err error) {
	for i, ig := range igloos {
		if ig.Backup == nil {
			continue
		}
		start := ig.Ran || all
		taken := ig.Backup.Time.UTC().Format("2 January 2006 15:04") + " UTC"
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			q := store.New(tx)
			n, err := q.StandInBackup(ctx, store.StandInBackupParams{ID: ig.ID, Was: ig.Status, Volid: ig.Backup.Volid, Node: ig.via, Bytes: ig.Backup.Size})
			if err != nil {
				return err
			}
			if n == 0 {
				return errors.New("it changed meanwhile; is an Iglu server running?")
			}
			if err := q.ForgetContainer(ctx, ig.ID); err != nil {
				return err
			}
			if start {
				if err := q.QueueReturn(ctx, store.QueueReturnParams{ID: ig.ID, Place: float64(i), Priority: int16(boolRank(ig.Priority)), Days: returnDays, //nolint:gosec // G115: 0 or 1
					Reason: "Waiting for its turn to come back from its backup of " + taken + "."}); err != nil {
					return err
				}
			}
			if err := event(ctx, q, ig.ID, "moved", map[string]any{"what": "where it was lost, as its backup of " + taken, "backup": ig.Backup.Volid}); err != nil {
				return err
			}
			ev := by
			ev.Action, ev.TargetType, ev.TargetID, ev.Outcome = "igloo.site_recovery", "igloo", ig.ID.String(), audit.Success
			ev.Details = map[string]any{"backup": ig.Backup.Volid, "taken": ig.Backup.Time, "was": ig.Status, "starts": start}
			for k, v := range by.Details {
				ev.Details[k] = v
			}
			return s.audit.Record(ctx, tx, ev)
		})
		if err == nil {
			err = network.Release(ctx, s.pool, ig.ID)
		}
		if err != nil {
			return started, resting, fmt.Errorf("%s (%s): %w", ig.Name, ig.ID, err)
		}
		how := "It starts by itself when its turn comes."
		if start {
			started++
		} else {
			resting++
			how = "Resume it when you need it."
		}
		s.tell(ctx, ig.ID, func(name string) notify.Notice {
			return notify.Notice{Kind: notify.IglooMoved, Severity: "warning", Title: name + " comes back from a backup",
				Body: "This igloo was lost, and comes back as it was on " + taken + ": later changes and its save points are lost, unless they were pushed to a repository. " + how}
		})
	}
	return started, resting, nil
}

func numberTaken(vmid int) error {
	return fmt.Errorf("container id %d is taken on this cluster, and this igloo's backups are filed under it", vmid)
}

// takeVMID gives an igloo back the container id its backups are filed under.
func (s *Service) takeVMID(ctx context.Context, id pgtype.UUID, vmid int, guests []proxmox.Resource) error {
	if slices.ContainsFunc(guests, func(g proxmox.Resource) bool { return g.VMID == vmid }) {
		return numberTaken(vmid)
	}
	n, err := store.New(s.pool).SetIglooVMID(ctx, store.SetIglooVMIDParams{ID: id, Vmid: int32(vmid)}) //nolint:gosec // G115: it was an igloo's before
	if err == nil && n == 0 {
		err = fmt.Errorf("igloo %s already has a container id, or does not exist", id.String())
	}
	return err
}

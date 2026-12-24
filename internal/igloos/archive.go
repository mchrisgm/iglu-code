package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Cold archive (spec §12.8). An igloo saved for saving.archive_after_days is
// backed up to saving.archive_storage and its container removed; Start brings
// it back in a new container, and it is deleted after
// saving.archive_retention_days. While archived_at is set the backup is the
// igloo, so whatever fails from then on leaves it archived and nothing lost.
const (
	// ArchiveEvery is how often TendArchive runs.
	ArchiveEvery = time.Minute
	// longTask is the most that one backup or restore of a whole disk takes.
	longTask = 4 * time.Hour
	// lastCall is how long before an igloo is archived, or its archive
	// deleted, its owner is told at the latest; firstCall is the earlier
	// warning of a deletion.
	lastCall  = 3 * 24 * time.Hour
	firstCall = 14 * 24 * time.Hour
)

// ArchiveStorage is saving.archive_storage; empty when nothing is archived.
func (s *Service) ArchiveStorage() (string, error) {
	storage := ""
	if s.Settings == nil {
		return "", nil
	}
	return storage, s.Settings.Decode("saving.archive_storage", &storage)
}

// archiveDays are how long an owner's igloo stays saved before it is archived
// and how long its archive is kept; 0 is for ever.
func (s *Service) archiveDays(ctx context.Context, owner pgtype.UUID) (after, keep int, err error) {
	if s.Entitlements == nil {
		return 0, 0, nil
	}
	ents, err := s.Entitlements.For(ctx, owner.String())
	if err != nil {
		return 0, 0, err
	}
	_ = json.Unmarshal(ents["saving.archive_after_days"].Value, &after) // missing is never
	_ = json.Unmarshal(ents["saving.archive_retention_days"].Value, &keep)
	return after, keep, nil
}

// follow waits for a Proxmox task that may outlast one Wait, such as the
// backup of a whole disk, and restarts the igloo's stuck timer as it goes.
func (s *Service) follow(ctx context.Context, id pgtype.UUID, status, detail, upid string) error {
	return s.waitLong(ctx, upid, func() error {
		return store.New(s.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: id, Status: status, Detail: detail})
	})
}

// waitLong waits up to longTask for a Proxmox task, and calls each now and then.
func (s *Service) waitLong(ctx context.Context, upid string, each func() error) error {
	ctx, done := context.WithTimeout(ctx, longTask)
	defer done()
	for {
		err := s.pve.Wait(ctx, upid)
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			return err
		}
		if err := each(); err != nil {
			return err
		}
	}
}

// backUp makes one backup of a stopped igloo's disk on storage, marked with
// note, and returns it. The igloo stays in the status it has. A backup with
// the same note is what an earlier try left behind, and goes first.
func (s *Service) backUp(ctx context.Context, ig Igloo, storage, note string) (Backup, error) {
	if err := s.dropMarked(ctx, ig, storage, note); err != nil {
		return Backup{}, err
	}
	vmid := int(ig.Vmid.Int32)
	upid, err := s.pve.Backup(ctx, proxmox.BackupRequest{Node: ig.Node, VMID: vmid, Storage: storage, Mode: "stop", Exclude: backupExcludes, Notes: note})
	if err == nil {
		err = s.follow(ctx, ig.ID, ig.Status, ig.StatusDetail, upid)
	}
	if err != nil {
		return Backup{}, fmt.Errorf("the disk could not be backed up: %w", err)
	}
	made, err := s.pve.Backups(ctx, ig.Node, storage, vmid)
	if err != nil {
		return Backup{}, fmt.Errorf("the backup could not be looked up: %w", err)
	}
	for _, b := range made {
		if strings.Contains(b.Notes, note) && b.Size > 0 {
			return b, nil
		}
	}
	return Backup{}, errors.New("the backup is not on " + storage + " after it was made")
}

// dropMarked removes the igloo's backups on storage that carry note.
func (s *Service) dropMarked(ctx context.Context, ig Igloo, storage, note string) error {
	all, err := s.pve.Backups(ctx, ig.Node, storage, int(ig.Vmid.Int32))
	if err != nil {
		return fmt.Errorf("%s could not be read: %w", storage, err)
	}
	for _, b := range all {
		if !strings.Contains(b.Notes, note) {
			continue
		}
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteBackup(ctx, ig.Node, storage, b.Volid) }); err != nil {
			return fmt.Errorf("an unfinished backup could not be removed: %w", err)
		}
	}
	return nil
}

// archiveNote marks an igloo's archive among the backups on its storage.
func archiveNote(ig Igloo) string { return "Iglu archive of igloo " + ig.ID.String() }

// archiving moves a saved igloo to storage: a backup of its disk is made
// there, then its container goes, with its save points and other backups.
func (s *Service) archiving(storage string) *action {
	a := &action{
		name: "archive", from: []string{"saved"}, to: "saving", detail: "Moving to the archive", done: "archived",
		details: map[string]any{"storage": storage}, limit: longTask + time.Hour, unattended: true,
	}
	a.check = func(ctx context.Context, ig Igloo) error {
		points, err := s.SavePoints(ctx, ig)
		if err != nil {
			return err
		}
		lost := []string{}
		for _, p := range points {
			if p.evidence() {
				return &Refusal{"kept", "Archiving this igloo would delete " + p.Name + ", which Iglu keeps."}
			}
			lost = append(lost, p.Name)
		}
		a.details["discarded"] = lost // never silent (spec §12.8)
		return s.unawaited(ctx, ig)
	}
	a.still = keptByHold
	a.work = func(ctx context.Context, ig Igloo, _ string) error {
		if err := s.stopIfRunning(ctx, ig); err != nil {
			return intact("saved", err)
		}
		b, err := s.backUp(ctx, ig, storage, archiveNote(ig))
		if err != nil {
			return intact("saved", err)
		}
		if err := s.unawaited(ctx, ig); err != nil { // the backup took a while
			return intact("saved", errors.Join(err, s.dropMarked(ctx, ig, storage, archiveNote(ig))))
		}
		n, err := store.New(s.pool).RecordArchive(ctx, store.RecordArchiveParams{ID: ig.ID, ArchiveRef: b.Volid, ArchiveBytes: b.Size})
		if err != nil {
			// It may be recorded all the same, so the backup stays, and the
			// record says whether the igloo is saved or archived.
			return fmt.Errorf("the archive could not be recorded: %w", err)
		}
		if n == 0 { // on legal hold or cut off by now, which its owner is not told
			return intact("saved", errors.Join(errors.New("the igloo changed while it was backed up, so it stays saved"), s.dropMarked(ctx, ig, storage, archiveNote(ig))))
		}
		return s.shed(ctx, ig.ID)
	}
	return a
}

// unawaited refuses to archive an igloo while another is to be copied from it
// or restored from one of its backups, which would go.
func (s *Service) unawaited(ctx context.Context, ig Igloo) error {
	if awaited, err := s.awaited(ctx, ig); err != nil || !awaited {
		return err
	}
	return &Refusal{"in_use", "Another igloo is waiting to be made from this one or from one of its backups."}
}

// keptByHold refuses, under the igloo's row lock, what a legal hold, a
// network cut or a resume waiting for capacity has overtaken.
func keptByHold(ctx context.Context, q *store.Queries, ig Igloo) error {
	if ig, err := q.IglooByID(ctx, ig.ID); err != nil {
		return err
	} else if ig.WaitAction.Valid {
		return &Refusal{"kept", "This igloo is about to resume."}
	}
	return kept(ctx, q, ig)
}

// shed removes the container of an igloo that is its archive: the one it was
// archived from, or what a failed resume left. Its address and what else was
// that container's go with it.
func (s *Service) shed(ctx context.Context, id pgtype.UUID) error {
	ig, err := store.New(s.pool).IglooByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.expendable(ctx, ig); err != nil {
		return err
	}
	if err := store.New(s.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: ig.ID, Status: ig.Status, Detail: "Removing it from the cluster"}); err != nil {
		return err
	}
	if err := s.removeContainer(ctx, ig, s.shutDown); err != nil {
		return err
	}
	if err := network.Release(ctx, s.pool, ig.ID); err != nil {
		return err
	}
	return store.New(s.pool).ForgetContainer(ctx, ig.ID)
}

// expendable is an error while an archived igloo's container must stay: it is
// evidence, or the archive that replaces it was not seen on its storage. The
// owner may read the reason, so it does not mention a legal hold.
func (s *Service) expendable(ctx context.Context, ig Igloo) error {
	guests, err := s.pve.Resources(ctx, "vm")
	if err != nil {
		return err
	}
	i := slices.IndexFunc(guests, func(g proxmox.Resource) bool { return ig.Vmid.Valid && g.VMID == int(ig.Vmid.Int32) })
	if i < 0 {
		return nil // gone already
	}
	// At another site its number may be somebody else's; what a restore leaves
	// has the tags the igloo had.
	if ig.ArchiveIsBackup && !tagged(guests[i].Tags) {
		return numberTaken(guests[i].VMID)
	}
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return err
	}
	if ig.LegalHold || ig.NetworkCutAt.Valid || slices.ContainsFunc(points, SavePoint.evidence) {
		return errors.New("a container of this igloo has to be kept, so it cannot leave the archive; ask an administrator")
	}
	node, storage, err := s.archiveVia(ctx, ig)
	if err != nil {
		return err
	}
	there, err := s.pve.Backups(ctx, node, storage, int(ig.ArchiveVmid.Int32))
	if err != nil {
		return fmt.Errorf("%s could not be read: %w", storage, err)
	}
	if !slices.ContainsFunc(there, func(b Backup) bool { return b.Volid == ig.ArchiveRef }) {
		return errors.New("the archive is not on " + storage + ", so its container stays")
	}
	return nil
}

// restoring takes an archived igloo to the provisioner, which restores it
// into a new container (spec §12.8, Resume).
func (s *Service) restoring() *action {
	return &action{name: "start", from: []string{"archived"}, to: "queued", check: s.startable}
}

// archiveOn is the storage an archive is on: the first part of its volume id.
func archiveOn(ref string) string {
	storage, _, _ := strings.Cut(ref, ":")
	return storage
}

// archiveVia is the storage an igloo's archive is on and the node to reach it
// through: the one it was made on or, when that is down or gone, another that
// the storage is shared with.
func (s *Service) archiveVia(ctx context.Context, ig Igloo) (node, storage string, err error) {
	node, storage = ig.ArchiveNode.String, archiveOn(ig.ArchiveRef)
	nodes, err := store.New(s.pool).CapacityNodes(ctx)
	if err != nil {
		return "", "", err
	}
	for _, n := range nodes {
		if n.Online && n.Node == ig.ArchiveNode.String {
			return n.Node, storage, nil
		}
		if n.Online && slices.Contains(n.SharedStorageIds, storage) {
			node = n.Node
		}
	}
	return node, storage, nil
}

// removeArchive deletes an igloo's archive from its storage.
func (s *Service) removeArchive(ctx context.Context, ig Igloo) error {
	node, storage, err := s.archiveVia(ctx, ig)
	if err != nil {
		return err
	}
	err = s.task(ctx, func() (string, error) { return s.pve.DeleteBackup(ctx, node, storage, ig.ArchiveRef) })
	if err == nil {
		return nil
	}
	// Someone may have removed it already: then it is not listed. A token that
	// may not remove it does not see it either, so that is no proof.
	var no *proxmox.Error
	if !errors.As(err, &no) || no.Kind != proxmox.Denied {
		left, listErr := s.pve.Backups(ctx, node, storage, int(ig.ArchiveVmid.Int32))
		if listErr == nil && !slices.ContainsFunc(left, func(b Backup) bool { return b.Volid == ig.ArchiveRef }) {
			return nil
		}
	}
	return fmt.Errorf("the archive could not be removed: %w", err)
}

// ArchiveEnds is when an archived igloo is deleted (spec §12.8); false when
// its archive is kept.
func (s *Service) ArchiveEnds(ctx context.Context, ig Igloo) (time.Time, bool, error) {
	if ig.Status != "archived" || ig.LegalHold {
		return time.Time{}, false, nil
	}
	_, keep, err := s.archiveDays(ctx, ig.OwnerID)
	if err != nil || keep == 0 {
		return time.Time{}, false, err
	}
	if held, err := store.New(s.pool).JobsOnHold(ctx, ig.ID); err != nil || held {
		return time.Time{}, false, err
	}
	_, ends := s.archiveEnds(ig, keep)
	return ends, true, nil
}

// archiveEnds is the day an archive has been kept for keep days, and when it
// is deleted: then, but not until lastCall after its owner was warned of it.
func (s *Service) archiveEnds(ig Igloo, keep int) (due, ends time.Time) {
	due = ig.ArchivedAt.Time.AddDate(0, 0, keep)
	warned := s.Now()
	if ig.ArchiveNotice == lastNotice(due) {
		warned = ig.ArchiveNoticeAt.Time
	}
	if ends = warned.Add(lastCall); ends.Before(due) {
		ends = due
	}
	return due, ends
}

// archiveDue begins the notice (igloos.archive_notice) that an igloo moves to
// the archive.
const archiveDue = "archive:"

func lastNotice(due time.Time) string { return "last:" + due.UTC().Format(time.RFC3339) }

// warn tells the owner something about the igloo once for each key.
func (s *Service) warn(ctx context.Context, ig Igloo, key, title, body string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := store.New(tx).NoteArchiveNotice(ctx, store.NoteArchiveNoticeParams{ID: ig.ID, Notice: key})
		if err != nil || n == 0 || s.Notices == nil || key == "" {
			return err
		}
		_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooArchive, Severity: "warning", Title: title, Body: body, Link: "/?igloo=" + ig.ID.String(),
		})
		return err
	})
}

// archiveKey names the advisory lock that lets one Iglu instance look after
// the archive at a time: "archive ".
const archiveKey int64 = 0x6172636869766520

// TendArchive is one pass over igloos that are saved or archived (spec
// §12.8): it warns their owners, moves what is due to the archive one igloo at
// a time, deletes archives past their retention, and removes what a resume
// left behind. A failure is the admins' to see, and the next pass goes on.
func (s *Service) TendArchive(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", archiveKey).Scan(&mine); err != nil || !mine {
			return err
		}
		return errors.Join(s.tendArchives(ctx), s.tendSaved(ctx))
	})
}

func (s *Service) tendArchives(ctx context.Context) error {
	q := store.New(s.pool)
	all, err := q.Archives(ctx)
	if err != nil {
		return err
	}
	for _, ig := range all {
		if err := s.tendArchive(ctx, q, ig); err != nil {
			slog.ErrorContext(ctx, "an igloo's archive was not looked after", "event", "archive.tend_failed", "igloo_id", ig.ID.String(), "error", err.Error())
		}
	}
	return nil
}

func (s *Service) tendArchive(ctx context.Context, q *store.Queries, ig Igloo) error {
	now := s.Now()
	switch {
	case ig.LegalHold:
		// The warnings start over once the hold is lifted.
		return s.warn(ctx, ig, "", "", "")
	case !ig.ArchivedAt.Valid: // it runs again, so its archive has done its work
		if !ig.ArchiveIsBackup {
			if err := s.removeArchive(ctx, ig); err != nil {
				s.archiveFailed(ctx, ig, err.Error())
				return err
			}
		}
		return q.ForgetArchive(ctx, store.ForgetArchiveParams{ID: ig.ID, ArchiveRef: ig.ArchiveRef})
	case ig.WaitAction.Valid || ig.StatusAt.Time.After(now.Add(-time.Hour)):
		return nil // about to resume, or something failed just now
	case ig.Vmid.Valid:
		_, err := s.act(ctx, ig.ID.String(), audit.Event{}, &action{
			name: "archive_tidy", from: []string{"archived"}, to: "saving", detail: "Removing what a failed resume left", done: "archived",
			unattended: true, still: keptByHold,
			work: func(ctx context.Context, ig Igloo, _ string) error { return s.shed(ctx, ig.ID) },
		})
		return err
	}
	_, keep, err := s.archiveDays(ctx, ig.OwnerID)
	if err != nil || keep == 0 {
		return err
	}
	if held, err := q.JobsOnHold(ctx, ig.ID); err != nil {
		return err
	} else if held {
		return s.warn(ctx, ig, "", "", "") // as with a hold of its own
	}
	due, ends := s.archiveEnds(ig, keep)
	day := ends.UTC().Format("2 January 2006")
	body := "Resume it before then to keep its files. Once its archive is deleted they cannot be brought back."
	if over, err := s.over(ig); err != nil {
		return err
	} else if over {
		body = "Its lifetime is over, so it cannot resume. If you still need its files, ask an administrator before then: once its archive is deleted they cannot be brought back."
	}
	switch {
	case due.After(now.Add(firstCall)):
		return nil
	case due.After(now.Add(lastCall)):
		return s.warn(ctx, ig, "first:"+due.UTC().Format(time.RFC3339), ig.Name+" is deleted on "+day, body)
	case ig.ArchiveNotice != lastNotice(due):
		return s.warn(ctx, ig, lastNotice(due), ig.Name+" is deleted on "+day, body)
	case ends.After(now):
		return nil
	}
	a := s.deletion()
	a.from, a.unattended = []string{"archived"}, true
	a.still = func(ctx context.Context, q *store.Queries, ig Igloo) error {
		if now, err := q.IglooByID(ctx, ig.ID); err != nil {
			return err
		} else if now.ArchiveNotice != lastNotice(due) {
			return &Refusal{"kept", "Its owner is to be warned again."} // a resume ended just now
		}
		return cmp.Or(keptByHold(ctx, q, ig), keptJobs(ctx, q, ig))
	}
	_, err = s.act(ctx, ig.ID.String(), audit.Event{Details: map[string]any{"reason": fmt.Sprintf("its archive was kept for %d days", keep)}}, a)
	return err
}

func (s *Service) tendSaved(ctx context.Context) error {
	storage, err := s.ArchiveStorage()
	if err != nil || storage == "" {
		return err
	}
	q := store.New(s.pool)
	busy, err := q.Archiving(ctx, []string{copyingTo, transferringTo, exportingAs})
	if err != nil {
		return err
	}
	all, err := q.ArchiveCandidates(ctx)
	if err != nil {
		return err
	}
	now := s.Now()
	for _, ig := range all {
		if ig.LegalHold {
			if err := s.warn(ctx, ig, "", "", ""); err != nil {
				return err
			}
			continue
		}
		after, _, err := s.archiveDays(ctx, ig.OwnerID)
		if err != nil {
			return err
		}
		days := time.Duration(after) * 24 * time.Hour
		due, notice := ig.SavedAt.Time.Add(days), min(lastCall, days)
		key := archiveDue + due.UTC().Format(time.RFC3339)
		switch {
		case after == 0 || due.After(now.Add(notice)):
			continue
		case ig.ArchiveNotice != key:
			if due.Before(now.Add(notice)) {
				due = now.Add(notice)
			}
			body := "It has been saved since " + ig.SavedAt.Time.UTC().Format("2 January 2006") + ". Its files are kept, but its save points and earlier backups are not"
			if over, err := s.over(ig); err != nil {
				return err
			} else if over {
				body += "."
			} else {
				body += ", and resuming it then takes a few minutes. Resume it before then to keep it as it is."
			}
			if err := s.warn(ctx, ig, key, ig.Name+" moves to the archive on "+due.UTC().Format("2 January 2006"), body); err != nil {
				return err
			}
			continue
		case due.After(now) || ig.ArchiveNoticeAt.Time.After(now.Add(-notice)) || busy > 0 || ig.StatusAt.Time.After(now.Add(-24*time.Hour)):
			continue // not yet, one at a time, and a failed one waits a day
		}
		_, err = s.act(ctx, ig.ID.String(), audit.Event{Details: map[string]any{"reason": fmt.Sprintf("saved for %d days", after)}}, s.archiving(storage))
		var no *Refusal
		var moved *Busy
		switch {
		case err == nil:
			busy++
		case !errors.As(err, &no) && !errors.As(err, &moved):
			slog.ErrorContext(ctx, "an igloo was not archived", "event", "archive.start_failed", "igloo_id", ig.ID.String(), "error", err.Error())
		}
	}
	return nil
}

// archiveFailed tells the admins, once a day for each igloo, what Iglu could
// not do with an archive.
func (s *Service) archiveFailed(ctx context.Context, ig Igloo, reason string) {
	s.alert(ctx, "archive/failed:"+ig.ID.String()+":"+s.Now().UTC().Format("2006-01-02"), notify.Notice{
		Kind: notify.ArchiveFailed, Severity: "warning", Title: "The archive has a problem with " + ig.Name,
		Body: reason + ". The igloo's files are safe, and Iglu tries again by itself. Check the archive storage.",
	})
}

// Age lets days pass for an igloo and looks after the archive again, for mock
// mode (spec §30).
func (s *Service) Age(ctx context.Context, ig Igloo, days int) error {
	if err := store.New(s.pool).AgeIgloo(ctx, store.AgeIglooParams{ID: ig.ID, Days: int32(days)}); err != nil { //nolint:gosec // G115: at most 3650
		return err
	}
	return s.TendArchive(ctx)
}

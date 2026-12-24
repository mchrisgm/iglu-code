package igloos

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const coldStorage = "cold"

// savedFor builds an igloo that has been saved for days, on a cluster that
// archives to coldStorage after 14 days and keeps archives for 90.
func (f *fixture) savedFor(t *testing.T, d *dialled, days int) pgtype.UUID {
	t.Helper()
	f.fake.AddBackupStorage(coldStorage, true)
	id := f.built(t, d)
	f.Notices = notify.New(f.pool)
	f.Settings = settingsMap{"saving.archive_storage": coldStorage}
	f.Entitlements = ents{"saving.archive_after_days": "14", "saving.archive_retention_days": "90"}
	if _, err := f.Finish(context.Background(), id.String(), Finish{Keep: 3}, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	f.exec(t, "UPDATE igloos SET saved_at = now() - make_interval(days => $2), status_at = now() - make_interval(days => $2) WHERE id = $1", id, days)
	return id
}

// warnedAgo makes the last archive warning d old.
func (f *fixture) warnedAgo(t *testing.T, id pgtype.UUID, d time.Duration) {
	t.Helper()
	f.exec(t, "UPDATE igloos SET archive_notice_at = now() - make_interval(secs => $2) WHERE id = $1", id, d.Seconds())
}

func (f *fixture) tend(t *testing.T) {
	t.Helper()
	if err := f.TendArchive(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
}

func (f *fixture) get(t *testing.T, id pgtype.UUID) Igloo {
	t.Helper()
	ig, err := f.Get(context.Background(), id.String())
	if err != nil {
		t.Fatal(err)
	}
	return ig
}

func (f *fixture) cold(t *testing.T) []Backup {
	t.Helper()
	all, err := f.fake.Backups(context.Background(), proxmox.FakeNode, coldStorage, 0)
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// archived is an igloo moved to the archive.
func (f *fixture) archived(t *testing.T, d *dialled) pgtype.UUID {
	t.Helper()
	id := f.savedFor(t, d, 20)
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	if status, reason := f.statusOf(t, id); status != "archived" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	return id
}

func TestASavedIglooIsArchivedAndComesBackInANewContainer(t *testing.T) {
	bothKinds(t, testASavedIglooIsArchivedAndComesBackInANewContainer)
}

func testASavedIglooIsArchivedAndComesBackInANewContainer(t *testing.T, f *fixture) {
	ctx := context.Background()
	d := &dialled{}
	id := f.savedFor(t, d, 20)
	vmid, was := f.vmidOf(t, id), f.get(t, id)

	// Its owner is told three days before, however long ago it was due.
	f.tend(t)
	f.tend(t)
	soon := time.Now().UTC().Add(72 * time.Hour).Format("2 January 2006")
	if got := f.told(t, notify.IglooArchive); len(got) != 1 || !strings.HasPrefix(got[0], was.Name+" moves to the archive on "+soon) {
		t.Fatalf("warnings %q", got)
	}
	f.warnedAgo(t, id, 71*time.Hour)
	f.tend(t)
	if status, _ := f.statusOf(t, id); status != "saved" {
		t.Fatalf("%s within three days of the warning", status)
	}

	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	ig := f.get(t, id)
	if ig.Status != "archived" || ig.Vmid.Valid || ig.Ip != nil || !ig.ArchivedAt.Valid || ig.ArchiveBytes == 0 {
		t.Fatalf("after archiving: %s (%s), vmid %v, ip %v, archive %d bytes", ig.Status, ig.Error, ig.Vmid, ig.Ip, ig.ArchiveBytes)
	}
	if _, ok := f.fake.Container(vmid); ok {
		t.Error("the container is still there")
	}
	made := f.cold(t)
	if len(made) != 1 || made[0].Volid != ig.ArchiveRef || !strings.Contains(made[0].Notes, id.String()) {
		t.Fatalf("on the archive storage: %+v, recorded %q", made, ig.ArchiveRef)
	}
	if n := f.audits(t, "igloo.archive", audit.Success); n != 1 {
		t.Errorf("%d igloo.archive records", n)
	}
	var lost bool
	if err := f.pool.QueryRow(ctx, "SELECT details_json->'discarded' ? 'base' FROM audit_events WHERE action = 'igloo.archive'").Scan(&lost); err != nil || !lost {
		t.Errorf("the save points that went are not in the audit log (%v)", err)
	}

	// Resume: a new container, the old address, the same files.
	f.exec(t, "UPDATE ip_allocations SET released_at = now() - interval '1 day' WHERE released_at IS NOT NULL")
	if ig, err := f.Start(ctx, id.String(), audit.Event{}); err != nil || ig.Status != "queued" {
		t.Fatalf("Start = %s, %v", ig.Status, err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	ig = f.get(t, id)
	if ig.Status != "starting" || int(ig.Vmid.Int32) == vmid || ig.Ip == nil || *ig.Ip != *was.Ip {
		t.Fatalf("after the restore: %s (%s), container %v (was %d), address %v (was %v)", ig.Status, ig.Error, ig.Vmid, vmid, ig.Ip, was.Ip)
	}
	disk := map[bool]string{false: "10G", true: "20G"}[f.vm] // as large as its template's at least
	if c, _ := f.fake.Container(int(ig.Vmid.Int32)); c.Status != "running" || c.Disks[proxmox.SystemDisk(f.vm)] != disk || c.Config.Get(nameKey(f.vm)) != "iglu-"+was.Name || c.VM != f.vm {
		t.Errorf("container %+v", c)
	}
	steps := f.events(t, id, "provision.step")
	if !slices.ContainsFunc(steps, func(e map[string]any) bool { return e["step"] == "restore" }) {
		t.Errorf("steps %v", steps)
	}
	if _, err := f.Enrol(ctx, Enrolment{Source: *ig.Ip, MAC: was.Mac.String(), Key: testKey, BuildID: testBuild, CertSHA256: testCertPin}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	ig = f.get(t, id)
	if ig.Status != "running" || ig.ArchivedAt.Valid || ig.SavedAt.Valid {
		t.Fatalf("at the end: %s (%s), archived %v, saved %v", ig.Status, ig.Error, ig.ArchivedAt, ig.SavedAt)
	}
	if got := f.told(t, notify.IglooReady); len(got) != 1 || !strings.HasPrefix(got[0], was.Name+" is back|") {
		t.Errorf("told %q", got)
	}

	// The archive has done its work.
	f.tend(t)
	if ig = f.get(t, id); ig.ArchiveRef != "" || ig.ArchiveVmid.Valid || ig.ArchiveBytes != 0 || len(f.cold(t)) != 0 {
		t.Errorf("the archive stays: %q, %d bytes, %+v", ig.ArchiveRef, ig.ArchiveBytes, f.cold(t))
	}
}

// broken is a Proxmox whose backups, restores or container deletions fail.
type broken struct {
	*proxmox.Fake
	backup, restore, remove error
}

func (b *broken) Backup(ctx context.Context, req proxmox.BackupRequest) (string, error) {
	if b.backup != nil {
		return "", b.backup
	}
	return b.Fake.Backup(ctx, req)
}

func (b *broken) Restore(ctx context.Context, req proxmox.RestoreRequest) (string, error) {
	if b.restore != nil {
		return "", b.restore
	}
	return b.Fake.Restore(ctx, req)
}

func (b *broken) Delete(ctx context.Context, node string, vmid int) (string, error) {
	if b.remove != nil {
		return "", b.remove
	}
	return b.Fake.Delete(ctx, node, vmid)
}

// A resumed igloo has a container number that others had before it.
func TestAResumedIglooHasNoBackupsFromBeforeItsResume(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	f.exec(t, "UPDATE igloos SET created_at = now() - interval '60 days' WHERE id = $1", id)
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs").Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.fake.AddBackupStorage("pbs", true)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	f.Entitlements = ents{"backup.schedule": `"daily"`}
	f.fake.BackUp(f.vmidOf(t, id), "pbs", time.Now().Add(-time.Hour)) // whoever had the number then

	if got, err := f.Backups(ctx, f.get(t, id)); err != nil || len(got) != 0 {
		t.Errorf("backups %+v, %v", got, err)
	}
	if cov, err := f.BackupCoverage(ctx); err != nil || len(cov.Igloos) != 1 || cov.Igloos[0].Count != 0 {
		t.Errorf("coverage %+v, %v", cov, err)
	}
	// Nor has it gone 60 days without one (spec §17.2).
	if err := f.MeasureBackups(ctx); err != nil {
		t.Fatal(err)
	}
	if age := time.Since(f.OldestBackup()); age > time.Hour {
		t.Errorf("without a backup for %s", age)
	}
}

func TestAFailedArchivingLeavesTheIglooSavedAndTellsTheAdmins(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.savedFor(t, &dialled{}, 20)
	var admin string
	if err := f.pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Ada') RETURNING id::text`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	f.Admins = func(context.Context) ([]string, error) { return []string{admin}, nil }
	pve := &broken{Fake: f.fake, backup: errors.New("storage 'cold' is full")}
	f.pve = pve
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)

	ig := f.get(t, id)
	if ig.Status != "saved" || ig.ArchivedAt.Valid || !ig.SavedAt.Valid {
		t.Fatalf("%s (%s), archived %v", ig.Status, ig.Error, ig.ArchivedAt)
	}
	if got := f.events(t, id, "action.failed"); len(got) != 1 || !strings.Contains(got[0]["error"].(string), "is full") {
		t.Errorf("failures on its timeline: %v", got)
	}
	var alerts int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = $2", admin, notify.ArchiveFailed).Scan(&alerts); err != nil || alerts != 1 {
		t.Errorf("%d alerts, %v", alerts, err)
	}
	if got := f.told(t, notify.IglooError); len(got) != 0 {
		t.Errorf("the owner was told of what they did not ask for: %q", got)
	}
	// It waits a day before the next try, which then works.
	pve.backup = nil
	f.tend(t)
	if status, _ := f.statusOf(t, id); status != "saved" {
		t.Fatalf("tried again at once: %s", status)
	}
	f.exec(t, "UPDATE igloos SET status_at = now() - interval '25 hours' WHERE id = $1", id)
	f.tend(t)
	if status, reason := f.statusOf(t, id); status != "archived" {
		t.Errorf("%s (%s)", status, reason)
	}
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
		t.Errorf("Start = %v", err)
	}
}

func TestAContainerThatCannotBeRemovedLeavesTheIglooArchived(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.savedFor(t, &dialled{}, 20)
	vmid := f.vmidOf(t, id)
	pve := &broken{Fake: f.fake, remove: errors.New("connection reset")}
	f.pve = pve
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	ig := f.get(t, id)
	if ig.Status != "archived" || !ig.ArchivedAt.Valid || int(ig.Vmid.Int32) != vmid || !strings.Contains(ig.Error, "connection reset") {
		t.Fatalf("%s (%s), container %v", ig.Status, ig.Error, ig.Vmid)
	}
	// The next pass an hour later finishes the job.
	pve.remove = nil
	f.exec(t, "UPDATE igloos SET status_at = now() - interval '61 minutes' WHERE id = $1", id)
	f.tend(t)
	if ig = f.get(t, id); ig.Status != "archived" || ig.Vmid.Valid || ig.Error != "" {
		t.Errorf("%s (%s), container %v", ig.Status, ig.Error, ig.Vmid)
	}
	if _, ok := f.fake.Container(vmid); ok || len(f.cold(t)) != 1 {
		t.Errorf("container still there: %t, archives %+v", ok, f.cold(t))
	}
}

func TestAFailedResumeLeavesTheIglooArchived(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.archived(t, d)
	pve := &broken{Fake: f.fake, restore: errors.New("the backup server does not answer")}
	f.pve = pve
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	start := func() Igloo {
		t.Helper()
		if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Next(ctx); err != nil {
			t.Fatal(err)
		}
		return f.get(t, id)
	}
	ig := start()
	if ig.Status != "archived" || !strings.Contains(ig.Error, "does not answer") || len(f.cold(t)) != 1 {
		t.Fatalf("%s (%s), archives %+v", ig.Status, ig.Error, f.cold(t))
	}
	if got := f.told(t, notify.IglooError); len(got) != 1 {
		t.Errorf("the owner was told %q", got)
	}
	// It is restored whole when asked again, and an agent that then never
	// answers loses nothing either: what was restored goes, the archive stays.
	pve.restore = nil
	if ig = start(); ig.Status != "starting" {
		t.Fatalf("%s (%s)", ig.Status, ig.Error)
	}
	first := int(ig.Vmid.Int32)
	f.exec(t, "UPDATE igloos SET status_at = now() - interval '1 day' WHERE id = $1", id)
	if _, err := f.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if ig = f.get(t, id); ig.Status != "archived" || ig.Error == "" {
		t.Fatalf("a restored igloo that never answered is %s (%s)", ig.Status, ig.Error)
	}
	if ig = start(); ig.Status != "starting" {
		t.Fatalf("%s (%s)", ig.Status, ig.Error)
	}
	if _, ok := f.fake.Container(first); ok && first != int(ig.Vmid.Int32) {
		t.Errorf("container %d of the failed resume is still there", first)
	}
}

func TestAnArchiveIsDeletedAfterItsRetentionWithTwoWarnings(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	name := f.get(t, id).Name
	archivedFor := func(days int) {
		t.Helper()
		f.exec(t, "UPDATE igloos SET archived_at = date_trunc('second', now()) - make_interval(days => $2), status_at = now() - interval '2 days' WHERE id = $1", id, days)
	}
	warnings := func() []string { return f.told(t, notify.IglooArchive)[1:] } // the first was about the move

	archivedFor(70)
	f.tend(t)
	if got := warnings(); len(got) != 0 {
		t.Fatalf("20 days before: %q", got)
	}
	archivedFor(77)
	f.tend(t)
	f.tend(t)
	day := time.Now().UTC().AddDate(0, 0, 13).Format("2 January 2006")
	if got := warnings(); len(got) != 1 || !strings.HasPrefix(got[0], name+" is deleted on "+day) {
		t.Fatalf("13 days before: %q", got)
	}
	archivedFor(88)
	f.tend(t)
	f.tend(t)
	// Warned two days before, it still gets its three days.
	day = time.Now().UTC().Add(72 * time.Hour).Format("2 January 2006")
	if got := warnings(); len(got) != 2 || !strings.HasPrefix(got[1], name+" is deleted on "+day) {
		t.Fatalf("2 days before: %q", got)
	}
	ig := f.get(t, id)
	if ends, ok, err := f.ArchiveEnds(ctx, ig); err != nil || !ok || ends.Sub(ig.ArchiveNoticeAt.Time) != 72*time.Hour {
		t.Errorf("ArchiveEnds = %v %t %v", ends, ok, err)
	}
	f.warnedAgo(t, id, 71*time.Hour)
	f.tend(t)
	if !f.exists(t, id) {
		t.Fatal("deleted within three days of the last warning")
	}

	// A legal hold keeps it, and its warnings start over once it is lifted.
	f.exec(t, "UPDATE igloos SET legal_hold = true WHERE id = $1", id)
	f.warnedAgo(t, id, 80*24*time.Hour)
	f.tend(t)
	if !f.exists(t, id) || len(f.cold(t)) != 1 {
		t.Fatal("an archive on legal hold was deleted")
	}
	if _, ok, _ := f.ArchiveEnds(ctx, f.get(t, id)); ok {
		t.Error("an archive on legal hold has an end")
	}

	// So does one on another igloo of its owner, for the jobs in this one.
	f.job(t, id)
	other := f.igloo(t, "other", "stopped", 0, 0)
	f.exec(t, "UPDATE igloos SET legal_hold = (id = $1)", other)
	f.warnedAgo(t, id, 80*24*time.Hour)
	f.tend(t)
	if !f.exists(t, id) || len(f.cold(t)) != 1 || len(warnings()) != 2 {
		t.Fatalf("an archive with jobs on hold was deleted, or is to be: %q", warnings())
	}
	if _, ok, _ := f.ArchiveEnds(ctx, f.get(t, id)); ok {
		t.Error("an archive with jobs on hold has an end")
	}
	f.exec(t, "UPDATE igloos SET legal_hold = false WHERE id = $1", other)
	archivedFor(91)
	f.exec(t, `UPDATE igloos SET legal_hold = false, created_at = now() - interval '120 days', settings_json = settings_json || '{"igloos.max_lifetime_days": 30}' WHERE id = $1`, id)
	f.tend(t)
	// By now its lifetime is over, so it is not told to resume it.
	if got := warnings(); !f.exists(t, id) || len(got) != 3 || !strings.Contains(got[1], "Resume it before then") || !strings.Contains(got[2], "ask an administrator") {
		t.Fatalf("after the hold: there %t, warnings %q", f.exists(t, id), got)
	}
	var no *Refusal
	if _, err := f.Start(ctx, id.String(), audit.Event{}); !errors.As(err, &no) || no.Code != "expired" || !strings.Contains(no.Message, "archive") {
		t.Errorf("resuming it = %v", err)
	}
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	if f.exists(t, id) || len(f.cold(t)) != 0 {
		t.Errorf("after its retention: igloo there %t, archives %+v", f.exists(t, id), f.cold(t))
	}
	if n := f.audits(t, "igloo.delete", audit.Success); n != 1 {
		t.Errorf("%d igloo.delete records", n)
	}
}

func TestWhatIsNeverArchived(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(f *fixture, id pgtype.UUID){
		"no storage":       func(f *fixture, _ pgtype.UUID) { f.Settings = settingsMap{} },
		"never, by policy": func(f *fixture, _ pgtype.UUID) { f.Entitlements = ents{"saving.archive_after_days": "0"} },
		"not long enough":  func(f *fixture, _ pgtype.UUID) { f.Entitlements = ents{"saving.archive_after_days": "60"} },
		"on legal hold":    func(f *fixture, id pgtype.UUID) { f.exec(t, "UPDATE igloos SET legal_hold = true WHERE id = $1", id) },
		"a practice igloo": func(f *fixture, id pgtype.UUID) {
			f.exec(t, "UPDATE igloos SET practice = true, practice_tutorial = 'first-igloo' WHERE id = $1", id)
		},
		"a forensic snapshot": func(f *fixture, id pgtype.UUID) {
			if _, err := f.fake.Snapshot(ctx, proxmox.FakeNode, f.vmidOf(t, id), forensicPrefix+"20261201-120000", ""); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id := f.savedFor(t, &dialled{}, 20)
			change(f, id)
			f.tend(t)
			f.warnedAgo(t, id, 73*time.Hour)
			f.tend(t)
			if status, _ := f.statusOf(t, id); status != "saved" || len(f.cold(t)) != 0 {
				t.Errorf("%s with archives %+v", status, f.cold(t))
			}
			if _, ok := f.fake.Container(f.vmidOf(t, id)); !ok {
				t.Error("its container is gone")
			}
		})
	}
}

// What happens while the backup runs can still keep an igloo from the archive.
func TestABackupThatIsOvertakenIsDropped(t *testing.T) {
	ctx := context.Background()
	for name, during := range map[string]func(f *fixture, id pgtype.UUID, nightly string){
		"by a legal hold": func(f *fixture, id pgtype.UUID, _ string) {
			f.exec(t, "UPDATE igloos SET legal_hold = true WHERE id = $1", id)
		},
		"by a network cut": func(f *fixture, id pgtype.UUID, _ string) {
			f.exec(t, "UPDATE igloos SET network_cut_at = now() WHERE id = $1", id)
		},
		"by a restore of an earlier backup": func(f *fixture, id pgtype.UUID, nightly string) {
			f.exec(t, `INSERT INTO igloos (owner_id, name, node, template_id, template_version, status, restore_from, settings_json)
				SELECT owner_id, 'copy', node, template_id, template_version, 'queued', $2, settings_json FROM igloos WHERE id = $1`, id, nightly)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id := f.savedFor(t, &dialled{}, 20)
			f.Settings = settingsMap{"saving.archive_storage": coldStorage, "backup.storage": "pbs", "backup.window": "01:00-03:00"}
			f.Entitlements = ents{"saving.archive_after_days": "14", "backup.schedule": `"daily"`, "backup.retention": `{"keep_daily": 7}`}
			if err := f.SyncBackupJobs(ctx); err != nil {
				t.Fatal(err)
			}
			nightly, err := f.Backups(ctx, f.get(t, id))
			if err != nil || len(nightly) != 1 {
				t.Fatalf("backups %+v, %v", nightly, err)
			}
			f.pve = held{f.fake, func() { during(f, id, nightly[0].Volid) }}
			f.tend(t)
			f.warnedAgo(t, id, 73*time.Hour)
			f.tend(t)
			if ig := f.get(t, id); ig.Status != "saved" || len(f.cold(t)) != 0 {
				t.Errorf("%s (%s) with archives %+v", ig.Status, ig.Error, f.cold(t))
			}
			if c, ok := f.fake.Container(f.vmidOf(t, id)); !ok || !slices.Contains(c.Snapshots, "base") {
				t.Errorf("container %+v", c)
			}
			// The timeline is the owner's too, who is not told of a hold.
			if got := f.events(t, id, "action.failed"); len(got) != 1 || strings.Contains(got[0]["error"].(string), "hold") {
				t.Errorf("failures on its timeline: %v", got)
			}
		})
	}
}

func TestOneServerLooksAfterTheArchiveAtATime(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.savedFor(t, &dialled{}, 20)
	other, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", archiveKey); err != nil {
		t.Fatal(err)
	}
	f.tend(t)
	if got := f.told(t, notify.IglooArchive); len(got) != 0 {
		t.Errorf("a second server did the same work: %q", got)
	}
}

func TestAnArchiveIsReachedThroughANodeThatHasIt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	f.exec(t, "UPDATE igloos SET node = 'moved-to' WHERE id = $1", id) // resumed, and drained since
	for _, c := range []struct{ nodes, want string }{
		{"", proxmox.FakeNode},
		{"('" + proxmox.FakeNode + "', true, '{cold}'), ('b', true, '{cold}')", proxmox.FakeNode},
		{"('" + proxmox.FakeNode + "', false, '{cold}'), ('b', true, '{cold}'), ('c', true, '{}')", "b"},
		{"('b', true, '{cold}'), ('c', false, '{cold}')", "b"}, // its own left the cluster
		{"('b', true, '{}')", proxmox.FakeNode},                // on that node's own storage
	} {
		f.exec(t, "DELETE FROM capacity_nodes")
		if c.nodes != "" {
			f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, shared_storage_ids)
				SELECT node, online, 8, 1024, 10, 0, now(), shared::text[] FROM (VALUES `+c.nodes+`) v(node, online, shared)`)
		}
		if node, storage, err := f.archiveVia(ctx, f.get(t, id)); err != nil || node != c.want || storage != coldStorage {
			t.Errorf("with %q: %s on %s, %v; want %s", c.nodes, storage, node, err, c.want)
		}
	}
}

// held is a Proxmox that lets something happen during a backup.
type held struct {
	*proxmox.Fake
	during func()
}

func (h held) Backup(ctx context.Context, req proxmox.BackupRequest) (string, error) {
	h.during()
	return h.Fake.Backup(ctx, req)
}

func TestDeletingAnArchivedIglooRemovesItsArchive(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if f.exists(t, id) || len(f.cold(t)) != 0 {
		t.Errorf("igloo there %t, archives %+v", f.exists(t, id), f.cold(t))
	}
}

func TestAnArchivedIglooKeepsItsContainerIDAndCanBeQuarantined(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20001)
	id := f.archived(t, &dialled{})
	if used, err := store.New(f.pool).UsedVMIDs(ctx, store.UsedVMIDsParams{First: 20000, Last: 20001}); err != nil || !slices.Equal(used, []int32{20000}) {
		t.Errorf("used container ids %v, %v", used, err)
	}
	ig, err := f.Quarantine(ctx, id.String(), "review", false, audit.Event{})
	if err != nil || ig.Status != "quarantined" || !ig.LegalHold {
		t.Fatalf("Quarantine = %s, %v", ig.Status, err)
	}
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err == nil {
		t.Error("a quarantined archive was resumed")
	}
	if ig, err = f.Release(ctx, id.String(), "done", audit.Event{}); err != nil || ig.Status != "archived" {
		t.Errorf("Release = %s, %v", ig.Status, err)
	}
}

func TestAnArchiveIsRestoredWhereItsStorageIs(t *testing.T) {
	now := time.Now()
	node := func(name string, storages, shared []string) nodeLoad {
		return nodeLoad{CapacityNode: store.CapacityNode{Node: name, Online: true, Cores: 16, MemoryMb: 64 << 10, State: "active",
			LastSeen: pgtype.Timestamptz{Time: now, Valid: true}, StorageIds: storages, SharedStorageIds: shared}}
	}
	want := need{cores: 1, memoryMB: 1024, spot: spot{archive: "cold", holder: "b"}}
	local := []nodeLoad{node("a", []string{"tank", "cold"}, nil), node("b", []string{"tank", "cold"}, nil), node("c", []string{"tank"}, nil)}
	p, wait := place(local, want, "tank", 3, 1, now)
	if p.node != "b" || wait != "" || !strings.Contains(p.why, "a (its archive is on b)") || !strings.Contains(p.why, "c (no cold storage)") {
		t.Errorf("place = %+v %q", p, wait)
	}
	shared := []nodeLoad{node("a", []string{"tank", "cold"}, []string{"cold"})}
	if p, wait := place(shared, want, "tank", 3, 1, now); p.node != "a" {
		t.Errorf("with its holder gone: %+v %q", p, wait)
	}
}

// The container of an igloo may be all that is left of it: it is not removed
// before its archive was seen on the storage.
func TestAContainerIsNotRemovedWhileItsArchiveIsMissing(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.savedFor(t, &dialled{}, 20)
	vmid := f.vmidOf(t, id)
	pve := &broken{Fake: f.fake, remove: errors.New("connection reset")}
	f.pve = pve
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	pve.remove = nil
	if _, err := f.fake.DeleteBackup(ctx, proxmox.FakeNode, coldStorage, f.get(t, id).ArchiveRef); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "UPDATE igloos SET status_at = now() - interval '61 minutes' WHERE id = $1", id)
	f.tend(t)
	if ig := f.get(t, id); ig.Status != "archived" || !strings.Contains(ig.Error, "is not on cold") {
		t.Errorf("%s (%s)", ig.Status, ig.Error)
	}
	if _, ok := f.fake.Container(vmid); !ok {
		t.Error("the container is gone, and so is the igloo")
	}
}

// Whether the archive was recorded is unknown when the database fails just
// then, so the backup stays and the igloo's record decides what it is.
func TestAnArchiveStaysWhenRecordingItFails(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.savedFor(t, &dialled{}, 20)
	f.exec(t, `CREATE FUNCTION pg_temp_fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'the server closed the connection'; END $$`)
	f.exec(t, `CREATE TRIGGER archive_fails BEFORE UPDATE OF archive_ref ON igloos FOR EACH ROW EXECUTE FUNCTION pg_temp_fail()`)
	f.tend(t)
	f.warnedAgo(t, id, 73*time.Hour)
	f.tend(t)
	if ig := f.get(t, id); ig.Status != "saved" || ig.ArchivedAt.Valid || len(f.cold(t)) != 1 {
		t.Fatalf("%s (%s) with archives %+v", ig.Status, ig.Error, f.cold(t))
	}
	// The next try clears it away and makes its own.
	f.exec(t, "DROP TRIGGER archive_fails ON igloos")
	f.exec(t, "UPDATE igloos SET status_at = now() - interval '25 hours' WHERE id = $1", id)
	f.tend(t)
	if ig := f.get(t, id); ig.Status != "archived" || len(f.cold(t)) != 1 || f.cold(t)[0].Volid != ig.ArchiveRef {
		t.Fatalf("%s (%s) with archives %+v", ig.Status, ig.Error, f.cold(t))
	}
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if len(f.cold(t)) != 0 {
		t.Errorf("left after a delete: %+v", f.cold(t))
	}
}

// Someone who tries to resume on the last day is not left with nothing.
func TestAResumeThatFailsOnTheLastDayGivesThreeMore(t *testing.T) {
	ctx := context.Background()
	for name, fail := range map[string]func(t *testing.T, f *fixture, id pgtype.UUID){
		"the restore fails": func(t *testing.T, f *fixture, id pgtype.UUID) {
			f.pve = &broken{Fake: f.fake, restore: errors.New("the backup server does not answer")}
			if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			if _, err := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs").Next(ctx); err != nil {
				t.Fatal(err)
			}
		},
		"no capacity came free": func(t *testing.T, f *fixture, id pgtype.UUID) {
			f.exec(t, "UPDATE igloos SET wait_action = 'start', wait_reason = 'full', wait_since = now(), wait_until = now() WHERE id = $1", id)
			if _, err := store.New(f.pool).EndIglooWait(ctx, store.EndIglooWaitParams{ID: id, Error: "No capacity came free"}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id := f.archived(t, &dialled{})
			f.exec(t, "UPDATE igloos SET archived_at = date_trunc('second', now()) - interval '91 days', status_at = now() - interval '91 days' WHERE id = $1", id)
			f.tend(t)
			f.warnedAgo(t, id, 73*time.Hour)
			fail(t, f, id)
			for range 2 { // the first pass removes what the resume left
				f.exec(t, "UPDATE igloos SET status_at = now() - interval '61 minutes' WHERE id = $1", id)
				f.tend(t)
			}
			if !f.exists(t, id) || len(f.cold(t)) != 1 {
				t.Fatal("deleted right after the resume failed")
			}
			if got := f.told(t, notify.IglooArchive); len(got) != 3 || !strings.Contains(got[2], " is deleted on "+time.Now().UTC().Add(72*time.Hour).Format("2 January 2006")) {
				t.Errorf("warnings %q", got)
			}
			f.warnedAgo(t, id, 73*time.Hour)
			f.tend(t)
			if f.exists(t, id) {
				t.Error("kept past its three more days")
			}
		})
	}
}

// What a failed resume left may have become evidence since.
func TestAResumeKeepsAContainerThatIsEvidence(t *testing.T) {
	ctx := context.Background()
	for name, keep := range map[string]func(t *testing.T, f *fixture, id pgtype.UUID){
		"on legal hold": func(t *testing.T, f *fixture, id pgtype.UUID) {
			f.exec(t, "UPDATE igloos SET legal_hold = true WHERE id = $1", id)
		},
		"with a forensic snapshot": func(t *testing.T, f *fixture, id pgtype.UUID) {
			if _, err := f.fake.Snapshot(ctx, proxmox.FakeNode, f.vmidOf(t, id), forensicPrefix+"20261201-120000", ""); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			id := f.archived(t, &dialled{})
			p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
			start := func() {
				t.Helper()
				if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
					t.Fatal(err)
				}
				if _, err := p.Next(ctx); err != nil {
					t.Fatal(err)
				}
			}
			start()
			f.exec(t, "UPDATE igloos SET status_at = now() - interval '1 day' WHERE id = $1", id)
			if _, err := f.Recover(ctx); err != nil {
				t.Fatal(err)
			}
			vmid := f.vmidOf(t, id)
			keep(t, f, id)
			start()
			if c, ok := f.fake.Container(vmid); !ok || c.Status != "running" {
				t.Errorf("the container is gone or another: %+v", c)
			}
			if ig := f.get(t, id); ig.Status != "archived" || !strings.Contains(ig.Error, "ask an administrator") || strings.Contains(ig.Error, "hold") {
				t.Errorf("%s (%s)", ig.Status, ig.Error)
			}
		})
	}
}

// A quarantine cuts the network first and puts the hold on last.
func TestAContainerThatIsCutOffIsNotRemovedForItsArchive(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.archived(t, &dialled{})
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "UPDATE igloos SET network_cut_at = now() WHERE id = $1", id)
	if err := f.expendable(ctx, f.get(t, id)); err == nil {
		t.Error("the container of a cut igloo may go")
	}
}

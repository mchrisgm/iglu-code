package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// settingsMap is global settings for a test, by key.
type settingsMap map[string]any

func (m settingsMap) Decode(key string, into any) error {
	v, ok := m[key]
	if !ok {
		return nil
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func TestBackupJobsFollowThePolicyAndABackupRestoresInPlaceOrAsNew(t *testing.T) {
	bothKinds(t, testBackupJobsFollowThePolicyAndABackupRestoresInPlaceOrAsNew)
}

func testBackupJobsFollowThePolicyAndABackupRestoresInPlaceOrAsNew(t *testing.T, f *fixture) {
	ctx := context.Background()
	d := &dialled{}
	id := f.built(t, d)
	vmid := f.vmidOf(t, id)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	// No storage, no jobs, whatever the policy says.
	f.Entitlements = ents{"backup.schedule": `"daily"`, "backup.retention": `{"keep_daily": 7, "keep_monthly": 3}`}
	f.Settings = settingsMap{"backup.window": "01:00-03:00"}
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := f.fake.BackupJobs(ctx); len(jobs) != 0 {
		t.Fatalf("jobs without storage: %+v", jobs)
	}

	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	job, ok := f.fake.Job("iglu-daily-0-7-0-3") // 20000 % 2 hours
	if !ok || job.Get("vmid") != "20000" || job.Get("schedule") != "01:00" || job.Get("storage") != "pbs" ||
		job.Get("prune-backups") != "keep-daily=7,keep-monthly=3" || job.Get("mode") != "snapshot" ||
		!slices.Equal(job["exclude-path"], []string{"/var/lib/iglu", "/run/iglu"}) {
		t.Fatalf("job %v (%t)", job, ok)
	}
	// Unchanged, it is left alone: the Fake refuses creating it twice.
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatalf("second sync: %v", err)
	}

	ig, _ := f.Get(ctx, id.String())
	backups, err := f.Backups(ctx, ig)
	if err != nil || len(backups) != 1 || backups[0].VMID != vmid {
		t.Fatalf("backups %+v, %v", backups, err)
	}
	volid := backups[0].Volid
	if lost, err := f.BackupLosses(ctx, ig, volid); err != nil || !slices.Equal(lost, []string{"base"}) {
		t.Errorf("losses %v, %v", lost, err)
	}
	var refused *Refusal
	if _, err := f.RestoreBackup(ctx, id.String(), "pbs:backup/ct/1/elsewhere", by); !errors.As(err, &refused) || refused.Code != "no_backup" {
		t.Errorf("restoring a backup of another guest = %v", err)
	}

	f.Notices = notify.New(f.pool)
	ig, err = f.RestoreBackup(ctx, id.String(), volid, by)
	if err != nil || ig.Status != "restoring" {
		t.Fatalf("RestoreBackup = %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	var told, body string
	if err := f.pool.QueryRow(ctx, "SELECT kind, body FROM notifications WHERE user_id = $1", ig.OwnerID).Scan(&told, &body); err != nil || told != notify.IglooRestored || !strings.Contains(body, backups[0].Time.UTC().Format(noticeTime)) {
		t.Errorf("the owner of a restored igloo hears %s: %q (%v)", told, body, err)
	}
	var status, restored string
	var hashed bool
	if err := f.pool.QueryRow(ctx, "SELECT status, restore_from, agent_token_hash IS NOT NULL FROM igloos WHERE id = $1", id).Scan(&status, &restored, &hashed); err != nil {
		t.Fatal(err)
	}
	if status != "starting" || restored != volid || hashed {
		t.Errorf("after the restore: %s from %q, token kept %t", status, restored, hashed)
	}
	if c, _ := f.fake.Container(vmid); c.Status != "running" || len(c.Snapshots) != 0 {
		t.Errorf("container %s with snapshots %v", c.Status, c.Snapshots)
	}
	if n := f.audits(t, "igloo.restore_backup", audit.Success); n != 1 {
		t.Errorf("%d igloo.restore_backup records", n)
	}

	// As new: the source's template and settings, its own container.
	ig, _ = f.Get(ctx, id.String())
	n, err := f.RestoreAsNew(ctx, ig, volid, "restored-one")
	if err != nil {
		t.Fatal(err)
	}
	n.MaxIgloos, n.MaxRunning = 5, 5
	fresh, err := f.Create(ctx, by, n)
	if err != nil || fresh.TemplateVersion != ig.TemplateVersion || fresh.Description != "Restored from a backup of "+ig.Name {
		t.Fatalf("RestoreAsNew = %+v, %v", fresh, err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, fresh.ID); status != "starting" {
		t.Fatalf("restored igloo %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(f.vmidOf(t, fresh.ID))
	if name := c.Config.Get(nameKey(f.vm)); name != "iglu-restored-one" || c.VMID == vmid || c.VM != f.vm {
		t.Errorf("new guest %d named %q, a virtual machine: %t", c.VMID, name, c.VM)
	}

	// Off: the job goes.
	f.Entitlements = ents{"backup.schedule": `"off"`}
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := f.fake.BackupJobs(ctx); len(jobs) != 0 {
		t.Errorf("jobs after backups were turned off: %+v", jobs)
	}
}

// A backup taken on one node restores the igloo on the node it lives on now.
func TestABackupRestoresInPlaceAfterTheIglooMovedToAnotherNode(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20100, 20199)
	id := f.built(t, &dialled{})
	f.fake.ShareStorage()
	f.fake.AddNode("pve2", 32, 128)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}'),
		       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{local-zfs}')`)
	f.Entitlements = ents{"backup.schedule": `"daily"`, "backup.retention": `{"keep_daily": 7}`}
	f.Settings = settingsMap{"cluster.pve_storage": "local-zfs", "backup.window": "01:00-03:00", "backup.storage": "pbs"}
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	ig, _ := f.Get(ctx, id.String())
	backups, err := f.Backups(ctx, ig)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups before the move %+v, %v", backups, err)
	}
	if _, err := f.MoveOff(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()

	if _, err := f.RestoreBackup(ctx, id.String(), backups[0].Volid, audit.Event{Actor: audit.Actor{UserID: f.owner}}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	status, reason := f.statusOf(t, id)
	if c, _ := f.fake.Container(f.vmidOf(t, id)); status != "starting" || c.Node != "pve2" || c.Status != "running" {
		t.Fatalf("after the restore: igloo %s (%s), container %s on %q", status, reason, c.Status, c.Node)
	}
}

// slowRestore is a Proxmox whose restore is still running when the first wait
// for it ends, as with a large disk on slow storage.
type slowRestore struct {
	*proxmox.Fake
	upid string
	fail error
}

func (s *slowRestore) Restore(ctx context.Context, req proxmox.RestoreRequest) (string, error) {
	if s.fail != nil {
		return "", s.fail
	}
	upid, err := s.Fake.Restore(ctx, req)
	s.upid = upid
	return upid, err
}

func (s *slowRestore) Wait(ctx context.Context, upid string) error {
	if s.upid != "" && upid == s.upid {
		s.upid = ""
		return fmt.Errorf("still running after the wait: %w", context.DeadlineExceeded)
	}
	return s.Fake.Wait(ctx, upid)
}

func TestARestoreInPlaceMayTakeLongerThanOneWaitAndAFailedOneCanBeTriedAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"backup.schedule": `"daily"`}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	id := f.built(t, &dialled{})
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	ig, _ := f.Get(ctx, id.String())
	backups, err := f.Backups(ctx, ig)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %+v, %v", backups, err)
	}
	volid := backups[0].Volid
	pve := &slowRestore{Fake: f.fake, fail: errors.New("the storage is not online")}
	f.pve = pve
	if _, err := f.RestoreBackup(ctx, id.String(), volid, by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, _ := f.statusOf(t, id); status != "error" {
		t.Fatalf("after a restore that failed: %s", status)
	}
	// Its save points went with the disk, so only a backup brings it back.
	if _, err := f.fake.DeleteSnapshot(ctx, ig.Node, int(ig.Vmid.Int32), BaseSnapshot); err != nil {
		t.Fatal(err)
	}
	var refused *Refusal
	if _, err := f.Stop(ctx, id.String(), by); !errors.As(err, &refused) || !strings.Contains(refused.Message, "backup") {
		t.Errorf("Retry says %v", err)
	}
	f.exec(t, `UPDATE igloos SET quarantine_json = '{"reason": "x"}' WHERE id = $1`, id)
	if _, err := f.RestoreBackup(ctx, id.String(), volid, by); !errors.As(err, &refused) || refused.Code != "kept" {
		t.Errorf("restoring an igloo under review = %v", err)
	}
	f.exec(t, `UPDATE igloos SET quarantine_json = '{}' WHERE id = $1`, id)

	pve.fail = nil
	if _, err := f.RestoreBackup(ctx, id.String(), volid, by); err != nil {
		t.Fatalf("restoring again after a failure = %v", err)
	}
	f.actions.Wait()
	status, reason := f.statusOf(t, id)
	if c, _ := f.fake.Container(f.vmidOf(t, id)); status != "starting" || c.Status != "running" {
		t.Errorf("after a slow restore: igloo %s (%s), container %s", status, reason, c.Status)
	}
}

// perOwner is each owner's own entitlements.
type perOwner map[string]ents

func (p perOwner) For(ctx context.Context, user string) (map[string]entitlements.Field, error) {
	return p[user].For(ctx, user)
}

func TestEachOwnersBackupsAreKeptByTheirOwnRetention(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	var other string
	if err := f.pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ('Sam Short') RETURNING id::text").Scan(&other); err != nil {
		t.Fatal(err)
	}
	// The same hour of the window: both even container ids in a two-hour one.
	f.exec(t, `INSERT INTO igloos (owner_id, name, status, vmid, node) VALUES ($1, 'long', 'stopped', 20000, 'pve-mock'), ($2, 'short', 'stopped', 20002, 'pve-mock')`, f.owner, other)
	f.Entitlements = perOwner{
		f.owner: {"backup.schedule": `"daily"`, "backup.retention": `{"keep_daily": 30}`},
		other:   {"backup.schedule": `"daily"`, "backup.retention": `{"keep_daily": 3}`},
	}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string][2]string{"iglu-daily-0-30-0-0": {"20000", "keep-daily=30"}, "iglu-daily-0-3-0-0": {"20002", "keep-daily=3"}} {
		if job, ok := f.fake.Job(id); !ok || job.Get("vmid") != want[0] || job.Get("prune-backups") != want[1] {
			t.Errorf("job %s = %v (%t)", id, job, ok)
		}
	}
}

// A restore in place starts the igloo, so it takes from the team's pool and
// the cluster as a start does, and is refused, not queued, when it is full.
func TestARestoreInPlaceIsRefusedWhenTheTeamPoolIsFull(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"backup.schedule": `"daily"`}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	id := f.built(t, &dialled{})
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	backups, err := f.Backups(ctx, ig)
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups %+v, %v", backups, err)
	}
	f.exec(t, `WITH g AS (INSERT INTO groups (name) VALUES ('Technology') RETURNING id),
		q AS (INSERT INTO group_quotas (group_id, running_cores) SELECT id, 1 FROM g)
		UPDATE igloos SET billing_group_id = g.id, settings_json = settings_json || '{"igloos.cores": 2}' FROM g WHERE igloos.id = $1`, id)

	var refused *Refusal
	if _, err := f.RestoreBackup(ctx, id.String(), backups[0].Volid, by); !errors.As(err, &refused) || refused.Code != "no_capacity" {
		t.Fatalf("restore on a full team pool = %v", err)
	}
	f.actions.Wait()
	if ig, _ = f.Get(ctx, id.String()); ig.Status != "stopped" || ig.WaitAction.Valid || ig.RestoreFrom.Valid {
		t.Errorf("after the refusal: %s, waiting %v, restored %v", ig.Status, ig.WaitAction.Valid, ig.RestoreFrom.Valid)
	}
}

func TestTheBackupWindowSpreadsJobsAcrossItsHours(t *testing.T) {
	for w, want := range map[string][2]int{"01:00-05:00": {60, 4}, "23:30-01:30": {23*60 + 30, 2}, "02:00-02:20": {120, 1}} {
		start, hours, err := window(w)
		if err != nil || start != want[0] || hours != want[1] {
			t.Errorf("window(%s) = %d, %d, %v", w, start, hours, err)
		}
	}
	if schedule("iglu-weekly-1", 23*60+30+60-24*60) != "sun 00:30" || schedule("iglu-daily-0", 60) != "01:00" {
		t.Error("schedules")
	}
	if (retention{}).prune() != "keep-last=1" {
		t.Error("no retention keeps the newest")
	}
}

// Proxmox keeps a deleted container's backups under its number, and Iglu
// gives a freed number to the next igloo: its owner must not see or restore
// what the last owner left there.
func TestANewIglooOnAReusedNumberHasNoneOfTheOldBackups(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Entitlements = ents{"backup.schedule": `"daily"`}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	old := f.built(t, &dialled{})
	vmid := f.vmidOf(t, old)
	if err := f.SyncBackupJobs(ctx); err != nil {
		t.Fatal(err)
	}
	ig, _ := f.Get(ctx, old.String())
	left, err := f.Backups(ctx, ig)
	if err != nil || len(left) != 1 {
		t.Fatalf("the old igloo's backups %+v, %v", left, err)
	}
	if _, err := f.Delete(ctx, old.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()

	fresh := f.igloo(t, "fresh", "running", vmid, 0)
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET node = $1 WHERE id = $2", ig.Node, fresh); err != nil {
		t.Fatal(err)
	}
	ig, _ = f.Get(ctx, fresh.String())
	if got, err := f.Backups(ctx, ig); err != nil || len(got) != 0 {
		t.Errorf("the new igloo lists %+v, %v", got, err)
	}
	var refused *Refusal
	if _, err := f.BackupLosses(ctx, ig, left[0].Volid); !errors.As(err, &refused) || refused.Code != "no_backup" {
		t.Errorf("the last owner's backup on the new igloo = %v", err)
	}
}

// Proxmox keeps a container's backups when it is deleted, under a number the
// next igloo gets: delete removes them all first, whatever their age.
func TestDeletingAnIglooLeavesNoBackupUnderItsNumber(t *testing.T) {
	for name, gone := range map[string]bool{"with its container": false, "its container already gone": true} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, 20000, 20099)
			f.Settings = settingsMap{"backup.storage": "pbs"}
			id := f.built(t, &dialled{})
			vmid := f.vmidOf(t, id)
			ig, _ := f.Get(ctx, id.String())
			f.fake.BackUp(vmid, "pbs", time.Now().Add(-24*time.Hour)) // before this igloo
			f.fake.BackUp(vmid, "pbs", time.Now())
			if gone {
				if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
					t.Fatal(err)
				}
				f.actions.Wait()
				if _, err := f.fake.Delete(ctx, ig.Node, vmid); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			if left, err := f.fake.Backups(ctx, ig.Node, "pbs", vmid); err != nil || len(left) != 0 {
				t.Errorf("left under %d: %+v, %v", vmid, left, err)
			}
			if _, err := f.Get(ctx, id.String()); err == nil {
				t.Error("the igloo is still there")
			}
		})
	}
}

func TestABackupThatCannotBeRemovedKeepsTheIglooUntilDeletedAgain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	ig, _ := f.Get(ctx, id.String())
	f.fake.BackUp(vmid, "pbs", time.Now())
	kept, err := f.fake.Backups(ctx, ig.Node, "pbs", vmid)
	if err != nil || len(kept) != 1 {
		t.Fatalf("backups %+v, %v", kept, err)
	}
	f.fake.Protect(kept[0].Volid, true)

	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "error" || !strings.HasPrefix(reason, "a backup could not be removed, so the igloo was not deleted: ") {
		t.Errorf("after a protected backup: %s (%s)", status, reason)
	}
	if _, ok := f.fake.Container(vmid); !ok {
		t.Error("the container was deleted")
	}

	f.fake.Protect(kept[0].Volid, false)
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, ok := f.fake.Container(vmid); ok {
		t.Error("the container is still there")
	}
	if left, err := f.fake.Backups(ctx, ig.Node, "pbs", vmid); err != nil || len(left) != 0 {
		t.Errorf("left %+v, %v", left, err)
	}
	if _, err := f.Get(ctx, id.String()); err == nil {
		t.Error("the igloo is still there")
	}
}

// backupCalls counts what is asked of the backup storage.
type backupCalls struct {
	proxmox.API
	n atomic.Int32
}

func (b *backupCalls) Backups(ctx context.Context, node, storage string, vmid int) ([]proxmox.Backup, error) {
	b.n.Add(1)
	return b.API.Backups(ctx, node, storage, vmid)
}

func (b *backupCalls) DeleteBackup(ctx context.Context, node, storage, volid string) (string, error) {
	b.n.Add(1)
	return b.API.DeleteBackup(ctx, node, storage, volid)
}

func TestDeletingWithBackupsOffAsksNothingOfTheBackupStorage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	counted := &backupCalls{API: f.pve}
	f.pve = counted
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if _, err := f.Get(ctx, id.String()); err == nil || counted.n.Load() != 0 {
		t.Errorf("deleted: %t, %d backup calls", err != nil, counted.n.Load())
	}
}

type noBackupJobs struct{ proxmox.API }

func (noBackupJobs) BackupJobs(context.Context) ([]proxmox.BackupJob, error) {
	return nil, &proxmox.Error{Kind: proxmox.Denied, Op: "GET /cluster/backup"}
}

// The token's script grants what the jobs need only with a backup storage.
func TestWithoutABackupStorageTheTokenNeedNotSeeBackupJobs(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	f.pve = noBackupJobs{f.pve}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": ""}
	if err := f.SyncBackupJobs(t.Context()); err != nil {
		t.Errorf("without a backup storage: %v", err)
	}
	f.Settings = settingsMap{"backup.window": "01:00-03:00", "backup.storage": "pbs"}
	if err := f.SyncBackupJobs(t.Context()); err == nil {
		t.Error("a token that cannot see the jobs goes unnoticed with a backup storage")
	}
}

// Deleting removes the igloo's backups, and one of them may be all a new
// igloo still in the queue is to be built from.
func TestAnIglooIsKeptWhileAnotherWaitsToBeRestoredFromItsBackup(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	ig, _ := f.Get(ctx, id.String())
	f.fake.BackUp(vmid, "pbs", time.Now())
	own, err := f.Backups(ctx, ig)
	if err != nil || len(own) != 1 {
		t.Fatalf("backups %+v, %v", own, err)
	}
	waiting := f.queue(t, "from-backup", "1", size(2, 2048, 20, false))
	f.exec(t, "UPDATE igloos SET restore_from = $1 WHERE id = $2", own[0].Volid, waiting)

	var no *Refusal
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); !errors.As(err, &no) || no.Code != "in_use" {
		t.Fatalf("Delete while another igloo waits on its backup = %v", err)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("the refused igloo is %s", status)
	}
	if left, err := f.fake.Backups(ctx, ig.Node, "pbs", vmid); err != nil || len(left) != 1 {
		t.Errorf("backups after the refusal: %+v, %v", left, err)
	}

	// Built, the other igloo holds its own copy: the backup may go.
	f.exec(t, "UPDATE igloos SET status = 'running' WHERE id = $1", waiting)
	if _, err := f.Delete(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if f.exists(t, id) {
		t.Error("the igloo is still there")
	}
}

func TestBackupCoverageFlagsIgloosWithNoRecentBackup(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.Settings = settingsMap{"backup.storage": "pbs"}
	f.Entitlements = ents{"backup.schedule": `"daily"`}
	for name, vmid := range map[string]int{"fresh": 20000, "stale": 20001, "never": 20002} {
		f.container(t, vmid, "")
		f.exec(t, `INSERT INTO igloos (owner_id, name, status, vmid, node, vmid_at) VALUES ($1, $2, 'stopped', $3, 'pve-mock', now() - interval '30 days')`, f.owner, name, vmid)
	}
	f.fake.BackUp(20000, "pbs", f.Now().Add(-time.Hour))
	f.fake.BackUp(20001, "pbs", f.Now().Add(-72*time.Hour))

	got, err := f.BackupCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	missing := map[string]bool{}
	for _, c := range got.Igloos {
		missing[c.Name] = c.Missing
	}
	if len(got.Igloos) != 3 || missing["fresh"] || !missing["stale"] || !missing["never"] || got.Size != 4<<30 || len(got.Unreachable) != 0 {
		t.Errorf("coverage = %+v", got)
	}

	// /metrics says since when the worst of them has gone without a backup:
	// "never" since it was made (spec §19.2).
	if !f.OldestBackup().IsZero() {
		t.Error("a backup age before it was measured")
	}
	if err := f.MeasureBackups(ctx); err != nil {
		t.Fatal(err)
	}
	if age := f.Now().Sub(f.OldestBackup()); age < 29*24*time.Hour || age > 31*24*time.Hour {
		t.Errorf("the oldest backup's age = %s, want about 30 days", age)
	}
	// Each igloo's backups are metered for its owner (spec §15.3).
	var sizes string
	if err := f.pool.QueryRow(ctx, `SELECT string_agg(name || ' ' || (backups_bytes >> 30), ', ' ORDER BY name) FROM igloos WHERE name IN ('fresh', 'stale', 'never')`).Scan(&sizes); err != nil || sizes != "fresh 2, never 0, stale 2" {
		t.Errorf("backup sizes = %q, %v", sizes, err)
	}
	// Since when each has had no new one, for an anomaly rule (spec §17.2).
	gaps := func() (out string) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT coalesce(string_agg(name || ' ' || round(extract(epoch FROM $1 - backup_gap_since) / 3600), ', ' ORDER BY name), '') FROM igloos WHERE backup_gap_since IS NOT NULL`, f.Now()).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := gaps(); got != "fresh 1, never 720, stale 72" {
		t.Errorf("hours without a backup = %q", got)
	}
	f.Entitlements = ents{"backup.schedule": `"off"`}
	if err := f.MeasureBackups(ctx); err != nil || !f.OldestBackup().IsZero() || gaps() != "" {
		t.Errorf("with backups off: %v %q %v, want none", f.OldestBackup(), gaps(), err)
	}
}

package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// asked is a duplicate of igloo id called "second", as the dialog asks for it.
func (f *fixture) asked(t *testing.T, id pgtype.UUID, savePoint string, stop bool) NewIgloo {
	t.Helper()
	n, err := f.Duplicate(context.Background(), f.get(t, id), savePoint, stop)
	if err != nil {
		t.Fatal(err)
	}
	n.Name, n.MaxIgloos, n.MaxRunning = "second", 5, 5
	return n
}

// duplicated makes the duplicate n and builds it until it waits to enrol.
func (f *fixture) duplicated(t *testing.T, n NewIgloo) (Igloo, *Provisioner) {
	t.Helper()
	ctx := context.Background()
	made, err := f.Create(ctx, audit.Event{Actor: audit.Actor{UserID: f.owner}}, n)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	f.actions.Wait()
	return f.get(t, made.ID), p
}

func (f *fixture) refusedCopy(t *testing.T, id pgtype.UUID, savePoint string, stop bool) string {
	t.Helper()
	_, err := f.Duplicate(context.Background(), f.get(t, id), savePoint, stop)
	refused, ok := errors.AsType[*Refusal](err)
	if !ok {
		t.Errorf("duplicating from %q (stop %t) = %v", savePoint, stop, err)
		return ""
	}
	return refused.Code
}

func TestARunningIglooIsCopiedFromASnapshotAndGoesOnRunning(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	f.exec(t, `UPDATE igloos SET repo_refs_json = '[{"provider": "github", "repo": "firm/app"}]', scm_providers = '{github}' WHERE id = $1`, id)
	flushed := d.synced

	made, p := f.duplicated(t, f.asked(t, id, "", false))
	if made.Status != "starting" || made.TemplateVersion != "2026.12.1" || made.Name != "second" {
		t.Fatalf("the duplicate is %s (%s), version %s", made.Status, made.Error, made.TemplateVersion)
	}
	src := f.get(t, id)
	if src.Status != "running" || src.Error != "" {
		t.Errorf("the source is %s (%s)", src.Status, src.Error)
	}
	was, _ := f.fake.Container(int(src.Vmid.Int32))
	if was.Status != "running" || !slices.Equal(was.Snapshots, []string{"base"}) {
		t.Errorf("the source's container is %s with %v", was.Status, was.Snapshots)
	}
	if d.synced != flushed+1 {
		t.Errorf("the source's disks were flushed %d times", d.synced-flushed)
	}
	c, _ := f.fake.Container(int(made.Vmid.Int32))
	if c.VMID == was.VMID || c.Config.Get("hostname") != "iglu-second" || !strings.Contains(c.Config.Get("description"), made.ID.String()) ||
		!strings.Contains(c.Config.Get("net0"), strings.ToUpper(network.MAC(made.ID).String())) || strings.Contains(c.Config.Get("tags"), src.ShortID.String) {
		t.Errorf("the duplicate's container: %+v", c.Config)
	}
	if got := f.events(t, id, "action.copy"); len(got) != 1 {
		t.Errorf("events on the source: %+v", got)
	}

	// Both igloos' records name the other.
	var from, to string
	if err := f.pool.QueryRow(ctx, `SELECT details_json->>'duplicated_from' FROM audit_events WHERE action = 'igloo.create' AND target_id = $1`, made.ID.String()).Scan(&from); err != nil || from != id.String() {
		t.Errorf("igloo.create names %q as its source: %v", from, err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT details_json->>'duplicate' FROM audit_events WHERE action = 'igloo.duplicate' AND target_id = $1`, id.String()).Scan(&to); err != nil || to != made.ID.String() {
		t.Errorf("igloo.duplicate names %q as its copy: %v", to, err)
	}

	// It enrols as itself, and nothing is cloned: the disk has the repositories.
	if _, err := f.Enrol(ctx, Enrolment{Source: *made.Ip, MAC: network.MAC(made.ID).String(), Key: testKey, BuildID: testBuild, CertSHA256: testCertPin}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, made.ID); status != "running" || len(d.cloned) != 0 {
		t.Errorf("the duplicate ended %s (%s) with %d clones", status, reason, len(d.cloned))
	}
	if c, _ := f.fake.Container(int(made.Vmid.Int32)); !slices.Equal(c.Snapshots, []string{"base"}) {
		t.Errorf("the duplicate's save points: %v", c.Snapshots)
	}
}

func TestAnIglooWithDrivesIsCopiedOnceItIsStopped(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	node := hostapi.NewFake()
	node.OnBind = func(vmid int, binds []hostapi.Bind) {
		v := url.Values{"delete": {"mp0"}}
		if len(binds) > 0 {
			v = url.Values{"mp0": {"/srv/iglu/drives/shared/research/ro,mp=/mnt/drives/research,backup=0,ro=1"}}
		}
		if err := f.fake.Configure(ctx, proxmox.FakeNode, vmid, v); err != nil {
			t.Error(err)
		}
	}
	research := hostapi.Drive{Source: "research", Mode: "ro"}
	if _, err := node.Mount(ctx, hostapi.MountRequest{Drive: research, Type: "nfs", Remote: "nas:/research"}); err != nil {
		t.Fatal(err)
	}
	if _, err := node.Bind(ctx, hostapi.Binds{VMID: vmid, Binds: []hostapi.Bind{{Drive: research, Name: "research"}}}); err != nil {
		t.Fatal(err)
	}
	f.Drives = &datasources.Drives{Hosts: node.Hosts(), Broker: &datasources.Broker{Checker: &datasources.Checker{
		Catalog: datasources.NewCatalog(f.pool, func() []netip.Prefix { return nil }), Access: datasources.NewAccess(f.pool), Fields: driveRules{},
		Decode: func(string, any) error { return nil },
	}}}

	if code := f.refusedCopy(t, id, "", false); code != "drives_connected" {
		t.Errorf("copying it while it runs: %s", code)
	}
	made, _ := f.duplicated(t, f.asked(t, id, "", true))
	if made.Status != "starting" {
		t.Fatalf("the duplicate is %s (%s)", made.Status, made.Error)
	}
	src := f.get(t, id)
	c, _ := f.fake.Container(vmid)
	if src.Status != "running" || c.Status != "running" || !slices.Equal(c.Snapshots, []string{"base"}) {
		t.Errorf("the source is %s (%s), its container %s with %v", src.Status, src.Error, c.Status, c.Snapshots)
	}
}

func TestASavePointIsCopiedAsItWas(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	vmid := f.vmidOf(t, id)
	snap := func(name string) {
		t.Helper()
		if _, err := f.fake.Snapshot(ctx, proxmox.FakeNode, vmid, name, ""); err != nil {
			t.Fatal(err)
		}
	}
	snap("save-20261201-100000")
	if _, err := f.fake.Resize(ctx, proxmox.FakeNode, vmid, "rootfs", "12G"); err != nil {
		t.Fatal(err)
	}
	snap("forensic-1")
	if err := f.fake.Configure(ctx, proxmox.FakeNode, vmid, url.Values{"mp0": {"/srv/iglu/drives/shared/research/ro,mp=/mnt/drives/research"}}); err != nil {
		t.Fatal(err)
	}
	snap("save-20261202-100000")
	for point, want := range map[string]string{"save-20261203-100000": "no_save_point", "forensic-1": "no_save_point", "save-20261202-100000": "save_point_drives"} {
		if code := f.refusedCopy(t, id, point, false); code != want {
			t.Errorf("copying %s: %s, want %s", point, code, want)
		}
	}

	choices, err := f.CopyChoices(ctx, f.get(t, id))
	if err != nil {
		t.Fatal(err)
	}
	usable := map[string]bool{}
	for _, p := range choices.SavePoints {
		usable[p.Name] = p.Why == ""
	}
	if !choices.NeedsStop || choices.DiskGB != 12 || choices.SavePoints[1].DiskGB != 10 || len(usable) != 3 || !usable["base"] || !usable["save-20261201-100000"] || usable["save-20261202-100000"] {
		t.Errorf("choices %+v", choices)
	}

	made, _ := f.duplicated(t, f.asked(t, id, "save-20261201-100000", false))
	if made.Status != "starting" {
		t.Fatalf("the duplicate is %s (%s)", made.Status, made.Error)
	}
	if c, _ := f.fake.Container(int(made.Vmid.Int32)); c.Config.Get("mp0") != "" {
		t.Error("the duplicate has the drive of the disk now, not of the save point")
	}
	if src := f.get(t, id); src.Status != "running" {
		t.Errorf("the source is %s (%s)", src.Status, src.Error)
	}
}

func TestASavedIglooStaysSavedWhileItIsCopied(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	if _, err := f.Park(ctx, id.String(), "idle"); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	made, _ := f.duplicated(t, f.asked(t, id, "", false))
	src := f.get(t, id)
	if made.Status != "starting" || src.Status != "saved" || !src.SavedAt.Valid {
		t.Errorf("the duplicate is %s (%s), the source %s (%s)", made.Status, made.Error, src.Status, src.Error)
	}

	// While it lasts it does not count as one being archived.
	f.exec(t, `UPDATE igloos SET status = 'saving', status_detail = $2 WHERE id = $1`, id, copyingTo+"second")
	if n, err := store.New(f.pool).Archiving(ctx, []string{copyingTo, transferringTo}); err != nil || n != 0 {
		t.Errorf("%d igloos being archived, %v", n, err)
	}
}

func TestWhatCannotBeDuplicatedSaysWhy(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	n := f.asked(t, id, "", false)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	small := n
	small.Settings = map[string]json.RawMessage{}
	for k, v := range n.Settings {
		small.Settings[k] = v
	}
	small.Settings["igloos.disk_gb"] = json.RawMessage(`4`)
	_, err := f.Create(ctx, by, small)
	if refused, ok := errors.AsType[*Refusal](err); !ok || refused.Code != "disk_too_small" {
		t.Errorf("a smaller disk = %v", err)
	}

	for status, want := range map[string]string{"saving": "", "error": "", "archived": "archived", "quarantined": "kept"} {
		f.exec(t, `UPDATE igloos SET status = $2, archived_at = CASE WHEN $2 = 'archived' THEN now() END, archive_ref = CASE WHEN $2 = 'archived' THEN 'x' ELSE '' END WHERE id = $1`, id, status)
		_, err := f.Duplicate(ctx, f.get(t, id), "", false)
		if want == "" {
			if busy, ok := errors.AsType[*Busy](err); !ok || busy.Status != status {
				t.Errorf("duplicating one that is %s = %v", status, err)
			}
			continue
		}
		if refused, ok := errors.AsType[*Refusal](err); !ok || refused.Code != want {
			t.Errorf("duplicating one that is %s = %v", status, err)
		}
	}
	f.exec(t, `UPDATE igloos SET status = 'running', archived_at = NULL, archive_ref = '', network_cut_at = now() WHERE id = $1`, id)
	if code := f.refusedCopy(t, id, "", false); code != "kept" {
		t.Errorf("one cut off from the network: %s", code)
	}
	f.exec(t, `UPDATE igloos SET network_cut_at = NULL, practice = true, practice_tutorial = 'x' WHERE id = $1`, id)
	if code := f.refusedCopy(t, id, "", false); code != "practice" {
		t.Errorf("a practice igloo: %s", code)
	}
	// Its agent would take the copy for the igloo it came from.
	f.exec(t, `UPDATE igloos SET practice = false, practice_tutorial = NULL, agent_version = 'v1.0.0', agent_protocol = 0 WHERE id = $1`, id)
	if code := f.refusedCopy(t, id, "", false); code != "old_agent" {
		t.Errorf("one with an old agent: %s", code)
	}
	f.exec(t, `UPDATE igloos SET agent_protocol = 1 WHERE id = $1`, id)
	if _, err := f.Duplicate(ctx, f.get(t, id), "", false); err != nil {
		t.Errorf("one with a current agent = %v", err)
	}
}

func TestAnApprovalMakesOneDuplicate(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	n := f.asked(t, id, "", false)
	n.ApprovedFor = f.owner
	_, err := f.Create(ctx, by, n)
	if refused, ok := errors.AsType[*Refusal](err); !ok || refused.Code != "approval_used" {
		t.Fatalf("without an approval = %v", err)
	}
	f.exec(t, `INSERT INTO download_requests (kind, igloo_id, igloo_name, requester_id, justification, files, total_bytes, checks, rules, approvals_needed, status, expires_at, link_expires_at, uses_left)
		VALUES ('duplicate', $1, 'x', $2, 'a second one', '[]', 0, '{}', '{}', 1, 'approved', now(), now() + interval '1 day', 1)`, id, f.owner)
	if _, err := f.Create(ctx, by, n); err != nil {
		t.Fatal(err)
	}
	n.Name = "third"
	_, err = f.Create(ctx, by, n)
	if refused, ok := errors.AsType[*Refusal](err); !ok || refused.Code != "approval_used" {
		t.Errorf("a second duplicate from one approval = %v", err)
	}
}

func TestJobsComeAlongTurnedOffWhenAsked(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.exec(t, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, schedule_cron, timeout_minutes, next_run_at)
		VALUES ($1, $2, 'nightly', 'scheduled', '["make"]', '/home/dev/work', '0 2 * * *', 30, now())`, id, f.owner)
	jobs := func(igloo pgtype.UUID) (n, on int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE enabled OR next_run_at IS NOT NULL) FROM jobs WHERE igloo_id = $1 AND name = 'nightly'`, igloo).Scan(&n, &on); err != nil {
			t.Fatal(err)
		}
		return n, on
	}
	n := f.asked(t, id, "", false)
	made, err := f.Create(ctx, audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := jobs(made.ID); got != 0 {
		t.Errorf("%d jobs came along unasked", got)
	}
	n.Name, n.CopyJobs = "third", true
	if made, err = f.Create(ctx, audit.Event{}, n); err != nil {
		t.Fatal(err)
	}
	if got, on := jobs(made.ID); got != 1 || on != 0 {
		t.Errorf("%d jobs came along, %d of them on", got, on)
	}
}

func TestASourceIsKeptUntilItsDuplicateIsBuilt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	made, err := f.Create(ctx, by, f.asked(t, id, "", false))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Delete(ctx, id.String(), by)
	if refused, ok := errors.AsType[*Refusal](err); !ok || refused.Code != "in_use" {
		t.Errorf("deleting the source = %v", err)
	}
	if err := f.unawaited(ctx, f.get(t, id)); err == nil {
		t.Error("the source may be archived while its duplicate waits")
	}
	f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, made.ID)
	if _, err := f.Delete(ctx, id.String(), by); err != nil {
		t.Errorf("deleting the source later = %v", err)
	}
	f.actions.Wait()
}

func TestABusySourceIsWaitedFor(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	n := f.asked(t, id, "", false)
	wait, limit := copyRetry, copyWait
	copyRetry = 10 * time.Millisecond
	t.Cleanup(func() { copyRetry, copyWait = wait, limit })

	made, err := f.Create(ctx, audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET status = 'saving' WHERE id = $1`, id)
	go func() {
		time.Sleep(100 * time.Millisecond)
		_, _ = f.pool.Exec(ctx, `UPDATE igloos SET status = 'running' WHERE id = $1`, id)
	}()
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, made.ID); status != "starting" {
		t.Errorf("the duplicate is %s (%s)", status, reason)
	}

	// Not for ever, and what is in no state to be copied is not waited for.
	copyWait = 50 * time.Millisecond
	for status, want := range map[string]string{"saving": "stayed busy", "error": "is error"} {
		f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, id)
		n.Name = "again-" + status
		if made, err = f.Create(ctx, audit.Event{}, n); err != nil {
			t.Fatal(err)
		}
		f.exec(t, `UPDATE igloos SET status = $2 WHERE id = $1`, id, status)
		if _, err := p.Next(ctx); err != nil {
			t.Fatal(err)
		}
		if got, reason := f.statusOf(t, made.ID); got != "error" || !strings.Contains(reason, want) {
			t.Errorf("with the source %s: %s (%s)", status, got, reason)
		}
	}
}

// It was asked for as the igloo was on its way to someone else.
func TestAnIglooThatChangedHandsIsNotCopiedForItsPreviousOwner(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	made, err := f.Create(ctx, audit.Event{}, f.asked(t, id, "", false))
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET owner_id = $2 WHERE id = $1`, id, f.person(t, "Rita"))
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, made.ID); status != "error" || !strings.Contains(reason, "has a new owner") {
		t.Errorf("the duplicate is %s (%s)", status, reason)
	}
	if ig := f.get(t, id); ig.Status != "running" {
		t.Errorf("the source is %s", ig.Status)
	}
}

func TestAFailedCopyLeavesTheSourceAloneAndIsToldOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	n := f.asked(t, id, "", false)
	made, err := f.Create(ctx, audit.Event{}, n)
	if err != nil {
		t.Fatal(err)
	}
	// The disk grew past the duplicate's size after it was asked for.
	if _, err := f.fake.Resize(ctx, proxmox.FakeNode, f.vmidOf(t, id), "rootfs", "64G"); err != nil {
		t.Fatal(err)
	}
	f.Notices = notify.New(f.pool)
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, made.ID); status != "error" || !strings.Contains(reason, "64 GB") {
		t.Errorf("the duplicate is %s (%s)", status, reason)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("the source is %s", status)
	}
	if got := f.told(t, notify.IglooError); len(got) != 1 || !strings.Contains(got[0], "second") {
		t.Errorf("notices %q", got)
	}
}

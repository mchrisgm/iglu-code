package igloos

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

const siteStorage = "pbs-dr"

// moveSite leaves the igloos' cluster for one that has nothing but backups of
// the given containers, two of each: a day and an hour old.
func (f *fixture) moveSite(t *testing.T, vmids ...int) {
	t.Helper()
	ctx := context.Background()
	f.fake = proxmox.NewFake(9000)
	f.fake.AddBackupStorage(siteStorage, true)
	f.pve = f.fake
	for _, vmid := range vmids {
		f.container(t, vmid, "iglu")
		f.nameIgloo(t, vmid, vmid)
		f.fake.BackUp(vmid, siteStorage, time.Now().Add(-24*time.Hour))
		f.fake.BackUp(vmid, siteStorage, time.Now().Add(-time.Hour))
		if _, err := f.fake.Delete(ctx, proxmox.FakeNode, vmid); err != nil {
			t.Fatal(err)
		}
	}
	f.exec(t, "UPDATE igloos SET vmid_at = now() - interval '2 days'")
	f.Settings = settingsMap{"backup.storage": siteStorage, "capacity.priority_groups": []string{"Traders"}}
	f.Notices = notify.New(f.pool)
}

// nameIgloo describes a container as the one of the igloo with the id of.
func (f *fixture) nameIgloo(t *testing.T, vmid, of int) {
	t.Helper()
	var id pgtype.UUID
	if err := f.pool.QueryRow(context.Background(), "SELECT id FROM igloos WHERE vmid = $1", of).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := f.fake.Configure(context.Background(), proxmox.FakeNode, vmid, url.Values{"description": {description(id, "somebody")}}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) siteBackups(t *testing.T, vmid int) int {
	t.Helper()
	all, err := f.fake.Backups(context.Background(), proxmox.FakeNode, siteStorage, vmid)
	if err != nil {
		t.Fatal(err)
	}
	return len(all)
}

func TestIgloosComeBackAtAnotherSiteFromTheirBackupsInOrder(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	vmid := int(f.get(t, id).Vmid.Int32)
	f.exec(t, "UPDATE igloos SET last_active_at = now() - interval '3 hours' WHERE id = $1", id)

	recent, saved := f.igloo(t, "recent", "running", 20051, 0), f.igloo(t, "saved-one", "saved", 20052, 0)
	f.exec(t, "UPDATE igloos SET last_active_at = now() - interval '5 hours' WHERE id = $1", saved)
	trader := f.igloo(t, "trader", "error", 20053, 0) // a server that ran at the new site found no container
	f.exec(t, `WITH u AS (INSERT INTO users (display_name) VALUES ('Tess Trader') RETURNING id),
		g AS (INSERT INTO groups (name) VALUES ('Traders') RETURNING id),
		m AS (INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM g, u)
		UPDATE igloos SET error = 'container missing', last_active_at = now() - interval '9 days', owner_id = u.id FROM u WHERE igloos.id = $1`, trader)
	f.igloo(t, "no-backup", "running", 20054, 0)
	f.igloo(t, "evidence", "quarantined", 20055, 0)
	gone := f.igloo(t, "gone-cold", "archived", 0, 0)
	f.exec(t, "UPDATE igloos SET archived_at = now(), archive_ref = 'pbs-archive:backup/ct/20056/2026-12-01T00:00:00Z' WHERE id = $1", gone)
	f.igloo(t, "taken", "stopped", 20057, 0)
	here := f.igloo(t, "already-here", "running", 20058, 0)

	f.moveSite(t, vmid, 20051, 20052, 20053, 20055)
	f.container(t, 20057, "somebody-elses")
	f.container(t, 20058, "iglu")

	list, err := f.SiteIgloos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	why := map[string]string{}
	var back []string
	for _, ig := range list {
		if ig.Backup != nil {
			back = append(back, ig.Name)
		} else {
			why[ig.Name] = ig.Why
		}
	}
	if want := []string{"trader", "recent", f.get(t, id).Name, "saved-one"}; !slices.Equal(back, want) {
		t.Errorf("the order is %v, want %v", back, want)
	}
	for name, part := range map[string]string{
		"no-backup": "no backup", "evidence": "quarantined", "gone-cold": "is not on this cluster", "taken": "container id 20057 belongs to something else",
	} {
		if !strings.Contains(why[name], part) {
			t.Errorf("%s: %q, want %q", name, why[name], part)
		}
	}
	if why["already-here"] != "" {
		t.Errorf("an igloo with its container here: %q", why["already-here"])
	}

	started, resting, err := f.BringBack(ctx, list, false, audit.Event{Details: map[string]any{"via": "iglu-admin"}})
	if err != nil || started != 3 || resting != 1 {
		t.Fatalf("BringBack = %d, %d, %v", started, resting, err)
	}
	if n := f.audits(t, "igloo.site_recovery", audit.Success); n != 4 {
		t.Errorf("%d igloo.site_recovery records", n)
	}
	if got := f.told(t, notify.IglooMoved); len(got) != 3 || !strings.Contains(got[0], "later changes") {
		t.Errorf("told %q", got)
	}
	if ig := f.get(t, here); ig.Status != "running" || ig.ArchiveRef != "" {
		t.Errorf("an igloo with its container here became %s, archive %q", ig.Status, ig.ArchiveRef)
	}
	if ig := f.get(t, saved); ig.Status != "archived" || ig.WaitAction.Valid {
		t.Errorf("a saved igloo is %s, waits for %q", ig.Status, ig.WaitAction.String)
	}

	// Again: what came back already is left alone.
	if list, err = f.SiteIgloos(ctx); err != nil || slices.ContainsFunc(list, func(ig SiteIgloo) bool { return ig.Backup != nil }) {
		t.Errorf("a second time: %+v, %v", list, err)
	}

	// The leader lets them in one after the other, and the provisioner restores
	// each under its own number.
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	for _, want := range []pgtype.UUID{trader, recent, id} {
		f.exec(t, "UPDATE igloos SET settings_json = (SELECT settings_json FROM igloos WHERE id = $2) WHERE id = $1", want, id)
		if took, err := p.Next(ctx); err != nil || !took {
			t.Fatalf("Next = %v, %v", took, err)
		}
		if ig := f.get(t, want); ig.Status != "starting" {
			t.Fatalf("%s is %s (%s), out of turn", ig.Name, ig.Status, ig.Error)
		}
	}
	ig := f.get(t, id)
	if int(ig.Vmid.Int32) != vmid || time.Since(ig.VmidAt.Time) < 47*time.Hour {
		t.Errorf("container %v since %v, want %d since two days ago", ig.Vmid, ig.VmidAt.Time, vmid)
	}
	if _, err := f.Enrol(ctx, Enrolment{Source: *ig.Ip, MAC: ig.Mac.String(), Key: testKey, BuildID: testBuild, CertSHA256: testCertPin}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	f.tend(t)
	ig = f.get(t, id)
	if ig.Status != "running" || ig.ArchiveRef != "" || ig.ArchiveIsBackup {
		t.Fatalf("at the end: %s (%s), archive %q", ig.Status, ig.Error, ig.ArchiveRef)
	}
	if own, err := f.Backups(ctx, ig); err != nil || len(own) != 2 {
		t.Errorf("its backups are %v, %v", own, err)
	}

	// Deleting one that rests in its backup takes all its backups along.
	if _, err := f.Delete(ctx, saved.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if n := f.siteBackups(t, 20052); n != 0 {
		t.Errorf("%d backups of a deleted igloo stay", n)
	}
}

func TestAnIglooKeepsItsBackupsWhenItCannotComeBackAtAnotherSite(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	vmid := int(f.get(t, id).Vmid.Int32)
	f.moveSite(t, vmid)
	list, err := f.SiteIgloos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.BringBack(ctx, list, false, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	bad := &broken{Fake: f.fake, restore: errors.New("the disk is full")}
	f.pve = bad
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	try := func() Igloo {
		t.Helper()
		if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Next(ctx); err != nil {
			t.Fatal(err)
		}
		return f.get(t, id)
	}
	if ig := try(); ig.Status != "archived" || ig.Error == "" {
		t.Fatalf("after a failed restore: %s (%s)", ig.Status, ig.Error)
	}
	// Its number was given to something else meanwhile.
	f.pve = f.fake
	f.container(t, vmid, "somebody-elses")
	if ig := try(); ig.Status != "archived" || !strings.Contains(ig.Error, "is taken on this cluster") {
		t.Errorf("with its number taken: %s (%s)", ig.Status, ig.Error)
	}
	if _, ok := f.fake.Container(vmid); !ok {
		t.Error("somebody else's container was removed")
	}
	if n := f.siteBackups(t, vmid); n != 2 {
		t.Errorf("%d of its backups are left, want 2", n)
	}
}

// Backups are filed under a container id, which another igloo may have had
// before, or since: neither's work may come back in this one.
func TestAnIglooNeverComesBackFromAnotherIgloosBackup(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	vmid := int(f.get(t, id).Vmid.Int32)
	f.moveSite(t, vmid)
	pick := func() (*Backup, string) {
		t.Helper()
		list, err := f.SiteIgloos(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("SiteIgloos = %+v, %v", list, err)
		}
		return list[0].Backup, list[0].Why
	}

	// It was made two days ago, and waited for its container until two hours
	// ago: the older backup under that id is not its own.
	f.exec(t, "UPDATE igloos SET created_at = now() - interval '2 days', vmid_at = now() - interval '2 hours'")
	newest, _ := pick()
	if newest == nil || time.Since(newest.Time) > 2*time.Hour {
		t.Fatalf("picked %+v", newest)
	}
	f.fake.Verify(newest.Volid, "failed")
	if got, why := pick(); got != nil || !strings.Contains(why, "check of its backup") {
		t.Fatalf("picked %+v (%s), an earlier igloo's or a broken one", got, why)
	}
	f.exec(t, "UPDATE igloos SET vmid_at = created_at")
	if got, _ := pick(); got == nil || got.Volid == newest.Volid {
		t.Fatalf("picked %+v, not the one before the broken one", got)
	}

	// The database is from before the igloo was deleted and its id given to
	// another, whose backup is the newest under it.
	f.container(t, vmid, "iglu;iglu-other")
	other := f.igloo(t, "other", "running", 20077, 0)
	f.nameIgloo(t, vmid, 20077)
	f.fake.BackUp(vmid, siteStorage, time.Now())
	if _, err := f.fake.Delete(ctx, proxmox.FakeNode, vmid); err != nil {
		t.Fatal(err)
	}
	f.exec(t, "DELETE FROM igloos WHERE id = $1", other)
	list, err := f.SiteIgloos(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.BringBack(ctx, list, true, audit.Event{}); err != nil {
		t.Fatal(err)
	}
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs").Next(ctx); err != nil {
		t.Fatal(err)
	}
	if ig := f.get(t, id); ig.Status != "archived" || !strings.Contains(ig.Error, "of another igloo") {
		t.Errorf("it is %s (%s) with another igloo's work", ig.Status, ig.Error)
	}
	if c, ok := f.fake.Container(vmid); ok && c.Status != "stopped" { // the archive worker removes it
		t.Errorf("the other igloo's container is %s", c.Status)
	}
}

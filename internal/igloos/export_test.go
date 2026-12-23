package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

const exportStorage = "exports"

// exporting gives the cluster an export storage and says who the admin is.
func (f *fixture) exporting(t *testing.T) (admin string) {
	t.Helper()
	f.fake.AddBackupStorage(exportStorage, false)
	f.Settings = settingsMap{"igloos.export_storage": exportStorage}
	f.Notices = notify.New(f.pool)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve-mock', true, 16, 65536, 1000, 0, now(), now(), '{local-zfs,exports}', '{}')`)
	return f.person(t, "Ada Admin")
}

// exported is the one export there is, once it has ended.
func (f *fixture) exported(t *testing.T, id pgtype.UUID, admin string) Export {
	t.Helper()
	if _, err := f.Export(t.Context(), id.String(), "They leave on Friday.", as(admin)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	return f.export(t)
}

func (f *fixture) export(t *testing.T) Export {
	t.Helper()
	all, out, err := f.Exports(t.Context())
	if err != nil || len(all) != 1 || len(out) != 0 {
		t.Fatalf("Exports = %+v, unreachable %v, %v", all, out, err)
	}
	return all[0]
}

func TestARunningIglooIsStoppedExportedAndStartedAgain(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	vmid := f.vmidOf(t, id)
	atRest := ""
	f.pve = held{f.fake, func() { c, _ := f.fake.Container(vmid); atRest = c.Status }}

	got, err := f.Export(t.Context(), id.String(), "They leave on Friday.", as(admin))
	if err != nil || got.Status != "saving" || got.StatusDetail != exportingAs {
		t.Fatalf("Export = %+v, %v", got, err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" || atRest != "stopped" {
		t.Errorf("the igloo is %s (%s), and its container was %q for the backup", status, reason, atRest)
	}
	e := f.export(t)
	if e.Status != "ready" || !strings.HasPrefix(e.File, exportStorage+":") || e.Bytes == 0 || e.Node != proxmox.FakeNode || e.Record.Reason != "They leave on Friday." || e.Record.IglooName != "enrolling" || e.ByName != "Ada Admin" {
		t.Errorf("export %+v", e)
	}
	if !strings.Contains(e.Note, "igloo enrolling") || !strings.Contains(e.Note, "template base 2026.12.1") {
		t.Errorf("the file's note %q does not say what is in it", e.Note)
	}
	if n := f.audits(t, "igloo.export", "success"); n != 1 {
		t.Errorf("%d igloo.export records", n)
	}
	if n := f.audits(t, "igloo.export_ready", "success"); n != 1 {
		t.Errorf("%d igloo.export_ready records", n)
	}
	if n := f.count(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'igloo.exported' AND title LIKE 'The export of enrolling is ready%'`, admin); n != 1 {
		t.Errorf("the admin was told %d times that it is ready", n)
	}
}

func TestAnExportOutlivesItsIglooAndBecomesAnIglooOfSomeoneElse(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	admin := f.exporting(t)
	f.exec(t, `UPDATE igloos SET repo_refs_json = '[{"provider":"github","org":"firm","repo":"risk"}]', scm_providers = '{github}' WHERE id = $1`, id)
	was := f.get(t, id)
	e := f.exported(t, id, admin)
	if _, err := f.Delete(ctx, id.String(), as(f.owner)); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if e = f.export(t); e.Status != "ready" || e.Record.IglooID.Valid || e.OwnerName != "Olga Owner" {
		t.Fatalf("after its igloo was deleted: %+v", e)
	}

	rita := f.person(t, "Rita")
	f.exec(t, `INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at) VALUES (gen_random_uuid(), $1, 'x', '[]', 'h', now())`, rita)
	n, err := f.ImportOf(e)
	if err != nil {
		t.Fatal(err)
	}
	n.Owner, n.Name, n.Reason, n.MaxIgloos, n.MaxRunning = rita, "from-olga", "Takes the work over.", 5, 5
	if n.Template != "base" || n.TemplateVersion != was.TemplateVersion || len(n.Repos) != 1 || n.Description != "Imported from an export of enrolling" {
		t.Errorf("it starts from %+v", n)
	}
	made, err := f.Create(ctx, as(admin), n)
	if err != nil || made.OwnerID.String() != rita || made.Node != proxmox.FakeNode {
		t.Fatalf("Create = %+v, %v", made, err)
	}
	if n := f.count(t, `SELECT count(*) FROM audit_events WHERE action = 'igloo.create' AND details_json->>'reason' = 'Takes the work over.'
		AND details_json->'imported'->>'igloo' = 'enrolling' AND details_json->'imported'->>'owner' = $1`, f.owner); n != 1 {
		t.Errorf("%d records of the import that say whose work it was", n)
	}
	// Its file stays while the import waits to be built.
	if got := refusedAs(f.DeleteExport(ctx, e, as(admin))); got != "in_use" {
		t.Errorf("deleting it now: %q", got)
	}
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if took, err := p.Next(ctx); err != nil || !took {
		t.Fatalf("Next = %v, %v", took, err)
	}
	if status, reason := f.statusOf(t, made.ID); status != "starting" {
		t.Fatalf("imported igloo %s (%s)", status, reason)
	}
	c, _ := f.fake.Container(f.vmidOf(t, made.ID))
	if c.Config.Get("hostname") != "iglu-from-olga" || strings.Contains(c.Config.Get("description"), id.String()) {
		t.Errorf("its container is %q, %q", c.Config.Get("hostname"), c.Config.Get("description"))
	}

	if err := f.DeleteExport(ctx, e, as(admin)); err != nil {
		t.Fatal(err)
	}
	if left, _ := f.fake.Backups(ctx, proxmox.FakeNode, exportStorage, 0); len(left) != 0 || f.count(t, `SELECT count(*) FROM igloo_exports`) != 0 {
		t.Errorf("after deleting it: files %+v", left)
	}
	if n := f.audits(t, "igloo.export_delete", "success"); n != 1 {
		t.Errorf("%d igloo.export_delete records", n)
	}
}

func TestTheNewOwnersEditorSettingsReplaceThoseOfAnImport(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id, _, _ := f.enrolled(t, &dialled{})
	f.exec(t, `UPDATE igloos SET restore_from = 'exports:x', import_node = 'pve-mock', status = 'configuring', status_detail = 'Waiting for the agent' WHERE id = $1`, id)
	f.exec(t, `INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at) VALUES (gen_random_uuid(), $1, 'x', '[]', 'h', now())`, f.owner)
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	if _, err := p.Next(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(t, `SELECT count(*) FROM igloo_personal WHERE igloo_id = $1 AND files_due AND saved_hash = ''`, id); n != 1 {
		t.Error("the disk's settings are taken for the new owner's")
	}
}

func TestWhatCannotBeExportedSaysWhy(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	try := func() string {
		_, err := f.Export(t.Context(), id.String(), "Why.", as(admin))
		f.actions.Wait()
		return refusedAs(err)
	}
	for settings, want := range map[string]string{
		`{}`: "no_export_storage",
		`{"igloos.export_storage": "exports", "backup.storage": "exports"}`:         "export_storage_shared",
		`{"igloos.export_storage": "exports", "saving.archive_storage": "exports"}`: "export_storage_shared",
	} {
		var m settingsMap
		if err := json.Unmarshal([]byte(settings), &m); err != nil {
			t.Fatal(err)
		}
		f.Settings = m
		if got := try(); got != want {
			t.Errorf("with %s: %q, want %q", settings, got, want)
		}
	}
	f.Settings = settingsMap{"igloos.export_storage": exportStorage}
	for set, want := range map[string]string{
		"practice = true, practice_tutorial = 't'": "practice",
		"quarantine_json = '{\"reason\":\"\"}'":    "kept",
		"status = 'saving'":                        "busy: saving",
		"status = 'archived'":                      "archived",
	} {
		f.exec(t, "UPDATE igloos SET "+set+" WHERE id = $1", id)
		if got := try(); got != want {
			t.Errorf("with %s: %q, want %q", set, got, want)
		}
		f.exec(t, "UPDATE igloos SET status = 'running', practice = false, practice_tutorial = NULL, quarantine_json = '{}' WHERE id = $1", id)
	}
	if n := f.count(t, `SELECT count(*) FROM igloo_exports`); n != 0 {
		t.Errorf("%d records of exports that never began", n)
	}
}

func TestAnExportThatFailsLeavesTheIglooRunningAndTellsWhoAsked(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	f.pve = &broken{Fake: f.fake, backup: errors.New("no space left on device")}
	e := f.exported(t, id, admin)
	if e.Status != "failed" || !strings.Contains(e.Record.Problem, "no space left") {
		t.Errorf("export %+v", e)
	}
	if status, _ := f.statusOf(t, id); status != "running" {
		t.Errorf("the igloo is %s", status)
	}
	if n := f.count(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'igloo.exported' AND body LIKE '%no space left%'`, admin); n != 1 {
		t.Errorf("the admin was told %d times", n)
	}
	if n := f.count(t, `SELECT count(*) FROM notifications WHERE user_id = $1`, f.owner); n != 0 {
		t.Errorf("the owner was told %d times of a failure that is not theirs", n)
	}
	if n := f.audits(t, "igloo.export_failed", "failure"); n != 1 {
		t.Errorf("%d records of the failure", n)
	}
	if err := f.DeleteExport(t.Context(), e, as(admin)); err != nil || f.count(t, `SELECT count(*) FROM igloo_exports`) != 0 {
		t.Errorf("a failed one stays listed: %v", err)
	}
}

func TestAnExportThatNoServerMakesAnyMoreHasFailed(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	f.exec(t, `INSERT INTO igloo_exports (igloo_id, igloo_name, owner_id, exported_by, reason, made_of, storage, node) VALUES ($1, 'one', $2, $3, 'Why.', '{}', 'exports', 'pve-mock')`, id, f.owner, admin)
	f.exec(t, `UPDATE igloos SET status = 'saving' WHERE id = $1`, id)
	if err := f.EndLostExports(t.Context()); err != nil || f.export(t).Status != "making" {
		t.Fatalf("while it is made: %v", err)
	}
	f.exec(t, `UPDATE igloos SET status = 'error' WHERE id = $1`, id)
	if err := f.EndLostExports(t.Context()); err != nil || f.export(t).Status != "failed" {
		t.Errorf("after the server stopped: %+v, %v", f.export(t), err)
	}
	if n := f.count(t, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'igloo.exported'`, admin); n != 1 {
		t.Errorf("the admin was told %d times", n)
	}
}

// Proxmox may finish a backup after the server that asked for it is gone.
func TestTheFileOfALostExportStaysItsOwners(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	e := f.exported(t, id, admin)
	f.exec(t, `UPDATE igloo_exports SET status = 'failed', problem = 'Iglu stopped while it was made.', file = ''`)
	lost := f.export(t)
	if lost.Status != "failed" || lost.File != e.File || lost.OwnerName != "Olga Owner" {
		t.Fatalf("it is listed as %+v", lost)
	}
	if _, err := f.ImportOf(lost); refusedAs(err) != "no_export" {
		t.Errorf("it can be imported: %v", err)
	}
	f.exec(t, `UPDATE capacity_nodes SET online = false`)
	if all, _, err := f.Exports(ctx); err != nil || len(all) != 1 || refusedAs(f.DeleteExport(ctx, all[0], as(admin))) != "unreachable" {
		t.Errorf("with its node down: %+v, %v", all, err)
	}
	f.exec(t, `UPDATE capacity_nodes SET online = true`)
	if err := f.DeleteExport(ctx, lost, as(admin)); err != nil {
		t.Fatal(err)
	}
	if left, _ := f.fake.Backups(ctx, proxmox.FakeNode, exportStorage, 0); len(left) != 0 {
		t.Errorf("its file stays: %+v", left)
	}
}

// Iglu's own backups are not exports, whatever the storage was used for before.
func TestAnOldExportStorageShowsOnlyItsExports(t *testing.T) {
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	e := f.exported(t, id, f.exporting(t))
	f.fake.BackUp(f.vmidOf(t, id), exportStorage, time.Now())
	f.Settings = settingsMap{"igloos.export_storage": "other", "backup.storage": exportStorage}
	if got := f.export(t); got.File != e.File || got.Status != "ready" {
		t.Errorf("it lists %+v", got)
	}
}

func TestTheListTellsFilesFromRecords(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	e := f.exported(t, id, admin)

	// A file that Iglu has no record of.
	f.fake.BackUp(f.vmidOf(t, id), exportStorage, time.Now().Add(-time.Hour))
	all, _, err := f.Exports(ctx)
	if err != nil || len(all) != 2 || all[1].Status != "found" || all[1].Record.ID.Valid || all[1].File == "" || all[1].Node != proxmox.FakeNode {
		t.Fatalf("Exports = %+v, %v", all, err)
	}
	if _, err := f.ImportOf(all[1]); refusedAs(err) != "" {
		t.Errorf("it can't be imported: %v", err)
	}
	if err := f.DeleteExport(ctx, all[1], as(admin)); refusedAs(err) != "not_ours" {
		t.Errorf("Iglu deletes a file that it did not write: %v", err)
	}

	// A node that is down says nothing about its files.
	f.exec(t, `UPDATE capacity_nodes SET online = false`)
	all, out, err := f.Exports(ctx)
	if err != nil || len(all) != 1 || all[0].Status != "unreachable" || len(out) != 1 || out[0] != proxmox.FakeNode {
		t.Fatalf("with its node down: %+v, %v, %v", all, out, err)
	}
	if err := f.DeleteExport(ctx, all[0], as(admin)); refusedAs(err) != "unreachable" {
		t.Errorf("its record goes while the file stays: %v", err)
	}
	// One that left the cluster will not come back with it.
	f.exec(t, `UPDATE capacity_nodes SET node = 'pve9'`)
	if all, _, err := f.Exports(ctx); err != nil || len(all) != 1 || all[0].Status != "gone" {
		t.Errorf("with its node gone: %+v, %v", all, err)
	}
	f.exec(t, `UPDATE capacity_nodes SET shared_storage_ids = '{exports}'`)
	if all, _, err := f.Exports(ctx); err != nil || len(all) != 1 || all[0].Status != "unreachable" {
		t.Errorf("with its node gone and its shared storage out of reach: %+v, %v", all, err)
	}
	f.exec(t, `UPDATE capacity_nodes SET node = 'pve-mock', shared_storage_ids = '{}', online = true`)

	// A file that someone removed.
	if _, err := f.fake.DeleteBackup(ctx, proxmox.FakeNode, exportStorage, e.File); err != nil {
		t.Fatal(err)
	}
	all, _, err = f.Exports(ctx)
	if err != nil || len(all) != 2 || all[0].Status != "gone" {
		t.Fatalf("with its file removed: %+v, %v", all, err)
	}
	if _, err := f.ImportOf(all[0]); refusedAs(err) != "no_export" {
		t.Errorf("it can still be imported: %v", err)
	}
	if err := f.DeleteExport(ctx, all[0], as(admin)); err != nil {
		t.Errorf("its record can't be removed: %v", err)
	}
}

// The export storage of one node cannot be read from another.
func TestAnImportGoesToTheNodeThatHasItsFile(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	e := f.exported(t, id, admin)
	f.fake.AddNode("pve2", 32, 128)
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids)
		VALUES ('pve2', true, 64, 262144, 1000, 0, now(), now(), '{local-zfs,exports}', '{}')`)
	n, err := f.ImportOf(e)
	if err != nil {
		t.Fatal(err)
	}
	n.Owner, n.Name, n.MaxIgloos, n.MaxRunning = f.owner, "again", 5, 5
	made, err := f.Create(ctx, as(admin), n)
	if err != nil || made.Node != proxmox.FakeNode {
		t.Errorf("placed on %q, %v", made.Node, err)
	}
	// And when it has to wait first.
	f.exec(t, `UPDATE capacity_nodes SET state = 'draining' WHERE node = 'pve-mock'`)
	n.Name = "waits"
	if made, err = f.Create(ctx, as(admin), n); err != nil || made.Status != "waiting" || !strings.Contains(made.WaitReason, "pve2 (its archive is on pve-mock)") {
		t.Fatalf("Create = %s (%s), %v", made.Status, made.WaitReason, err)
	}
	f.exec(t, `UPDATE capacity_nodes SET state = 'active'`)
	if err := f.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if ig := f.get(t, made.ID); ig.Status != "queued" || ig.Node != proxmox.FakeNode {
		t.Errorf("admitted to %q as %s", ig.Node, ig.Status)
	}
}

func TestAnImportIsHeldToItsDiskAndToAPlainContainer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	admin := f.exporting(t)
	e := f.exported(t, id, admin)
	n, err := f.ImportOf(e)
	if err != nil {
		t.Fatal(err)
	}
	n.Owner, n.Name, n.MaxIgloos, n.MaxRunning = f.owner, "again", 9, 9
	disk := n.Settings["igloos.disk_gb"]
	n.Settings["igloos.disk_gb"] = json.RawMessage("1")
	if _, err := f.Create(ctx, as(admin), n); refusedAs(err) != "disk_too_small" {
		t.Errorf("with a disk of 1 GB: %v", err)
	}
	n.Settings["igloos.disk_gb"] = disk

	// What came from outside Iglu is found out when it is restored.
	p := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs")
	n.Import.DiskGB = 0 // as nobody knows for such a file
	vmid := f.vmidOf(t, id)
	for i, c := range []struct {
		set  url.Values
		want string
	}{
		{url.Values{"mp0": {"/etc,mp=/mnt/host"}}, "mp0"},
		{url.Values{"net1": {"name=eth1,bridge=vmbr0"}}, "net1"},
		{url.Values{"hookscript": {"local:snippets/x.sh"}}, "hookscript"},
		{nil, "900 GB"},
	} {
		if c.set == nil {
			if _, err := f.fake.Resize(ctx, proxmox.FakeNode, vmid, "rootfs", "900G"); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.fake.Configure(ctx, proxmox.FakeNode, vmid, c.set); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(time.Duration(i+1) * time.Hour)
		f.fake.BackUp(vmid, exportStorage, at)
		for k := range c.set {
			if err := f.fake.Configure(ctx, proxmox.FakeNode, vmid, url.Values{"delete": {k}}); err != nil {
				t.Fatal(err)
			}
		}
		all, _ := f.fake.Backups(ctx, proxmox.FakeNode, exportStorage, 0)
		n.RestoreFrom, n.Name = all[len(all)-1].Volid, "odd-"+string(rune('a'+i))
		made, err := f.Create(ctx, audit.Event{}, n)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Next(ctx); err != nil {
			t.Fatal(err)
		}
		if status, reason := f.statusOf(t, made.ID); status != "error" || !strings.Contains(reason, c.want) {
			t.Errorf("a file with %v: %s (%s)", c.set, status, reason)
		}
		if got, _ := f.fake.Container(f.vmidOf(t, made.ID)); got.Status == "running" {
			t.Errorf("the container with %v was started", c.set)
		}
	}
}

func TestAnImportedContainerHasOnlyWhatDockerNeeds(t *testing.T) {
	have := map[string]string{"features": "nesting=1,keyctl=1", "net0": "name=eth0", "rootfs": "local:subvol-1,size=10G", "hostname": "x"}
	if err := importable(have, 105, 10); err != nil {
		t.Error(err)
	}
	have["features"] = "nesting=1,mount=nfs"
	if err := importable(have, 105, 10); err == nil || !strings.Contains(err.Error(), "mount=nfs") {
		t.Errorf("with a feature that mounts: %v", err)
	}
	have["features"], have["protection"] = "", "1"
	if err := importable(have, 105, 10); err == nil || !strings.Contains(err.Error(), "protection") {
		t.Errorf("one that Iglu could not delete: %v", err)
	}
	delete(have, "protection")
	have["dev0"] = "/dev/kvm"
	if err := importable(have, 105, 10); err == nil || !strings.Contains(err.Error(), "dev0") {
		t.Errorf("one with a device of its node: %v", err)
	}
}

func TestAnImportedVirtualMachineReachesNothingOfItsNode(t *testing.T) {
	plain := map[string]string{"agent": "1", "boot": "order=scsi0", "cores": "2", "ide2": "local-zfs:vm-105-cloudinit,media=cdrom,size=4M", "ipconfig0": "ip=10.0.0.9/24",
		"memory": "4096", "name": "x", "net0": "virtio=02:00:00:00:00:01,bridge=vmbr1", "scsi0": "local-zfs:vm-105-disk-0,iothread=1,size=20G", "scsihw": "virtio-scsi-single",
		"serial0": "socket", "smbios1": "uuid=1", "sockets": "1", "vga": "serial0", "vmgenid": "1"}
	if err := importable(plain, 105, 20); err != nil {
		t.Error(err)
	}
	if err := importable(plain, 105, 10); err == nil || !strings.Contains(err.Error(), "20 GB") {
		t.Errorf("a disk that is too large: %v", err)
	}
	for key, value := range map[string]string{
		"args": "-device vfio-pci", "hookscript": "local:snippets/x.sh", "hostpci0": "0000:01:00", "usb0": "host=1-1", "virtiofs0": "srv", "cicustom": "user=local:snippets/u.yml",
		"cipassword": "x", "sshkeys": "ssh-ed25519", "net1": "virtio,bridge=vmbr0", "serial0": "/dev/ttyS0", "serial1": "socket", "parallel0": "/dev/parport0",
		"sockets": "16", "vcpus": "64", "cpuunits": "10000", "protection": "1",
		"scsi1": "local-zfs:vm-105-disk-1,size=1G", "scsi0": "/dev/sda", "efidisk0": "local-zfs:vm-200-disk-0", "ide2": "local:iso/x.iso,media=cdrom", "virtio0": "local-zfs:vm-105-disk-0",
	} {
		have := maps.Clone(plain)
		have[key] = value
		if err := importable(have, 105, 20); err == nil || !strings.Contains(err.Error(), key+" ") {
			t.Errorf("%s=%s: %v", key, value, err)
		}
	}
	delete(plain, "scsi0")
	if err := importable(plain, 105, 20); err == nil {
		t.Error("one without a disk is taken")
	}
}

func TestAVirtualMachineIsExportedAndImported(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	f.keepPrograms(t, id)
	_, err := f.Finish(ctx, id.String(), Finish{Keep: 5, Anyway: true}, audit.Event{})
	f.done(t, id, err, "saved")
	admin := f.exporting(t)
	e := f.exported(t, id, admin)
	if e.Status != "ready" || !proxmox.VMBackup(e.File) || !strings.Contains(string(e.Record.MadeOf), `"disk_gb": 20`) {
		t.Fatalf("the export is %+v, made of %s", e, e.Record.MadeOf)
	}
	if ig := f.get(t, id); ig.Status != "saved" || !ig.ProgramsPoint.Valid {
		t.Errorf("the igloo is %s, its programs in %q", ig.Status, ig.ProgramsPoint.String)
	}
	n, err := f.ImportOf(e)
	if err != nil {
		t.Fatal(err)
	}
	n.Owner, n.Name, n.MaxIgloos, n.MaxRunning = f.person(t, "Rita"), "again", 9, 9
	n.Settings["igloos.disk_gb"] = json.RawMessage("20")
	made, err := f.Create(ctx, as(admin), n)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewProvisioner(f.Service, testNetwork, "iglu", "local-zfs").Next(ctx); err != nil {
		t.Fatal(err)
	}
	ig := f.get(t, made.ID)
	if ig.Status != "starting" || ig.WorkspaceKind != KindLinuxVM || ig.ProgramsPoint.Valid || !ig.HadAdmin {
		t.Fatalf("the import is a %s, %s (%s)", ig.WorkspaceKind, ig.Status, ig.Error)
	}
	if c := f.guest(t, made.ID); !c.VM || c.Config.Get("name") != "iglu-again" || c.Status != "running" {
		t.Errorf("the import's guest: %+v", c)
	}
}

package igloos

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// builtVM builds an igloo from a virtual machine template through to running.
func builtVM(t *testing.T, d *dialled) (*fixture, pgtype.UUID) {
	t.Helper()
	f := newFixture(t, 20000, 20099)
	f.vm = true
	return f, f.built(t, d)
}

// bothKinds runs a test on a container and on a virtual machine.
func bothKinds(t *testing.T, test func(*testing.T, *fixture)) {
	t.Helper()
	for kind, vm := range map[string]bool{"container": false, "virtual machine": true} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t, 20000, 20099)
			f.vm = vm
			test(t, f)
		})
	}
}

func (f *fixture) guest(t *testing.T, id pgtype.UUID) proxmox.FakeContainer {
	t.Helper()
	c, ok := f.fake.Container(f.vmidOf(t, id))
	if !ok {
		t.Fatal("the igloo has no guest on Proxmox")
	}
	return c
}

// keepPrograms gives the igloo the policy that saves running programs.
func (f *fixture) keepPrograms(t *testing.T, id pgtype.UUID) {
	t.Helper()
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"saving.vm_ram_snapshots": true}' WHERE id = $1`, id)
}

// done waits for the action that was asked for and checks where it ended.
func (f *fixture) done(t *testing.T, id pgtype.UUID, err error, want string) Igloo {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != want {
		t.Fatalf("status %s (%s), want %s", status, reason, want)
	}
	return f.get(t, id)
}

func TestAVirtualMachineIsBuiltAsAContainerIs(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	c := f.guest(t, id)
	if !c.VM || f.get(t, id).WorkspaceKind != KindLinuxVM {
		t.Fatal("the igloo is not a virtual machine")
	}
	for key, want := range map[string]string{
		"name": "iglu-enrolling", "cores": "1", "memory": "2048", "onboot": "0", "ciupgrade": "0", "agent": "1",
		"net0":      "virtio=" + strings.ToUpper(network.MAC(id).String()) + ",bridge=vmbr1,firewall=1",
		"ipconfig0": "ip=10.77.0.3/24,gw=10.77.0.1", "nameserver": "10.77.0.1",
	} {
		if got := c.Config.Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if c.Disks["scsi0"] != "20G" || c.Allowed != "10.77.0.3" || c.Firewall.Get("policy_out") != "DROP" || len(c.Rules) != 5 {
		t.Errorf("disk %s, allowed address %q, firewall %v with %d rules", c.Disks["scsi0"], c.Allowed, c.Firewall, len(c.Rules))
	}

	f.pve = noDelete{f.fake}
	_, err := f.Delete(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "error")
	if got := f.guest(t, id).Config.Get("name"); !strings.HasPrefix(got, "iglu-deleting-") {
		t.Errorf("the virtual machine being deleted is named %q", got)
	}
}

// A VM that did not take its address could never check in, so the build says
// why instead of waiting.
func TestAVirtualMachineWithAnotherAddressFailsItsBuild(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	f.vm = true
	f.agentWait, f.retry = 30*time.Millisecond, 10*time.Millisecond
	p := f.provisioning(t)
	f.fake.Address = "10.77.0.200"
	id := f.queue(t, "lost", "2026.12.1", size(1, 2048, 30, false))
	if _, err := p.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "error" || !strings.Contains(reason, "took the address 10.77.0.200 instead of 10.77.0.3") {
		t.Errorf("status %s (%s)", status, reason)
	}
}

func TestFinishKeepsRunningProgramsWherePolicyLetsIt(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	f.keepPrograms(t, id)
	_, err := f.Finish(ctx, id.String(), Finish{Keep: 5, Anyway: true}, audit.Event{})
	ig := f.done(t, id, err, "saved")
	points, err := f.SavePoints(ctx, ig)
	if err != nil || len(points) != 2 || !points[1].Programs || ig.ProgramsPoint.String != points[1].Name {
		t.Fatalf("save points %+v, programs in %q, %v", points, ig.ProgramsPoint.String, err)
	}
	if c := f.guest(t, id); c.Status != "stopped" {
		t.Errorf("the virtual machine is %s after Finish", c.Status)
	}

	_, err = f.Start(ctx, id.String(), audit.Event{})
	ig = f.done(t, id, err, "running")
	if c := f.guest(t, id); !slices.Equal(c.RolledBack, []string{points[1].Name}) || c.Status != "running" || ig.ProgramsPoint.Valid {
		t.Errorf("resumed from %v, %s, programs still in %q", c.RolledBack, c.Status, ig.ProgramsPoint.String)
	}
}

func TestASavedVirtualMachineStartsAfreshWhenItsProgramsCannotGoOn(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change string
		saved  bool // with its programs
	}{
		"policy off":    {`UPDATE igloos SET settings_json = settings_json - 'saving.vm_ram_snapshots'`, false},
		"more memory":   {`UPDATE igloos SET settings_json = settings_json || '{"igloos.memory_mb": 8192}'`, true},
		"a bigger disk": {`UPDATE igloos SET settings_json = settings_json || '{"igloos.disk_gb": 60}'`, true},
	} {
		t.Run(name, func(t *testing.T) {
			f, id := builtVM(t, &dialled{})
			f.keepPrograms(t, id)
			if !c.saved {
				f.exec(t, c.change)
			}
			_, err := f.Finish(ctx, id.String(), Finish{Keep: 5, Anyway: true}, audit.Event{})
			if ig := f.done(t, id, err, "saved"); ig.ProgramsPoint.Valid != c.saved {
				t.Fatalf("programs in %q", ig.ProgramsPoint.String)
			}
			if c.saved {
				f.exec(t, c.change)
			}
			_, err = f.Start(ctx, id.String(), audit.Event{})
			f.done(t, id, err, "running")
			if g := f.guest(t, id); len(g.RolledBack) != 0 || g.Status != "running" {
				t.Errorf("went back to %v, %s", g.RolledBack, g.Status)
			}
		})
	}
}

// An emergency stop or a time limit parks an igloo; its programs are kept as
// at Finish, and going back to such a save point leaves a stopped igloo so.
func TestAParkedVirtualMachineKeepsItsProgramsAndRestoresStopped(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	f.keepPrograms(t, id)
	_, err := f.act(ctx, id.String(), audit.Event{}, f.parking("idle"))
	ig := f.done(t, id, err, "saved")
	name := ig.ProgramsPoint.String
	if !strings.HasPrefix(name, autoPrefix) {
		t.Fatalf("programs in %q", name)
	}
	_, err = f.Start(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "running")
	_, err = f.Stop(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "stopped")

	f.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "stop all", nil }
	var refused *Refusal
	if _, err = f.Restore(ctx, id.String(), name, audit.Event{}); !errors.As(err, &refused) || refused.Code != "frozen" {
		t.Errorf("programs run during a freeze: %v", err)
	}
	f.Frozen = nil
	_, err = f.Restore(ctx, id.String(), name, audit.Event{})
	f.done(t, id, err, "stopped")
	if g := f.guest(t, id); g.Status != "stopped" || len(g.RolledBack) != 2 {
		t.Errorf("%s after going back to %v", g.Status, g.RolledBack)
	}

	_, err = f.Start(ctx, id.String(), audit.Event{})
	f.done(t, id, err, "running")
	started := f.guest(t, id)
	_, err = f.Restore(ctx, id.String(), name, audit.Event{})
	f.done(t, id, err, "running")
	if g := f.guest(t, id); len(g.RolledBack) != len(started.RolledBack)+1 || g.Status != "running" {
		t.Errorf("%s after going back to %v", g.Status, g.RolledBack)
	}
}

func TestADrainMovesAVirtualMachineWhileItRuns(t *testing.T) {
	ctx := context.Background()
	for name, shared := range map[string]bool{"shared storage": true, "a node's own storage": false} {
		t.Run(name, func(t *testing.T) {
			d := &dialled{}
			f, id := builtVM(t, d)
			if shared {
				f.fake.ShareStorage()
			}
			f.fake.AddNode("pve2", 32, 128)
			f.Settings = settingsMap{"cluster.pve_storage": "local-zfs"}
			f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen, storage_ids, shared_storage_ids, template_vmids, state, drain_at)
				VALUES ('pve-mock', true, 4, 16384, 1000, 0, now(), now(), '{local-zfs}', '{}', '{9000}', 'draining', now()),
				       ('pve2', true, 32, 131072, 1000, 0, now(), now(), '{local-zfs}', '{}', '{}', 'active', NULL)`)
			before := len(d.rotations)
			_, err := f.MoveOff(ctx, id.String(), audit.Event{})
			ig := f.done(t, id, err, "running")
			vmid := f.vmidOf(t, id)
			want, restarts := strconv.Itoa(vmid)+":pve-mock>pve2+", 0
			if !shared { // a save point there cannot move along with a running one
				want, restarts = strings.TrimSuffix(want, "+"), 1
			}
			if ig.Node != "pve2" || !slices.Equal(f.fake.Migrated, []string{want}) || len(d.rotations)-before != restarts {
				t.Errorf("on %s after %v, %d restarts", ig.Node, f.fake.Migrated, len(d.rotations)-before)
			}
		})
	}
}

func TestEveryVersionOfATemplateIsOfOneKind(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	tpl := Template{ID: "machine", Version: "1", Name: "Machine", Flavour: "linux-vm", VMID: 9100, BuildID: "b1", Kind: KindLinuxVM}
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err != nil {
		t.Fatal(err)
	}
	tpl.Version, tpl.VMID, tpl.Kind = "2", 9101, ""
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err == nil || !strings.Contains(err.Error(), "of another kind") {
		t.Errorf("a container version of a virtual machine template = %v", err)
	}
	tpl.Kind = "vm_windows"
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err == nil {
		t.Error("a Windows template was registered, which Iglu cannot run yet")
	}
	tpl.Kind = KindLinuxVM
	if err := RegisterTemplate(ctx, f.pool, tpl, testKey); err != nil {
		t.Errorf("a second version of the same kind = %v", err)
	}
}

// Proxmox copies the disk of a running VM as it is, and only some storages
// copy one of its snapshots.
func TestARunningVirtualMachineIsCopiedWithoutASnapshot(t *testing.T) {
	ctx := context.Background()
	d := &dialled{}
	f, id := builtVM(t, d)
	if _, err := f.fake.Snapshot(ctx, proxmox.FakeNode, f.vmidOf(t, id), "save-20261201-100000", ""); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE igloos SET settings_json = settings_json || '{"igloos.disk_gb": 20}' WHERE id = $1`, id) // its template's
	made, _ := f.duplicated(t, f.asked(t, id, "", false))
	src, c := f.guest(t, id), f.guest(t, made.ID)
	if made.Status != "starting" || made.WorkspaceKind != KindLinuxVM || !c.VM || c.Config.Get("name") != "iglu-second" || c.Disks["scsi0"] != "20G" {
		t.Fatalf("the duplicate is %s (%s): %+v", made.Status, made.Error, c)
	}
	if src.Status != "running" || len(src.Snapshots) != 2 || f.get(t, id).Status != "running" {
		t.Errorf("the source is %s with %v", src.Status, src.Snapshots)
	}

	why := func(want string) {
		t.Helper()
		choices, err := f.CopyChoices(ctx, f.get(t, id))
		if err != nil || choices.DiskGB != 20 || len(choices.SavePoints) != 2 || choices.SavePoints[1].Why != want {
			t.Errorf("choices %+v, %v; want %q", choices, err, want)
		}
	}
	why("storage")
	if code := f.refusedCopy(t, id, "save-20261201-100000", false); code != "save_point_storage" {
		t.Errorf("copying a save point on ZFS: %s", code)
	}
	f.fake.SnapshotCopies = true
	why("")
	n := f.asked(t, id, "save-20261201-100000", false)
	n.Name = "third"
	if made, _ := f.duplicated(t, n); made.Status != "starting" {
		t.Errorf("the copy of a save point is %s (%s)", made.Status, made.Error)
	}
}

func TestSavedProgramsDoNotGoToANewOwner(t *testing.T) {
	ctx := context.Background()
	f, id := builtVM(t, &dialled{})
	f.keepPrograms(t, id)
	_, err := f.Finish(ctx, id.String(), Finish{Keep: 5, Anyway: true}, audit.Event{})
	ig := f.done(t, id, err, "saved")
	if points, err := f.ProgramPoints(ctx, ig); err != nil || len(points) != 1 {
		t.Fatalf("save points with programs: %v, %v", points, err)
	}
	f.Now = func() time.Time { return time.Now().Add(time.Minute) } // the next save point has another name
	o, to := f.offered(t, id)
	ig = f.accepted(t, o, to)
	if ig.OwnerID.String() != to.ID || ig.Status != "saved" || ig.ProgramsPoint.Valid {
		t.Fatalf("the igloo is %s's, %s (%s), its programs in %q", ig.OwnerID.String(), ig.Status, ig.Error, ig.ProgramsPoint.String)
	}
	points, err := f.SavePoints(ctx, ig)
	if err != nil || len(points) != 2 || points[1].Programs || points[1].Note != "Saved by Iglu before a transfer" {
		t.Errorf("save points %+v, %v", points, err)
	}
	if c := f.guest(t, id); c.Config.Get("name") != "iglu-"+ig.Name || c.Config.Has("hostname") || !strings.Contains(c.Config.Get("tags"), tagOf(ig.OwnerID)) {
		t.Errorf("the virtual machine is %v", c.Config)
	}
}

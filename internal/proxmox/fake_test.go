package proxmox

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTheFakeRunsAContainerThroughItsLife(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	must := func(upid string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Wait(ctx, upid); err != nil {
			t.Fatal(err)
		}
	}
	must(f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-demo", Pool: "iglu"}))
	if err := f.Configure(ctx, FakeNode, 20001, url.Values{"memory": {"4096"}, "tags": {"iglu;iglu-1234abcd"}}); err != nil {
		t.Fatal(err)
	}
	must(f.Resize(ctx, FakeNode, 20001, "rootfs", "20G"))
	must(f.Start(ctx, FakeNode, 20001))
	vms, _ := f.Resources(ctx, "vm")
	if r := vms[1]; r.MaxMem != 4096<<20 || r.MaxDisk != 20<<30 || r.Mem <= 0 || r.Mem > r.MaxMem || r.CPU <= 0 || r.CPU > 1 {
		t.Errorf("a running container's usage = %+v", r)
	}
	must(f.Snapshot(ctx, FakeNode, 20001, "base", ""))
	if _, err := f.Delete(ctx, FakeNode, 20001); err == nil {
		t.Error("a running container was deleted")
	}
	must(f.Shutdown(ctx, FakeNode, 20001, 30*time.Second))
	must(f.Rollback(ctx, FakeNode, 20001, "base"))

	c, ok := f.Container(20001)
	if !ok || c.Config.Get("memory") != "4096" || c.Disks["rootfs"] != "20G" || len(c.Snapshots) != 1 || c.Pool != "iglu" {
		t.Fatalf("container = %+v", c)
	}
	vms, _ = f.Resources(ctx, "vm")
	if len(vms) != 2 || vms[1].Tags != "iglu;iglu-1234abcd" || vms[1].Status != "stopped" || vms[1].CPU != 0 || vms[1].Uptime != 0 {
		t.Errorf("resources = %+v", vms)
	}
	must(f.Delete(ctx, FakeNode, 20001))
	if _, ok := f.Container(20001); ok {
		t.Error("the container is still there")
	}
}

func TestTheFakeRefusesWhatProxmoxRefuses(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	if _, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 9000}); err == nil {
		t.Error("cloned onto a taken id")
	}
	if _, err := f.Start(ctx, FakeNode, 9000); err == nil {
		t.Error("started a template")
	}
	var pe *Error
	if _, err := f.Start(ctx, FakeNode, 1); !errors.As(err, &pe) || pe.Kind != Failed {
		t.Errorf("starting a missing container gave %v", err)
	}
	if err := f.Configure(ctx, FakeNode, 9000, url.Values{"features": {"nesting=1,keyctl=1"}}); !errors.As(err, &pe) || pe.Kind != Denied {
		t.Errorf("an API token set keyctl: %v", err)
	}
	if err := f.Configure(ctx, FakeNode, 9000, url.Values{"features": {"nesting=1"}}); err != nil {
		t.Errorf("nesting refused: %v", err)
	}
	if err := CheckStorage(ctx, f, "local-zfs"); err != nil {
		t.Error(err)
	}

	// Copying an igloo: a running container only from a snapshot, and never
	// one that binds a folder of its node, at the time of the snapshot too.
	clone := func(newID int, snapshot string) error {
		_, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 20001, NewID: newID, Snapshot: snapshot})
		return err
	}
	set := func(values url.Values) {
		if err := f.Configure(ctx, FakeNode, 20001, values); err != nil {
			t.Fatal(err)
		}
	}
	for _, do := range []func() (string, error){
		func() (string, error) {
			return f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 20001})
		},
		func() (string, error) { return f.Snapshot(ctx, FakeNode, 20001, "plain", "") },
		func() (string, error) { return f.Start(ctx, FakeNode, 20001) },
	} {
		if _, err := do(); err != nil {
			t.Fatal(err)
		}
	}
	if err := clone(20002, ""); err == nil || !strings.Contains(err.Error(), "only possible from a snapshot") {
		t.Errorf("a running container was cloned without a snapshot: %v", err)
	}
	if err := clone(20002, "none"); err == nil {
		t.Error("cloned from a snapshot that is not there")
	}
	set(url.Values{"mp0": {"/srv/iglu/drives/x,mp=/mnt/drives/x"}, "cores": {"8"}})
	if _, err := f.Snapshot(ctx, FakeNode, 20001, "drives", ""); err != nil {
		t.Fatal(err)
	}
	if err := clone(20002, "drives"); err == nil || !strings.Contains(err.Error(), "type bind") {
		t.Errorf("a container with a bind mount was cloned: %v", err)
	}
	if err := clone(20002, "plain"); err != nil {
		t.Errorf("a snapshot from before the bind mount: %v", err)
	}
	if c, _ := f.Container(20002); c.Config.Has("mp0") || c.Config.Get("cores") == "8" || len(c.Snapshots) != 0 {
		t.Errorf("the clone has the container's configuration, not the snapshot's: %+v", c)
	}
	if err := CheckStorage(ctx, f, "local"); err == nil {
		t.Error("directory storage accepted")
	}

	// Only a stopped container without snapshots becomes a template, once.
	if _, err := f.MakeTemplate(ctx, FakeNode, 20001); err == nil {
		t.Error("a running container became a template")
	}
	if _, err := f.MakeTemplate(ctx, FakeNode, 20002); err != nil {
		t.Errorf("a stopped container: %v", err)
	}
	if c, _ := f.Container(20002); !c.Template {
		t.Error("the container is no template")
	}
	if _, err := f.MakeTemplate(ctx, FakeNode, 20002); err == nil {
		t.Error("a template became a template again")
	}
	if _, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 20002, NewID: 20003}); err != nil {
		t.Errorf("cloning the new template: %v", err)
	}
}

func TestFakeRollsBackOnlyToTheMostRecentSnapshot(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	upid, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err == nil {
		err = f.Wait(ctx, upid)
	}
	for _, name := range []string{"base", "save-1"} {
		if err == nil {
			_, err = f.Snapshot(ctx, FakeNode, 20001, name, "note "+name)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Snapshot(ctx, FakeNode, 20001, "bad name", ""); err == nil {
		t.Error("a name with a space was taken")
	}
	if _, err := f.Rollback(ctx, FakeNode, 20001, "base"); err == nil || !strings.Contains(err.Error(), "not most recent") {
		t.Errorf("rollback past a later snapshot = %v", err)
	}
	if _, err := f.DeleteSnapshot(ctx, FakeNode, 20001, "save-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Rollback(ctx, FakeNode, 20001, "base"); err != nil {
		t.Fatal(err)
	}
	got, err := f.Snapshots(ctx, FakeNode, 20001)
	if err != nil || len(got) != 1 || got[0].Name != "base" || got[0].Description != "note base" {
		t.Errorf("snapshots %+v, %v", got, err)
	}
}

func TestFakeRRDDataIsSteadyAndQuietWhenStopped(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	upid, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Wait(ctx, upid); err != nil {
		t.Fatal(err)
	}
	if err := f.Configure(ctx, FakeNode, 20001, url.Values{"cores": {"2"}, "memory": {"4096"}}); err != nil {
		t.Fatal(err)
	}
	stopped, err := f.RRDData(ctx, FakeNode, 20001, "hour")
	if err != nil || len(stopped) != 60 {
		t.Fatalf("hour = %d points, %v", len(stopped), err)
	}
	last := stopped[len(stopped)-1]
	if *last.CPU != 0 || *last.NetIn != 0 || *last.MaxMem != 4096<<20 || *last.MaxCPU != 2 {
		t.Errorf("stopped sample %+v", last)
	}
	if stopped[1].Time-stopped[0].Time != 60 {
		t.Errorf("hour samples are %d s apart", stopped[1].Time-stopped[0].Time)
	}
	if _, err := f.RRDData(ctx, FakeNode, 20001, "fortnight"); err == nil {
		t.Error("an unknown timeframe was accepted")
	}
	if _, err := f.RRDData(ctx, FakeNode, 99999, "hour"); err == nil {
		t.Error("a missing container answered")
	}
}

func TestTaggedFindsContainersCarryingATag(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	for vmid, tags := range map[int]string{20001: "iglu;iglu-gpu", 20002: "iglu", 20003: "iglu-gpu2"} {
		upid, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: vmid, Hostname: "x"})
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Wait(ctx, upid)
		if err := f.Configure(ctx, FakeNode, vmid, url.Values{"tags": {tags}}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Tagged(ctx, f, "iglu-gpu")
	if err != nil || len(got) != 1 || got[0] != 20001 {
		t.Errorf("Tagged = %v %v", got, err)
	}
}

func TestTheFakeKeepsContainersOnTheirNodeAndMigratesThem(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	f.AddNode("pve2", 16, 64)
	if _, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 20001, Hostname: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Migrate(ctx, MigrateRequest{Node: FakeNode, VMID: 20001, Target: "pve2"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := f.Container(20001); c.Node != "pve2" {
		t.Errorf("moved to %q", c.Node)
	}
	if _, err := f.Start(ctx, FakeNode, 20001); err == nil {
		t.Error("a container is reached on its own node only")
	}
	if _, err := f.Start(ctx, "pve2", 20001); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Migrate(ctx, MigrateRequest{Node: "pve2", VMID: 20001, Target: FakeNode}); err == nil {
		t.Error("a running container does not move")
	}
	if _, err := f.Stop(ctx, "pve2", 20001); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Migrate(ctx, MigrateRequest{Node: "pve2", VMID: 20001, Target: FakeNode}); err != nil {
		t.Fatal(err)
	}
	f.SetNodeStatus("pve2", "offline")
	if _, err := f.Migrate(ctx, MigrateRequest{Node: FakeNode, VMID: 20001, Target: "pve2"}); err == nil {
		t.Error("no move to an offline node")
	}
	c, _ := f.Container(20001)
	if c.Node != FakeNode || c.Status != "stopped" || len(f.Migrated) != 2 {
		t.Errorf("after the moves: %+v %v", c, f.Migrated)
	}
	nodes, _ := f.Resources(ctx, "node")
	vms, _ := f.Resources(ctx, "vm")
	if len(nodes) != 2 || nodes[1].Status != "offline" || !vms[0].Template {
		t.Errorf("resources: %+v %+v", nodes, vms)
	}
}

func TestTheFakeBacksUpOneContainerAndRestoresItUnderAnotherId(t *testing.T) {
	ctx := context.Background()
	f := NewFake(9000)
	if _, err := f.Backup(ctx, BackupRequest{Node: FakeNode, VMID: 9000, Storage: "pbs", Mode: "stop"}); err == nil {
		t.Error("a backup on a storage that does not exist was made")
	}
	f.AddBackupStorage("pbs", true)
	upid, err := f.Backup(ctx, BackupRequest{Node: FakeNode, VMID: 9000, Storage: "pbs", Mode: "stop", Notes: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Wait(ctx, upid); err != nil {
		t.Fatal(err)
	}
	all, err := f.Backups(ctx, FakeNode, "pbs", 9000)
	if err != nil || len(all) != 1 || all[0].Notes != "kept" {
		t.Fatalf("%+v, %v", all, err)
	}
	if _, err := f.Restore(ctx, RestoreRequest{Node: FakeNode, VMID: 101, Volid: all[0].Volid}); err != nil {
		t.Fatal(err)
	}
	if c, ok := f.Container(101); !ok || c.Disks["rootfs"] != "8G" {
		t.Errorf("restored %+v", c)
	}
}

// A new igloo gets the lowest free number, which is often a deleted one's.
func TestTheFakeBacksUpANewContainerWithADeletedOnesNumber(t *testing.T) {
	ctx := t.Context()
	f := NewFake(9000)
	job := url.Values{"vmid": {"101"}, "storage": {"pbs"}}
	backups := func() int {
		t.Helper()
		if _, err := f.BackupJobs(ctx); err != nil { // as Iglu does before it changes any
			t.Fatal(err)
		}
		all, err := f.Backups(ctx, FakeNode, "pbs", 101)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	created := func() {
		t.Helper()
		if _, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9000, NewID: 101}); err != nil {
			t.Fatal(err)
		}
	}
	f.AddBackupStorage("pbs", true)
	created()
	if err := f.SetBackupJob(ctx, "daily", job, false); err != nil {
		t.Fatal(err)
	}
	if n := backups(); n != 1 {
		t.Fatalf("a container a job names has %d backups", n)
	}
	if _, err := f.Delete(ctx, FakeNode, 101); err != nil {
		t.Fatal(err)
	}
	created() // the job names 101 as before, so nothing changes it
	if n := backups(); n != 2 {
		t.Errorf("%d backups with number 101: the new container has none of its own", n)
	}
	if n := backups(); n != 2 {
		t.Errorf("%d backups: each look made one", n)
	}
}

func TestTheFakesVMsKeepTheirMemoryAndMoveWhileRunning(t *testing.T) {
	ctx := context.Background()
	f := NewFake()
	f.AddVMTemplate(9100)
	f.AddNode("pve-two", 16, 64)
	must := func(upid string, err error) {
		t.Helper()
		if err == nil {
			err = f.Wait(ctx, upid)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9100, NewID: 30001, Hostname: "iglu-a"}); err == nil {
		t.Fatal("a VM template was cloned as a container")
	}
	must(f.Clone(ctx, CloneRequest{Node: FakeNode, Template: 9100, VM: true, NewID: 30001, Hostname: "iglu-a"}))
	cfg, _ := f.Config(ctx, FakeNode, 30001)
	if !IsVM(cfg) || cfg["name"] != "iglu-a" || cfg[SystemDisk(true)] == "" {
		t.Fatalf("config %v", cfg)
	}
	if err := f.Configure(ctx, FakeNode, 30001, url.Values{"swap": {"0"}}); err == nil {
		t.Fatal("a VM took a container's setting")
	}
	must(f.Start(ctx, FakeNode, 30001))
	if got, _ := f.Resources(ctx, "vm"); got[1].Type != "qemu" || got[1].ID != "qemu/30001" {
		t.Fatalf("listed as %+v", got[1])
	}
	must(f.Migrate(ctx, MigrateRequest{Node: FakeNode, VMID: 30001, Target: "pve-two", Online: true}))
	if vm, _ := f.Container(30001); vm.Status != "running" || vm.Node != "pve-two" {
		t.Fatalf("after the move: %+v", vm)
	}

	must(f.SnapshotRAM(ctx, "pve-two", 30001, "save-1", ""))
	must(f.Stop(ctx, "pve-two", 30001))
	must(f.Rollback(ctx, "pve-two", 30001, "save-1"))
	if vm, _ := f.Container(30001); vm.Status != "running" {
		t.Fatal("a VM returned to a snapshot with its memory does not run")
	}
	// Its save point is on local storage now, which cannot follow a running VM.
	upid, err := f.Migrate(ctx, MigrateRequest{Node: "pve-two", VMID: 30001, Target: FakeNode, Online: true})
	if err != nil || f.Wait(ctx, upid) == nil {
		t.Fatalf("moved online with a snapshot on local storage: %v", err)
	}
	f.ShareStorage()
	must(f.Migrate(ctx, MigrateRequest{Node: "pve-two", VMID: 30001, Target: FakeNode, Online: true}))
}

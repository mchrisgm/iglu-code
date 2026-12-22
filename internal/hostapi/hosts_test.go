package hostapi

import (
	"context"
	"errors"
	"testing"
)

func TestParseNodesReadsNamesAndManagementAddresses(t *testing.T) {
	nodes, err := ParseNodes(" pve1=10.0.10.11, pve2=[fd00::12] ")
	if err != nil || nodes["pve1"] != "10.0.10.11:8790" || nodes["pve2"] != "[fd00::12]:8790" || len(nodes) != 2 {
		t.Fatalf("nodes = %v, %v", nodes, err)
	}
	for _, bad := range []string{"pve1", "pve1=", "=10.0.0.1", "pve1=host.example", "pve1=10.0.0.1,pve1=10.0.0.2", "pve 1=10.0.0.1"} {
		if _, err := ParseNodes(bad); err == nil {
			t.Errorf("ParseNodes(%q) accepted", bad)
		}
	}
	if nodes, err := ParseNodes(""); err != nil || len(nodes) != 0 {
		t.Errorf("empty = %v, %v", nodes, err)
	}
}

func TestHostsRefuseANodeWithNoHelper(t *testing.T) {
	hosts := Dial(map[string]string{"pve1": "10.0.10.11:8790"}, nil, nil, nil)
	if h, err := hosts("pve1"); err != nil || h == nil {
		t.Fatalf("pve1 = %v, %v", h, err)
	}
	if _, err := hosts("pve9"); !errors.Is(err, ErrNoHelper) {
		t.Errorf("pve9 = %v", err)
	}
	var none Hosts
	if _, err := none.For("pve1"); !errors.Is(err, ErrNoHelper) {
		t.Errorf("no hosts = %v", err)
	}
}

func TestTheFakeKeepsMountsLikeTheHelper(t *testing.T) {
	f := NewFake()
	ctx := context.Background()
	if _, err := f.Mount(ctx, MountRequest{Drive: Drive{Source: "Bad", Mode: "ro"}, Type: "smb"}); err == nil {
		t.Error("a bad slug mounted")
	}
	if err := f.PutCredential(ctx, "c1", "username=a"); err != nil {
		t.Fatal(err)
	}
	path, err := f.Mount(ctx, MountRequest{Drive: Drive{Source: "research", Mode: "ro"}, Type: "smb", Remote: "//fs/r", Credential: "c1"})
	if err != nil || path != DrivesRoot+"/shared/research/ro" {
		t.Fatalf("mount = %q, %v", path, err)
	}
	if f.Credentials() != 0 {
		t.Error("the credential outlived its mount")
	}
	if m, _ := f.ListMounts(ctx); len(m) != 1 || m[0].Source != "//fs/r" || !m[0].ReadOnly {
		t.Errorf("mounts = %+v", m)
	}
	if err := f.Unmount(ctx, Drive{Source: "research", Mode: "ro"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.ListMounts(ctx); len(m) != 0 {
		t.Errorf("after unmount = %+v", m)
	}
	_ = f.FlushFlows(ctx, Flows{Igloo: "10.1.0.5", Target: "10.2.0.9"})
	if fl := f.Flushed(); len(fl) != 1 || fl[0].Target != "10.2.0.9" {
		t.Errorf("flushed = %+v", fl)
	}
}

func TestASubpathHasItsOwnMountAndBindsOnlyWhenMounted(t *testing.T) {
	if p, err := (Drive{Source: "research", Mode: "ro", Sub: "shared"}).Path(); err != nil || p != DrivesRoot+"/shared/research/ro+shared" {
		t.Errorf("shared sub = %q, %v", p, err)
	}
	if p, _ := (Drive{Source: "team", Igloo: "7f3a9c1e-2b4d-4e6f-8a0b-1c2d3e4f5a6b", Mode: "rw", Sub: "q4"}).Path(); p != DrivesRoot+"/igloo-7f3a9c1e-2b4d-4e6f-8a0b-1c2d3e4f5a6b/team+q4" {
		t.Errorf("igloo sub = %q", p)
	}
	for _, b := range []Bind{
		{Drive: Drive{Source: "research", Mode: "ro"}, Name: "other"},
		{Drive: Drive{Source: "research", Mode: "ro"}, Name: "research/../x"},
		{Drive: Drive{Source: "research", Mode: "ro", Sub: "Bad"}, Name: "research/bad"},
	} {
		if b.Check() == nil {
			t.Errorf("%+v passed", b)
		}
	}
	f := NewFake()
	ctx := context.Background()
	b := Bind{Drive: Drive{Source: "scratch", Mode: "rw"}, Name: "scratch"}
	if _, err := f.Bind(ctx, Binds{VMID: 101, Binds: []Bind{b}}); err == nil {
		t.Error("an unmounted drive was bound")
	}
	_, _ = f.Mount(ctx, MountRequest{Drive: b.Drive, Type: "nfs", Remote: "nas:/scratch"})
	if changed, err := f.Bind(ctx, Binds{VMID: 101, Binds: []Bind{b}}); err != nil || !changed {
		t.Errorf("bind = %v, %v", changed, err)
	}
	if changed, _ := f.Bind(ctx, Binds{VMID: 101, Binds: []Bind{b}}); changed {
		t.Error("the same binds changed")
	}
}

func TestDriveAtReadsAPathBack(t *testing.T) {
	for _, d := range []Drive{
		{Source: "research", Mode: "ro"},
		{Source: "research", Mode: "rw", Sub: "q4-close"},
		{Source: "team-share", Igloo: "7f3a9c1e-2b4d-4e6f-8a0b-1c2d3e4f5a6b", Mode: "ro", Sub: "x"},
	} {
		p, _ := d.Path()
		if got, ok := DriveAt(p); !ok || got != d {
			t.Errorf("DriveAt(%s) = %+v, %v", p, got, ok)
		}
	}
	for _, p := range []string{"/etc/passwd", DrivesRoot + "/shared/research", DrivesRoot + "/igloo-nope/x", DrivesRoot + "/shared/r/ro/extra"} {
		if _, ok := DriveAt(p); ok {
			t.Errorf("DriveAt(%s) found a drive", p)
		}
	}
}

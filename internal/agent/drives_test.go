package agent

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// table stands in for the kernel's mounts: it does what mount and umount are asked.
type table struct {
	mounts []hostapi.Mount
	ran    []string
	asked  []string // the sources whose sign-in was asked for
	files  []string // the credentials that mount read
	refuse string   // a remote that mount fails on
	silent string   // a path that does not answer
}

func (k *table) run(_ context.Context, name string, args ...string) error {
	k.ran = append(k.ran, name+" "+strings.Join(args, " "))
	path := args[len(args)-1]
	if name == "umount" {
		k.mounts = slices.DeleteFunc(k.mounts, func(m hostapi.Mount) bool { return m.Path == path })
		return nil
	}
	remote, opts := args[len(args)-2], strings.Split(args[3], ",")
	for _, o := range opts {
		if file, ok := strings.CutPrefix(o, "credentials="); ok {
			b, err := os.ReadFile(file) //nolint:gosec // the test's own folder
			if err != nil {
				return err
			}
			k.files = append(k.files, string(b))
		}
	}
	if remote == k.refuse {
		return errors.New("exit status 32: mount error(13): Permission denied")
	}
	if _, err := os.Stat(path); err != nil {
		return err
	}
	k.mounts = append(k.mounts, hostapi.Mount{Path: path, FSType: "cifs", Source: remote, ReadOnly: slices.Contains(opts, "ro")})
	return nil
}

func (k *table) paths(root string) (out []string) {
	for _, m := range k.mounts {
		out = append(out, strings.TrimPrefix(m.Path, root)+" "+m.Source)
	}
	slices.Sort(out)
	return out
}

func testDrives(t *testing.T) (*Drives, *table) {
	t.Helper()
	k, dir := &table{}, t.TempDir()
	return &Drives{
		File: filepath.Join(dir, "drives.json"), Root: filepath.Join(dir, "mnt"), Creds: filepath.Join(dir, "run"), Run: k.run,
		Mounts: func() ([]hostapi.Mount, error) {
			out := slices.Clone(k.mounts)
			for i := range out {
				out[i].Stale = out[i].Path == k.silent
			}
			return out, nil
		},
		Broker: func(_ context.Context, r agentapi.DataCredentialRequest) (int, []byte, error) {
			k.asked = append(k.asked, r.Source+" "+r.Purpose)
			if r.Source == "ended" {
				return http.StatusForbidden, []byte(`{"message":"Your access to this source has ended."}`), nil
			}
			return http.StatusOK, []byte(`{"username":"svc","password":"s3cret"}`), nil
		},
	}, k
}

func drive(slug, mode string, shares ...agentapi.DriveShare) agentapi.DataSource {
	return agentapi.DataSource{Slug: slug, Name: slug, Type: "smb", Environment: "prod", Classification: "internal", Mode: mode, AuthMode: "service",
		Settings: map[string]string{"domain": "FIRM"}, Shares: shares}
}

func folderAt(sub, remote string) agentapi.DriveShare {
	return agentapi.DriveShare{Sub: sub, Remote: remote, Version: "3.1.1", NoDFS: true}
}

func TestAVirtualMachineMountsItsDrives(t *testing.T) {
	ctx := context.Background()
	d, k := testDrives(t)
	give := func(sources ...agentapi.DataSource) {
		t.Helper()
		if err := d.Set(sources); err != nil {
			t.Fatal(err)
		}
		d.Bring(ctx)
	}

	// A container's agent is never given anything to mount, and leaves its mounts alone.
	k.mounts = []hostapi.Mount{{Path: d.Root + "/bound", FSType: "cifs", Source: "//files/bound"}}
	give(agentapi.DataSource{Slug: "bound", Type: "smb"})
	if len(k.ran) != 0 || len(d.Problems()) != 0 {
		t.Fatalf("in a container: %q", k.ran)
	}
	k.mounts = nil

	give(drive("research", "read", folderAt("", "//files/research")), drive("team", "read_write", folderAt("q4", "//files/team/Q4"), folderAt("rates", "//files/team/Rates")))
	if got := k.paths(d.Root); !slices.Equal(got, []string{"/research //files/research", "/team/q4 //files/team/Q4", "/team/rates //files/team/Rates"}) {
		t.Fatalf("mounted %q", got)
	}
	if !slices.Equal(k.asked, []string{"research mount", "team mount"}) {
		t.Errorf("asked for %q", k.asked)
	}
	if k.files[0] != "username=svc\npassword=s3cret\ndomain=FIRM\n" {
		t.Errorf("signed in with %q", k.files[0])
	}
	if left, err := os.ReadDir(d.Creds); err != nil || len(left) != 0 {
		t.Errorf("a sign-in outlived its mount: %v, %v", left, err)
	}
	if !strings.Contains(k.ran[0], "vers=3.1.1,sign,nodfs,ro,") || !strings.Contains(k.ran[0], "uid=1000,gid=1000,") || !strings.Contains(k.ran[0], "nosuid,nodev,noexec") ||
		!strings.Contains(k.ran[1], ",rw,") {
		t.Errorf("ran %q", k.ran)
	}

	// Nothing to do: nobody's sign-in is asked for again. Neither by an agent
	// that has started again and finds the mounts there.
	k.ran, k.asked = nil, nil
	d.Bring(ctx)
	again := &Drives{File: d.File, Root: d.Root, Creds: d.Creds, Run: d.Run, Mounts: d.Mounts, Broker: d.Broker}
	again.Bring(ctx)
	if len(k.ran)+len(k.asked) != 0 {
		t.Errorf("again: %q %q", k.ran, k.asked)
	}

	// Read-only now, one folder fewer, and one whose server is silent.
	k.silent = d.Root + "/research"
	give(drive("research", "read", folderAt("", "//files/research")), drive("team", "read", folderAt("q4", "//files/team/Q4")))
	if got := k.paths(d.Root); !slices.Equal(got, []string{"/research //files/research", "/team/q4 //files/team/Q4"}) || !k.mounts[1].ReadOnly {
		t.Errorf("mounted %+v", k.mounts)
	}
	if _, err := os.Stat(d.Root + "/team/rates"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its folder is still there: %v", err)
	}
	if p := d.Problems(); len(p) != 1 || !strings.Contains(p["research"], "not answering") {
		t.Errorf("problems %v", p)
	}

	// What cannot be mounted says why, and is tried again.
	k.silent, k.refuse = "", "//files/hr"
	give(drive("hr", "read", folderAt("", "//files/hr")), drive("ended", "read", folderAt("", "//files/ended")))
	if p := d.Problems(); !strings.Contains(p["hr"], "Permission denied") || p["ended"] != "Your access to this source has ended." || len(k.mounts) != 0 {
		t.Errorf("problems %v, mounted %+v", p, k.mounts)
	}
	k.refuse = ""
	d.Bring(ctx)
	if p := d.Problems(); p["hr"] != "" || len(k.mounts) != 1 {
		t.Errorf("problems %v, mounted %+v", p, k.mounts)
	}

	give()
	if left, err := os.ReadDir(d.Root); err != nil || len(left)+len(k.mounts)+len(d.Problems()) != 0 {
		t.Errorf("after the last was detached: %v, %+v, %v", left, k.mounts, err)
	}
}

func TestAnotherShareAtTheSamePlaceIsMountedAnew(t *testing.T) {
	d, k := testDrives(t)
	for _, remote := range []string{"//files/research", "//files2/research"} {
		if err := d.Set([]agentapi.DataSource{drive("research", "read", folderAt("", remote))}); err != nil {
			t.Fatal(err)
		}
		d.Bring(context.Background())
		if got := k.paths(d.Root); !slices.Equal(got, []string{"/research " + remote}) {
			t.Errorf("mounted %q, want %s", got, remote)
		}
	}
}

package hostd

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

const pctConfig = `arch: amd64
cores: 2
mp0: /srv/iglu/drives/shared/old/ro,mp=/mnt/drives/old,backup=0,replicate=0,ro=1
mp1: /opt/admin-tools,mp=/opt/tools
mp3: /srv/iglu/drives/shared/research/ro,mp=/mnt/drives/research,backup=0,replicate=0,ro=1
rootfs: local-lvm:vm-101-disk-0,size=8G
`

func binding(t *testing.T) (*Server, *ran) {
	t.Helper()
	s, r := mounting(t)
	s.Root = "/srv/iglu/drives" // the test mount table's paths
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		r.cmds = append(r.cmds, append([]string{name}, args...))
		return []byte(pctConfig), nil
	}
	return s, r
}

func TestBindDrivesKeepsWhatMatchesAndTouchesOnlyItsOwnMountPoints(t *testing.T) {
	s, r := binding(t)
	research := hostapi.Bind{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "research"}
	team := hostapi.Bind{Drive: hostapi.Drive{Source: "team", Igloo: "7f3a9c1e-2b4d-4e6f-8a0b-1c2d3e4f5a6b", Mode: "rw"}, Name: "team"}
	// team is not in the mount table, so it cannot be bound.
	if rec := post(t, s.Handler(), "bind_drives", hostapi.Binds{VMID: 101, Binds: []hostapi.Bind{research, team}}); rec.Code != http.StatusConflict {
		t.Fatalf("unmounted drive: %d %s", rec.Code, rec.Body)
	}
	r.cmds = nil
	rec := post(t, s.Handler(), "bind_drives", hostapi.Binds{VMID: 101, Binds: []hostapi.Bind{research}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"changed":true`) {
		t.Fatalf("bind: %d %s", rec.Code, rec.Body)
	}
	got := []string{}
	for _, c := range r.cmds {
		got = append(got, strings.Join(c, " "))
	}
	want := []string{"pct config 101", "pct set 101 --delete mp0"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("ran\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBindDrivesAddsAtTheFirstFreeMountPoint(t *testing.T) {
	s, r := binding(t)
	rw := hostapi.Bind{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "research"}
	// A second name for the same mount: added at mp0 once mp0 (old) is gone.
	again := hostapi.Bind{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "research/all"}
	rec := post(t, s.Handler(), "bind_drives", hostapi.Binds{VMID: 101, Binds: []hostapi.Bind{rw, again}})
	if rec.Code != http.StatusOK {
		t.Fatalf("bind: %d %s", rec.Code, rec.Body)
	}
	last := strings.Join(r.cmds[len(r.cmds)-1], " ")
	if last != "pct set 101 --mp0 /srv/iglu/drives/shared/research/ro,mp=/mnt/drives/research/all,ro=1,backup=0,replicate=0" {
		t.Errorf("last = %s", last)
	}
}

func TestBindDrivesRefusesWhatItCannotCheck(t *testing.T) {
	s, _ := binding(t)
	for name, b := range map[string]hostapi.Binds{
		"vmid":      {VMID: 7},
		"name":      {VMID: 101, Binds: []hostapi.Bind{{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "../etc"}}},
		"twice":     {VMID: 101, Binds: []hostapi.Bind{{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "research"}, {Drive: hostapi.Drive{Source: "research", Mode: "rw"}, Name: "research"}}},
		"not yours": {VMID: 101, Binds: []hostapi.Bind{{Drive: hostapi.Drive{Source: "research", Mode: "ro"}, Name: "other"}}},
	} {
		if rec := post(t, s.Handler(), "bind_drives", b); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

package hostd

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// containerMounts is a container's /proc/self/mountinfo with research bound, and
// team bound and already closed.
const containerMounts = `120 1 0:44 / / rw,relatime - zfs subvol-101-disk-0 rw
130 120 0:52 / /mnt/drives/research ro,nosuid,nodev,noexec - cifs //files.firm.example/research ro
131 120 0:53 / /mnt/drives/team rw,nosuid,nodev,noexec - cifs //files.firm.example/team rw
140 131 0:60 / /mnt/drives/team ro,nosuid,nodev,noexec - tmpfs iglu-suspended ro,size=4k,mode=000
`

func holding(t *testing.T) (*Server, *ran) {
	t.Helper()
	s, r := mounting(t)
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		r.cmds = append(r.cmds, append([]string{name}, args...))
		return []byte(containerMounts), nil
	}
	return s, r
}

func ranLines(r *ran) string {
	var got []string
	for _, c := range r.cmds {
		got = append(got, strings.Join(c, " "))
	}
	return strings.Join(got, "\n")
}

func TestSuspendLaysAnEmptyFolderOverAnOpenDriveOnly(t *testing.T) {
	s, r := holding(t)
	if rec := post(t, s.Handler(), "suspend_mount", hostapi.Hold{VMID: 101, Name: "research"}); rec.Code != http.StatusNoContent {
		t.Fatalf("suspend: %d %s", rec.Code, rec.Body)
	}
	want := "pct exec 101 -- cat /proc/self/mountinfo\n" +
		"pct exec 101 -- mount -t tmpfs -o ro,nosuid,nodev,noexec,mode=0,size=4k iglu-suspended /mnt/drives/research"
	if got := ranLines(r); got != want {
		t.Errorf("ran\n%s\nwant\n%s", got, want)
	}
	r.cmds = nil
	if rec := post(t, s.Handler(), "suspend_mount", hostapi.Hold{VMID: 101, Name: "team"}); rec.Code != http.StatusNoContent {
		t.Fatalf("suspend again: %d %s", rec.Code, rec.Body)
	}
	if got := ranLines(r); got != "pct exec 101 -- cat /proc/self/mountinfo" {
		t.Errorf("a closed drive was closed again:\n%s", got)
	}
}

func TestResumeLiftsOnlyItsOwnCover(t *testing.T) {
	s, r := holding(t)
	if rec := post(t, s.Handler(), "resume_mount", hostapi.Hold{VMID: 101, Name: "team"}); rec.Code != http.StatusNoContent {
		t.Fatalf("resume: %d %s", rec.Code, rec.Body)
	}
	if got := ranLines(r); !strings.HasSuffix(got, "pct exec 101 -- umount /mnt/drives/team") {
		t.Errorf("ran\n%s", got)
	}
	r.cmds = nil
	// research is open: unmounting there would take the drive itself away.
	if rec := post(t, s.Handler(), "resume_mount", hostapi.Hold{VMID: 101, Name: "research"}); rec.Code != http.StatusNoContent {
		t.Fatalf("resume open: %d %s", rec.Code, rec.Body)
	}
	if got := ranLines(r); got != "pct exec 101 -- cat /proc/self/mountinfo" {
		t.Errorf("an open drive was unmounted:\n%s", got)
	}
}

func TestHoldRefusesBadNamesAndUnboundDrives(t *testing.T) {
	s, r := holding(t)
	for _, h := range []hostapi.Hold{{VMID: 101, Name: "../etc"}, {VMID: 7, Name: "research"}} {
		if rec := post(t, s.Handler(), "suspend_mount", h); rec.Code != http.StatusBadRequest {
			t.Errorf("%+v: %d", h, rec.Code)
		}
	}
	if rec := post(t, s.Handler(), "suspend_mount", hostapi.Hold{VMID: 101, Name: "other"}); rec.Code != http.StatusConflict {
		t.Errorf("unbound: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(ranLines(r), "mount -t") {
		t.Errorf("mounted for a refused request:\n%s", ranLines(r))
	}
}

package hostd

import (
	"bufio"
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// suspended is the source of the empty tmpfs laid over a closed drive.
const suspended = "iglu-suspended"

// suspendMount closes a drive in a running container outside its hours
// window (spec §8.4). A bind mount cannot be taken out of a running
// container, so an empty, read-only tmpfs is mounted over it instead. It
// runs inside the container through pct exec, as the container's own
// unprivileged root: nothing of the container's runs with the node's rights.
func (s *Server) suspendMount(w http.ResponseWriter, r *http.Request) { s.hold(w, r, true) }

// resumeMount takes that tmpfs away again, and only that: an open drive is
// left alone.
func (s *Server) resumeMount(w http.ResponseWriter, r *http.Request) { s.hold(w, r, false) }

func (s *Server) hold(w http.ResponseWriter, r *http.Request, closing bool) {
	var h hostapi.Hold
	if !decode(w, r, &h) {
		return
	}
	if err := h.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	vmid := strconv.Itoa(h.VMID)
	target := hostapi.DriveMount + "/" + h.Name
	out, err := s.Output(r.Context(), "pct", "exec", vmid, "--", "cat", "/proc/self/mountinfo")
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the container's mounts cannot be read: "+err.Error())
		return
	}
	top, ok := topMount(out, target)
	if !ok {
		refuse(w, r, http.StatusConflict, h.Name+" is not bound in the container")
		return
	}
	covered := top == "tmpfs "+suspended
	switch {
	case closing && !covered:
		err = s.Run(r.Context(), "pct", "exec", vmid, "--", "mount", "-t", "tmpfs", "-o", "ro,nosuid,nodev,noexec,mode=0,size=4k", suspended, target)
	case !closing && covered:
		err = s.Run(r.Context(), "pct", "exec", vmid, "--", "umount", target)
	}
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the drive could not be changed: "+err.Error())
		return
	}
	done(r, "vmid", h.VMID, "name", h.Name, "changed", closing != covered)
	w.WriteHeader(http.StatusNoContent)
}

// topMount returns "<fstype> <source>" of the last mount at target in a
// mountinfo listing: the one a path there reaches.
func topMount(mountinfo []byte, target string) (string, bool) {
	var top string
	found := false
	sc := bufio.NewScanner(bytes.NewReader(mountinfo))
	for sc.Scan() {
		left, right, ok := strings.Cut(sc.Text(), " - ")
		f, g := strings.Fields(left), strings.Fields(right)
		if !ok || len(f) < 5 || len(g) < 2 || f[4] != target {
			continue
		}
		top, found = g[0]+" "+g[1], true
	}
	return top, found
}

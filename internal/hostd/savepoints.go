package hostd

import (
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// guestDisk is a container disk or VM disk on a Proxmox ZFS storage. A
// template's is basevol-<vmid>-disk-<n> and has no igloo.
var guestDisk = regexp.MustCompile(`/(?:subvol|vm)-([0-9]{1,9})-(?:disk-[0-9]+|(state)-.+)$`)

// savePointSizes reads what each container's snapshots take (spec §5.8).
// Proxmox does not say it for containers, but ZFS keeps it per dataset
// (zfsprops(7), usedbysnapshots). The memory in a VM's snapshot is a volume of
// its own, vm-<vmid>-state-<snapshot>.
// shortcut: other storage has no such number, so a node without ZFS answers
// none; add LVM-thin when an installation uses it.
func (s *Server) savePointSizes(w http.ResponseWriter, r *http.Request) {
	if !decode(w, r, &struct{}{}) {
		return
	}
	raw, err := s.Output(r.Context(), "zfs", "list", "-H", "-p", "-t", "filesystem,volume", "-o", "name,usedbysnapshots,used")
	if err != nil && !noZFS(err) {
		refuse(w, r, http.StatusBadGateway, "the save point sizes cannot be read: "+err.Error())
		return
	}
	out := []hostapi.SavePoints{}
	at := map[int]int{}
	for line := range strings.Lines(string(raw)) {
		cols := strings.Fields(line)
		if len(cols) != 3 {
			continue
		}
		m, used := guestDisk.FindStringSubmatch(cols[0]), cols[1]
		if m != nil && m[2] != "" {
			used = cols[2]
		}
		bytes, err := strconv.ParseInt(used, 10, 64)
		if m == nil || err != nil || bytes <= 0 {
			continue
		}
		vmid, _ := strconv.Atoi(m[1])
		i, ok := at[vmid]
		if !ok {
			i = len(out)
			at[vmid] = i
			out = append(out, hostapi.SavePoints{VMID: vmid})
		}
		out[i].Bytes += bytes
	}
	done(r, "containers", len(out))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// noZFS says a node has no ZFS: no zfs command, or its kernel modules are not
// loaded (libzfs_error_init), which a node with a ZFS storage always has.
func noZFS(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "ZFS modules")
}

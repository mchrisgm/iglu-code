package hostd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// Output runs a command with its arguments, never through a shell, and
// returns what it printed, or its error message when it fails.
func Output(ctx context.Context, name string, args ...string) ([]byte, error) {
	limit := 256 << 20 // a template scanner's report; as much as Iglu reads of one
	if name == "pct" && len(args) > 0 && args[0] == "exec" {
		limit = 1 << 20 // printed by a program the container's root chose
	}
	out, said := &capped{max: limit, refuse: true}, &capped{max: maxSaid}
	err := run(ctx, out, said, name, args)
	if out.refused {
		return nil, fmt.Errorf("it printed more than %d MB", limit>>20)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out.kept[:min(len(out.kept), maxSaid)])+string(said.kept)))
	}
	return out.kept, nil
}

// maxMountPoints is how many mpN keys a container can have (mp0 to mp255).
const maxMountPoints = 256

// mountPoint is one mpN line of `pct config`, as much of it as bind needs.
type mountPoint struct {
	key, volume, mp string
	ro              bool
}

// mountPoints reads the mpN lines of `pct config <vmid>`.
func mountPoints(out []byte) map[string]mountPoint {
	have := map[string]mountPoint{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		key, value, ok := strings.Cut(sc.Text(), ": ")
		if !ok || !strings.HasPrefix(key, "mp") {
			continue
		}
		if _, err := strconv.Atoi(key[2:]); err != nil {
			continue
		}
		parts := strings.Split(value, ",")
		m := mountPoint{key: key, volume: strings.TrimPrefix(parts[0], "volume=")}
		for _, opt := range parts[1:] {
			switch k, v, _ := strings.Cut(opt, "="); k {
			case "mp":
				m.mp = v
			case "ro":
				m.ro = v == "1"
			}
		}
		have[key] = m
	}
	return have
}

// bindDrives makes a container's mount points under /mnt/drives match the
// request: one per drive, its host mount read-only when the drive is ro
// (spec §8.5). Every other mount point is left as it is.
func (s *Server) bindDrives(w http.ResponseWriter, r *http.Request) {
	var b hostapi.Binds
	if !decode(w, r, &b) {
		return
	}
	if b.VMID < 100 || b.VMID > 999999999 {
		refuse(w, r, http.StatusBadRequest, "the vmid must be a Proxmox container id")
		return
	}
	want := map[string]mountPoint{} // by mp
	for _, x := range b.Binds {
		if err := x.Check(); err != nil {
			refuse(w, r, http.StatusBadRequest, err.Error())
			return
		}
		volume, _ := x.Path()
		mp := hostapi.DriveMount + "/" + x.Name
		if _, twice := want[mp]; twice {
			refuse(w, r, http.StatusBadRequest, x.Name+" is named twice")
			return
		}
		want[mp] = mountPoint{volume: volume, mp: mp, ro: x.Mode == "ro"}
	}
	vmid := strconv.Itoa(b.VMID)
	s.mu.Lock() // a mount or unmount cannot run between the check and the bind
	defer s.mu.Unlock()
	for _, x := range b.Binds {
		path, _ := s.path(x.Drive)
		if ok, err := s.mounted(path); err != nil || !ok {
			refuse(w, r, http.StatusConflict, x.Name+" is not mounted on this node")
			return
		}
	}
	out, err := s.Output(r.Context(), "pct", "config", vmid)
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the container's configuration cannot be read: "+err.Error())
		return
	}
	have := mountPoints(out)
	var drop []string
	for key, m := range have {
		if !strings.HasPrefix(m.mp, hostapi.DriveMount+"/") {
			continue // not Iglu's
		}
		if w, ok := want[m.mp]; ok && w.volume == m.volume && w.ro == m.ro {
			delete(want, m.mp)
			continue
		}
		drop = append(drop, key)
		delete(have, key)
	}
	changed := len(drop) > 0 || len(want) > 0
	if len(drop) > 0 {
		if err := s.Run(r.Context(), "pct", "set", vmid, "--delete", strings.Join(drop, ",")); err != nil {
			refuse(w, r, http.StatusBadGateway, "the old drive mount points could not be removed: "+err.Error())
			return
		}
	}
	n := 0
	for _, mp := range slices.Sorted(maps.Keys(want)) {
		m := want[mp]
		for ; n < maxMountPoints && have["mp"+strconv.Itoa(n)].key != ""; n++ {
		}
		if n == maxMountPoints {
			refuse(w, r, http.StatusConflict, "the container has no free mount point")
			return
		}
		key := "mp" + strconv.Itoa(n)
		ro := "0"
		if m.ro {
			ro = "1"
		}
		value := m.volume + ",mp=" + m.mp + ",ro=" + ro + ",backup=0,replicate=0"
		if err := s.Run(r.Context(), "pct", "set", vmid, "--"+key, value); err != nil {
			refuse(w, r, http.StatusBadGateway, "the drive could not be bound: "+err.Error())
			return
		}
		have[key] = mountPoint{key: key}
	}
	done(r, "vmid", b.VMID, "binds", len(b.Binds), "removed", len(drop), "changed", changed)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hostapi.Bound{Changed: changed})
}

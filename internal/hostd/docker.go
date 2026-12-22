package hostd

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// setDocker gives a container the two feature flags docker needs, or takes
// them away (spec §12.2). Proxmox lets only root@pam change keyctl, so Iglu's
// API token cannot. It turns them on only for an unprivileged container that
// carries Iglu's tag; every other guest on the node is refused.
func (s *Server) setDocker(w http.ResponseWriter, r *http.Request) {
	var d hostapi.Docker
	if !decode(w, r, &d) {
		return
	}
	if d.VMID < 100 || d.VMID > 999999999 {
		refuse(w, r, http.StatusBadRequest, "the vmid must be a Proxmox container id")
		return
	}
	vmid := strconv.Itoa(d.VMID)
	s.mu.Lock() // pct locks the configuration; a bind at the same moment would fail
	defer s.mu.Unlock()
	out, err := s.Output(r.Context(), "pct", "config", vmid)
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the container's configuration cannot be read: "+err.Error())
		return
	}
	have := map[string]string{}
	for line := range strings.Lines(string(out)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), ": "); ok {
			have[key] = value
		}
	}
	flags := strings.Split(have["features"], ",")
	args := []string{"set", vmid, "--features", "nesting=1,keyctl=1"}
	same := slices.Contains(flags, "nesting=1") && slices.Contains(flags, "keyctl=1")
	if !d.On {
		args, same = []string{"set", vmid, "--delete", "features"}, have["features"] == ""
	} else if have["unprivileged"] != "1" || !slices.Contains(strings.Split(have["tags"], ";"), "iglu") {
		refuse(w, r, http.StatusConflict, "only an unprivileged igloo can have docker")
		return
	}
	if !same {
		if err := s.Run(r.Context(), "pct", args...); err != nil {
			refuse(w, r, http.StatusBadGateway, "the container's features could not be set: "+err.Error())
			return
		}
	}
	done(r, "vmid", d.VMID, "on", d.On, "changed", !same)
	w.WriteHeader(http.StatusNoContent)
}

package hostd

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// members is the part of pmxcfs's /etc/pve/.members that adopt_guest reads:
// this node's name, whether its partition has quorum, and who is online.
type members struct {
	NodeName string `json:"nodename"`
	Cluster  struct {
		Quorate int `json:"quorate"`
	} `json:"cluster"`
	NodeList map[string]struct {
		Online int `json:"online"`
	} `json:"nodelist"`
}

// adoptGuest moves a container's configuration from a failed node to this
// one, Proxmox's documented manual recovery for a guest on shared storage
// (spec §15.3). It refuses unless this node's partition has quorum and the
// cluster sees the other node offline; Iglu has the admin confirm that node
// is powered off, since quorum alone does not stop its guests.
func (s *Server) adoptGuest(w http.ResponseWriter, r *http.Request) {
	var a hostapi.Adopt
	if !decode(w, r, &a) {
		return
	}
	if err := a.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	pve := s.PVE
	if pve == "" {
		pve = "/etc/pve"
	}
	raw, err := os.ReadFile(filepath.Join(pve, ".members")) //nolint:gosec // a fixed pmxcfs file
	var m members
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil || m.NodeName == "" {
		slog.Error("the cluster members cannot be read", "error", fmt.Sprint(err))
		http.Error(w, "the cluster members cannot be read", http.StatusInternalServerError)
		return
	}
	from, ok := m.NodeList[a.From]
	switch {
	case a.From == m.NodeName:
		refuse(w, r, http.StatusConflict, "this node cannot adopt its own container")
		return
	case m.Cluster.Quorate != 1:
		refuse(w, r, http.StatusConflict, "this node's part of the cluster has no quorum")
		return
	case !ok:
		refuse(w, r, http.StatusConflict, a.From+" is not a member of the cluster")
		return
	case from.Online != 0:
		refuse(w, r, http.StatusConflict, a.From+" is still online")
		return
	}
	name := fmt.Sprintf("%d.conf", a.VMID)
	for _, kind := range []string{"lxc", "qemu-server"} { // containers, virtual machines
		dst := filepath.Join(pve, "nodes", m.NodeName, kind, name)
		err = os.Rename(filepath.Join(pve, "nodes", a.From, kind, name), dst)
		if err == nil {
			break
		}
		if _, here := os.Stat(dst); errors.Is(err, os.ErrNotExist) && here == nil {
			done(r, "vmid", a.VMID, "from", a.From, "already", true)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			break
		}
	}
	if err != nil {
		slog.Error("a container could not be adopted", "vmid", a.VMID, "from", a.From, "error", err.Error())
		http.Error(w, "the container could not be adopted", http.StatusInternalServerError)
		return
	}
	done(r, "vmid", a.VMID, "from", a.From)
	w.WriteHeader(http.StatusNoContent)
}

package hostd

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestAdoptMovesAConfigOnlyFromAnOfflineNodeWithQuorum(t *testing.T) {
	pve := t.TempDir()
	for _, n := range []string{"pve1", "pve2"} {
		for _, kind := range []string{"lxc", "qemu-server"} {
			if err := os.MkdirAll(filepath.Join(pve, "nodes", n, kind), 0o750); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, conf := range []string{"lxc/20001.conf", "qemu-server/20003.conf"} {
		if err := os.WriteFile(filepath.Join(pve, "nodes", "pve1", conf), []byte("hostname: a\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	members := func(quorate, online int) {
		t.Helper()
		body := `{"nodename": "pve2", "version": 3, "cluster": {"name": "c", "version": 2, "nodes": 2, "quorate": ` + strconv.Itoa(quorate) + `},
"nodelist": {"pve1": {"id": 1, "online": ` + strconv.Itoa(online) + `, "ip": "10.0.0.1"}, "pve2": {"id": 2, "online": 1}}}`
		if err := os.WriteFile(filepath.Join(pve, ".members"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{PVE: pve}
	h := s.Handler()
	for _, c := range []struct {
		quorate, online int
		a               hostapi.Adopt
		want            int
	}{
		{1, 1, hostapi.Adopt{VMID: 20001, From: "pve1"}, http.StatusConflict},            // still online
		{0, 0, hostapi.Adopt{VMID: 20001, From: "pve1"}, http.StatusConflict},            // no quorum here
		{1, 0, hostapi.Adopt{VMID: 20001, From: "pve2"}, http.StatusConflict},            // itself
		{1, 0, hostapi.Adopt{VMID: 20001, From: "pve9"}, http.StatusConflict},            // not a member
		{1, 0, hostapi.Adopt{VMID: 20001, From: "../x"}, http.StatusBadRequest},          // not a name
		{1, 0, hostapi.Adopt{VMID: 1, From: "pve1"}, http.StatusBadRequest},              // not a container id
		{1, 0, hostapi.Adopt{VMID: 20001, From: "pve1"}, http.StatusNoContent},           // adopted
		{1, 0, hostapi.Adopt{VMID: 20001, From: "pve1"}, http.StatusNoContent},           // again: already here
		{1, 0, hostapi.Adopt{VMID: 20002, From: "pve1"}, http.StatusInternalServerError}, // no such container
		{1, 0, hostapi.Adopt{VMID: 20003, From: "pve1"}, http.StatusNoContent},           // a virtual machine
		{1, 0, hostapi.Adopt{VMID: 20003, From: "pve1"}, http.StatusNoContent},           // again
	} {
		members(c.quorate, c.online)
		if rec := post(t, h, "adopt_guest", c.a); rec.Code != c.want {
			t.Errorf("%+v quorate %d online %d = %d %s", c.a, c.quorate, c.online, rec.Code, rec.Body)
		}
	}
	for _, conf := range []string{"lxc/20001.conf", "qemu-server/20003.conf"} {
		if _, err := os.Stat(filepath.Join(pve, "nodes", "pve2", conf)); err != nil {
			t.Errorf("not moved: %v", err)
		}
	}
}

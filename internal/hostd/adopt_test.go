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
		if err := os.MkdirAll(filepath.Join(pve, "nodes", n, "lxc"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	conf := filepath.Join(pve, "nodes", "pve1", "lxc", "20001.conf")
	if err := os.WriteFile(conf, []byte("hostname: a\n"), 0o600); err != nil {
		t.Fatal(err)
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
	} {
		members(c.quorate, c.online)
		if rec := post(t, h, "adopt_guest", c.a); rec.Code != c.want {
			t.Errorf("%+v quorate %d online %d = %d %s", c.a, c.quorate, c.online, rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(filepath.Join(pve, "nodes", "pve2", "lxc", "20001.conf")); err != nil {
		t.Errorf("not moved: %v", err)
	}
}

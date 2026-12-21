package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestTheClusterPageListsNodesAndAdminsLabelThem(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	s.capacity = capacity.New(pool)
	read := func(online bool) capacity.Resources {
		return func(_ context.Context, kind string) ([]proxmox.Resource, error) {
			if kind == "vm" {
				return nil, nil
			}
			if kind == "storage" {
				return []proxmox.Resource{{Node: "pve1", Storage: "local-zfs", MaxDisk: 1 << 40}, {Node: "pve1", Storage: "pbs"}, {Node: "pve2", Storage: "local-zfs"}}, nil
			}
			status := map[bool]string{true: "online", false: "offline"}[online]
			return []proxmox.Resource{{Node: "pve1", Status: "online", MaxCPU: 32, MaxMem: 128 << 30}, {Node: "pve2", Status: status, MaxCPU: 16, MaxMem: 64 << 30}}, nil
		}
	}
	if err := s.capacity.Sample(ctx, read(true), "local-zfs", time.Now().Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.capacity.Sample(ctx, read(false), "local-zfs", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, status, node, settings_json)
		SELECT id, 'one', 'base', '1', 'running', 'pve1', '{"igloos.cores": 4, "igloos.memory_mb": 8192}' FROM users WHERE display_name = 'Dave Diaz'`); err != nil {
		t.Fatal(err)
	}
	type list struct {
		Nodes     []ClusterNode `json:"nodes"`
		CanManage bool          `json:"can_manage"`
	}
	got := decode[list](t, send(s, http.MethodGet, "/api/admin/cluster", "", carol))
	if !got.CanManage || len(got.Nodes) != 2 {
		t.Fatalf("cluster = %+v", got)
	}
	one, two := got.Nodes[0], got.Nodes[1]
	if one.Name != "pve1" || one.State != "active" || one.Cores != 32 || one.Igloos != 1 || one.CoresCommitted != 4 || one.MemoryCommittedMb != 8192 ||
		len(one.StorageIds) != 2 || one.LastSeen == nil {
		t.Errorf("pve1 = %+v", one)
	}
	if two.State != "offline" || two.LastSeen == nil || time.Since(*two.LastSeen) < 4*time.Minute {
		t.Errorf("pve2, unseen for 5 minutes = %+v", two)
	}

	rec := send(s, http.MethodPatch, "/api/admin/cluster/nodes/pve2", `{"labels":["gpu","fast-disk","gpu"],"gpus":2}`, carol)
	changed := decode[ClusterNode](t, rec)
	if len(changed.Labels) != 2 || changed.Labels[0] != "gpu" || changed.Gpus != 2 {
		t.Errorf("labelled = %+v", changed)
	}
	if err := s.capacity.Sample(ctx, read(true), "local-zfs", time.Now()); err != nil {
		t.Fatal(err)
	}
	again := decode[list](t, send(s, http.MethodGet, "/api/admin/cluster", "", carol)).Nodes[1]
	if again.State != "active" || len(again.Labels) != 2 {
		t.Errorf("labels survive a sample and the node is back = %+v", again)
	}
	for body, want := range map[string]int{`{"labels":["GPU"],"gpus":0}`: 400, `{"labels":[],"gpus":65}`: 400} {
		if rec := send(s, http.MethodPatch, "/api/admin/cluster/nodes/pve2", body, carol); rec.Code != want {
			t.Errorf("%s = %d", body, rec.Code)
		}
	}
	if rec := send(s, http.MethodPatch, "/api/admin/cluster/nodes/nope", `{"labels":[],"gpus":0}`, carol); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown node = %d", rec.Code)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/cluster/nodes/pve2", `{"labels":[],"gpus":0}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("without cluster.manage = %d", rec.Code)
	}
	var audited int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'cluster.node.change' AND target_id = 'pve2'`).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("audited %d (%v)", audited, err)
	}
}

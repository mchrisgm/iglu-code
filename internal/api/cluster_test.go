package api

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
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
	// Its igloos show Host unavailable to their owner.
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, template_id, template_version, status, node, settings_json)
		SELECT id, 'two', 'base', '1', 'stopped', 'pve2', '{}' FROM users WHERE display_name = 'Dave Diaz'`); err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	mine := decode[struct{ Igloos []Igloo }](t, send(s, http.MethodGet, "/api/igloos", "", dave)).Igloos
	for _, ig := range mine {
		if down := ig.HostUnavailable != nil && *ig.HostUnavailable; down != (ig.Name == "two") {
			t.Errorf("%s host unavailable = %v", ig.Name, down)
		}
	}
	// An admin lists what is on it and recovers it, once they confirm it is off.
	on := decode[struct{ Igloos []NodeIgloo }](t, send(s, http.MethodGet, "/api/admin/cluster/nodes/pve2/igloos", "", carol)).Igloos
	if len(on) != 1 || on[0].Name != "two" || on[0].OwnerName != "Dave Diaz" {
		t.Errorf("igloos on pve2 = %+v", on)
	}
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve2/recover", `{"powered_off":false,"reason":"PSU failed"}`, carol); rec.Code != http.StatusBadRequest {
		t.Errorf("without the powered-off check = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/recover", `{"powered_off":true,"reason":"x"}`, carol); rec.Code != http.StatusConflict {
		t.Errorf("recovering an online node = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/igloos/"+mine[0].Id.String()+"/recover", `{"powered_off":true,"reason":"x"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("recovering without cluster.manage = %d", rec.Code)
	}
	recovering := decode[ClusterNode](t, send(s, http.MethodPost, "/api/admin/cluster/nodes/pve2/recover", `{"powered_off":true,"reason":"PSU failed"}`, carol))
	if recovering.Recovering == nil || !*recovering.Recovering || recovering.StateReason != "PSU failed" {
		t.Errorf("recovering = %+v", recovering)
	}
	for _, ig := range mine {
		if ig.Name == "two" { // no container: nothing to adopt
			if rec := send(s, http.MethodPost, "/api/admin/igloos/"+ig.Id.String()+"/recover", `{"powered_off":true,"reason":"PSU failed"}`, carol); rec.Code != http.StatusConflict {
				t.Errorf("recovering an igloo with no container = %d %s", rec.Code, rec.Body)
			}
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM igloos WHERE name = 'two'; UPDATE capacity_nodes SET recover_at = NULL WHERE node = 'pve2'`); err != nil {
		t.Fatal(err)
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

	// Draining needs a reason and a recent sign-in, starts the notice, and
	// returning puts the node back.
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/drain", `{"reason":" "}`, carol); rec.Code != http.StatusBadRequest {
		t.Errorf("no reason = %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/drain", `{"reason":"kernel update"}`, carol); rec.Code != http.StatusForbidden {
		t.Errorf("a stale sign-in = %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	drained := decode[ClusterNode](t, send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/drain", `{"reason":"kernel update"}`, carol))
	if drained.State != "draining" || drained.StateReason != "kernel update" || drained.ToMove != 1 || drained.DrainAt == nil ||
		time.Until(*drained.DrainAt) < 9*time.Minute {
		t.Errorf("drained = %+v", drained)
	}
	urgent := decode[ClusterNode](t, send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/drain", `{"reason":"disk failing","urgent":true}`, carol))
	if urgent.DrainAt == nil || time.Until(*urgent.DrainAt) > time.Minute {
		t.Errorf("an urgent drain moves now = %+v", urgent)
	}
	back := decode[ClusterNode](t, send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/return", "", carol))
	if back.State != "active" || back.DrainAt != nil {
		t.Errorf("returned = %+v", back)
	}
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/return", "", carol); rec.Code != http.StatusConflict {
		t.Errorf("returning an active node = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/cluster/nodes/pve1/drain", `{"reason":"x"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("draining without cluster.manage = %d", rec.Code)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('cluster.node.drain', 'cluster.node.return') AND target_id = 'pve1'`).Scan(&audited); err != nil || audited != 3 {
		t.Errorf("drains and returns audited %d (%v)", audited, err)
	}
}

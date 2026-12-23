package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAdminsChooseWhatACardIsForAndPeopleSeeWhatTheyMayHave(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	exec(`INSERT INTO gpus (id, node, pci_address, model, memory_gb, driver, mode, state) VALUES
		('00000000-0000-4000-8000-0000000000a1', 'pve1', '0000:3b:00.0', 'Tesla T4', 16, '580.105.08', 'shared', 'ready'),
		('00000000-0000-4000-8000-0000000000a2', 'pve2', '0000:3b:00.0', 'Tesla V100', 32, '', 'dedicated', 'ready')`)
	exec(`INSERT INTO igloos (id, owner_id, name, status, node, gpu_json) SELECT '00000000-0000-4000-8000-0000000000b1', id, 'training', 'running', 'pve1', '{"mode": "shared", "model": "Tesla T4 (shared)", "count": 1}'
		FROM users WHERE display_name = 'Dave Diaz'`)
	exec(`INSERT INTO gpu_allocations (gpu_id, igloo_id) VALUES ('00000000-0000-4000-8000-0000000000a1', '00000000-0000-4000-8000-0000000000b1')`)

	type cards struct{ Gpus []Gpu }
	got := decode[cards](t, send(s, http.MethodGet, "/api/admin/gpus", "", carol)).Gpus
	if len(got) != 2 || got[0].Held != 1 || got[0].Places != 4 || len(got[0].Holders) != 1 || got[0].Holders[0].Name != "training" || got[0].Holders[0].OwnerName != "Dave Diaz" {
		t.Fatalf("cards = %+v", got)
	}
	if rec := send(s, http.MethodGet, "/api/admin/gpus", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("without a role = %d", rec.Code)
	}
	for body, want := range map[string]int{
		`{"id":"00000000-0000-4000-8000-0000000000a1","mode":"off"}`:                        http.StatusConflict, // in use
		`{"id":"00000000-0000-4000-8000-0000000000a2","mode":"mig"}`:                        http.StatusBadRequest,
		`{"id":"00000000-0000-4000-8000-0000000000a2","mode":"half"}`:                       http.StatusBadRequest,
		`{"id":"00000000-0000-4000-8000-0000000000a2","mode":"off","mig_profile":"1g.5gb"}`: http.StatusBadRequest,
		`{"id":"00000000-0000-4000-8000-0000000000ff","mode":"off"}`:                        http.StatusNotFound,
	} {
		if rec := send(s, http.MethodPut, "/api/admin/gpus", body, carol); rec.Code != want {
			t.Errorf("%s = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	if rec := send(s, http.MethodPut, "/api/admin/gpus", `{"id":"00000000-0000-4000-8000-0000000000a2","mode":"shared"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("changing without cluster.manage = %d", rec.Code)
	}
	off := decode[Gpu](t, send(s, http.MethodPut, "/api/admin/gpus", `{"id":"00000000-0000-4000-8000-0000000000a2","mode":"off"}`, carol))
	if off.Mode != GpuUseOff || off.State != "ready" || off.Places != 0 {
		t.Errorf("turned off = %+v", off)
	}
	var recorded int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'cluster.gpu.change' AND outcome = 'success'`).Scan(&recorded); err != nil || recorded != 1 {
		t.Errorf("%d changes in the audit log, %v", recorded, err)
	}
	exec(`UPDATE gpus SET mode = 'dedicated', state = 'ready' WHERE mode = 'off'`)

	// People are offered what their policies allow, and no more of it.
	offers := func() []GpuOffer {
		t.Helper()
		return decode[struct{ Offers []GpuOffer }](t, send(s, http.MethodGet, "/api/gpus", "", dave)).Offers
	}
	if o := offers(); len(o) != 0 {
		t.Errorf("without a policy = %+v", o)
	}
	exec(`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('GPUs', 'grant', '{"gpu.mode": "shared", "gpu.models": ["Tesla*"], "gpu.max_per_igloo": 2}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	if o := offers(); len(o) != 1 || o[0].Model != "Tesla T4" || o[0].Free != 3 || o[0].Total != 4 || o[0].Most != 1 || o[0].MemoryMb != 4096 || o[0].Driver != "580.105.08" {
		t.Errorf("with shared GPUs = %+v", o)
	}
	exec(`UPDATE policies SET fields = '{"gpu.mode": "dedicated", "gpu.models": ["Tesla V100"], "gpu.max_per_igloo": 1}' WHERE name = 'GPUs'`)
	if o := offers(); len(o) != 1 || o[0].Model != "Tesla V100" || o[0].Mode != "dedicated" || o[0].Free != 1 {
		t.Errorf("with whole ones of one model = %+v", o)
	}
}

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestPooledQuotasAreSetAndCountTheGroupsBelow(t *testing.T) {
	s, pool := changeServer(t) // keeps versions, as the server does
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")   // owns Quant Developers only
	daveID := userID(t, pool, "Dave Diaz")
	var tech, quant string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`).Scan(&tech); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Quant Developers') RETURNING id::text`).Scan(&quant); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, quant, tech); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, quant, daveID); err != nil {
		t.Fatal(err)
	}
	// One running and one saved igloo billed to the child.
	if _, err := pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, billing_group_id, settings_json) VALUES
		($1, 'one', 'running', $2, '{"igloos.cores": 4, "igloos.memory_mb": 8192, "igloos.disk_gb": 20}'),
		($1, 'two', 'saved', $2, '{"igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 30}')`, daveID, quant); err != nil {
		t.Fatal(err)
	}
	techPath := "/api/admin/groups/" + tech + "/quotas"

	none := decode[GroupQuota](t, call(s, http.MethodGet, techPath, carol))
	if none.Version != 0 || none.RunningCores != nil || none.Usage.RunningCores != 4 || none.Usage.RunningIgloos != 1 ||
		none.Usage.RunningMemoryGb != 8 || none.Usage.TotalDiskGb != 50 || none.Group.Name != "Technology" {
		t.Fatalf("before any quota: %+v", none)
	}
	if rec := send(s, http.MethodPut, techPath, `{"running_cores": -1, "version": 0}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a negative limit = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPut, techPath, `{"running_cores": 200, "total_disk_gb": 1000, "version": 0}`, carol)
	got := decode[GroupQuota](t, rec)
	if rec.Code != http.StatusOK || got.Version != 1 || got.RunningCores == nil || *got.RunningCores != 200 || got.Gpus != nil {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, techPath, `{"running_cores": 100, "version": 0}`, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale PUT = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListGroupQuotas200JSONResponse](t, call(s, http.MethodGet, "/api/admin/quotas", carol)); len(list.Quotas) != 1 || list.Quotas[0].Usage.RunningCores != 4 {
		t.Errorf("list = %+v", list)
	}

	// An owner reads and sets their own group's quotas, not the group above.
	if rec := call(s, http.MethodGet, "/api/admin/groups/"+quant+"/quotas", dave); rec.Code != http.StatusOK {
		t.Errorf("an owner reading their group's quotas = %d", rec.Code)
	}
	if rec := send(s, http.MethodPut, "/api/admin/groups/"+quant+"/quotas", `{"running_cores": 64, "version": 0}`, dave); rec.Code != http.StatusOK {
		t.Errorf("an owner setting their group's quotas = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, techPath, `{"running_cores": 1, "version": 1}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("an owner setting the quotas of the group above = %d", rec.Code)
	}

	var version string
	if err := pool.QueryRow(ctx, `SELECT json::text FROM object_versions WHERE object_type = 'group_quota' AND object_id = $1 ORDER BY version DESC LIMIT 1`, tech).Scan(&version); err != nil ||
		strings.Contains(version, "usage") || !strings.Contains(version, `"running_cores": 200`) {
		t.Errorf("kept version = %s, %v", version, err)
	}
	var stamped bool
	if err := pool.QueryRow(ctx, `SELECT change_request_id IS NOT NULL FROM group_quotas WHERE group_id = $1`, tech).Scan(&stamped); err != nil || !stamped {
		t.Errorf("the quotas name their change request: %v, %v", stamped, err)
	}
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ',') FROM audit_events WHERE action = 'group.quotas_change'`).Scan(&actions); err != nil || actions != "group.quotas_change,group.quotas_change" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}

func TestPooledQuotasAdmitCreatingAndStartingUpTheChain(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var tech, quant string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`).Scan(&tech); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Quant Developers') RETURNING id::text`).Scan(&quant); err != nil {
		t.Fatal(err)
	}
	// Dave's cores come from Quant Developers (8) more than Everyone (2), so
	// his igloos bill to it, and so count against Technology above it.
	for stmt, args := range map[string][]any{
		`INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`: {quant, tech},
		`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`:         {quant, daveID},
		`INSERT INTO group_quotas (group_id, running_cores) VALUES ($1, 6)`:     {tech},
	} {
		if _, err := pool.Exec(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, strings.ReplaceAll(`
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Quant', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.cores": 8, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT 'QUANT', id FROM p;
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant', '{"igloos.cores": 2}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`, "QUANT", quant)); err != nil {
		t.Fatal(err)
	}

	rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"one","template_id":"base","settings":{"igloos.cores":4}}`, dave)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("the first igloo = %d %s", rec.Code, rec.Body)
	}
	var billed string
	if err := pool.QueryRow(ctx, `SELECT billing_group_id::text FROM igloos WHERE name = 'one'`).Scan(&billed); err != nil || billed != quant {
		t.Errorf("billed to %q (%v), want Quant Developers", billed, err)
	}
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"two","template_id":"base","settings":{"igloos.cores":4}}`, dave)
	if no := decode[Error](t, rec); rec.Code != http.StatusConflict || no.Error != "team_capacity" ||
		no.Message != "Waiting for team capacity: Technology is using 4 of 6 cores." {
		t.Errorf("past the team's cores = %d %s", rec.Code, rec.Body)
	}

	// Starting a stopped igloo takes from the same pool; disk is not asked again.
	var stopped string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, billing_group_id, template_id, template_version, settings_json)
		VALUES ($1, 'three', 'stopped', $2, 'base', '1', '{"igloos.cores": 4, "igloos.memory_mb": 4096, "igloos.disk_gb": 20}') RETURNING id::text`, daveID, quant).Scan(&stopped); err != nil {
		t.Fatal(err)
	}
	if rec := sendKeyed(s, "/api/igloos/"+stopped+"/start", "start-1", dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "team_capacity" {
		t.Errorf("starting past the team's cores = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE group_quotas SET running_cores = 8`); err != nil {
		t.Fatal(err)
	}
	if rec := sendKeyed(s, "/api/igloos/"+stopped+"/start", "start-2", dave); rec.Code != http.StatusAccepted {
		t.Errorf("starting within the team's cores = %d %s", rec.Code, rec.Body)
	}
}

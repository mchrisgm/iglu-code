package api

import (
	"net/http"
	"strings"
	"testing"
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
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ',') FROM audit_events WHERE action = 'group.quotas_change'`).Scan(&actions); err != nil || actions != "group.quotas_change,group.quotas_change" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}

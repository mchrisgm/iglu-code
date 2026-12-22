package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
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

	if err := s.quotas.Sample(ctx, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, techPath+"/history", dave); rec.Code != http.StatusForbidden {
		t.Errorf("history as the owner of a group below = %d, want it refused", rec.Code)
	}
	if h := decode[GetGroupQuotaHistory200JSONResponse](t, call(s, http.MethodGet, techPath+"/history", carol)); len(h.Points) != 1 || h.Points[0].Usage.RunningCores != 4 {
		t.Errorf("history = %+v", h)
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
	// Past the team's cores, a new igloo waits for room instead.
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"two","template_id":"base","settings":{"igloos.cores":4}}`, dave)
	two := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted || two.Status != IglooStatusWaiting || two.Waiting == nil ||
		two.Waiting.Reason != "Waiting for team capacity: Technology is using 4 of 6 cores." || two.Waiting.Action != IglooWaitActionCreate {
		t.Fatalf("past the team's cores = %d %s", rec.Code, rec.Body)
	}

	// The dialog shows the pool with the least room up the chain.
	choices := decode[IglooChoices](t, send(s, http.MethodGet, "/api/igloos/choices", "", dave))
	if choices.Team == nil || choices.Team.Group.Name != "Technology" || choices.Team.CoresUsed != 4 || choices.Team.CoresLimit != 6 {
		t.Errorf("choices team = %+v, want Technology at 4 of 6 cores", choices.Team)
	}

	// Starting a stopped igloo takes from the same pool; disk is not asked again.
	var stopped string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, billing_group_id, template_id, template_version, settings_json)
		VALUES ($1, 'three', 'stopped', $2, 'base', '1', '{"igloos.cores": 4, "igloos.memory_mb": 4096, "igloos.disk_gb": 20}') RETURNING id::text`, daveID, quant).Scan(&stopped); err != nil {
		t.Fatal(err)
	}
	start := func(key string) Igloo {
		t.Helper()
		rec := sendKeyed(s, "/api/igloos/"+stopped+"/start", key, dave)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("start = %d %s", rec.Code, rec.Body)
		}
		return decode[Igloo](t, rec)
	}
	if three := start("start-1"); three.Status != IglooStatusStopped || three.Waiting == nil || three.Waiting.Action != IglooWaitActionStart {
		t.Errorf("a start past the team's cores waits: %+v", three)
	}

	// Room for one more: the oldest request gets in, the next keeps waiting.
	if _, err := pool.Exec(ctx, `UPDATE group_quotas SET running_cores = 8`); err != nil {
		t.Fatal(err)
	}
	if err := s.igloos.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	statusOf := func(name string) (status, waits, failed string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT status, coalesce(wait_action, ''), error FROM igloos WHERE name = $1`, name).Scan(&status, &waits, &failed); err != nil {
			t.Fatal(err)
		}
		return
	}
	if st, w, _ := statusOf("two"); st != "queued" || w != "" {
		t.Errorf("the oldest wait = %s %q, want queued", st, w)
	}
	if st, w, _ := statusOf("three"); st != "stopped" || w != "start" {
		t.Errorf("the next wait = %s %q, want still waiting", st, w)
	}

	// The owner can stop waiting.
	if rec := sendKeyed(s, "/api/igloos/"+stopped+"/cancel-wait", "cancel-1", dave); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Waiting != nil {
		t.Errorf("cancelling a start = %d %s", rec.Code, rec.Body)
	}
	if rec := sendKeyed(s, "/api/igloos/"+stopped+"/cancel-wait", "cancel-2", dave); rec.Code != http.StatusConflict {
		t.Errorf("cancelling what does not wait = %d %s", rec.Code, rec.Body)
	}

	// A wait past the queue timeout fails, with the reason kept on the igloo.
	start("start-2")
	s.igloos.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	if err := s.igloos.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if st, w, failed := statusOf("three"); st != "stopped" || w != "" || !strings.HasPrefix(failed, "Waited too long for capacity") {
		t.Errorf("a timed-out start = %s %q %q", st, w, failed)
	}

	// A new igloo that stops waiting is deleted: nothing was made for it.
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"four","template_id":"base","settings":{"igloos.cores":4}}`, dave)
	four := decode[Igloo](t, rec)
	if rec := sendKeyed(s, "/api/igloos/"+four.Id.String()+"/cancel-wait", "cancel-3", dave); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != IglooStatusDeleting {
		t.Errorf("cancelling a create = %d %s", rec.Code, rec.Body)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM igloos WHERE name = 'four'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("a cancelled create left %d rows (%v)", left, err)
	}

	// A freeze that began while a create waited refuses it when room frees.
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"five","template_id":"base","settings":{"igloos.cores":4}}`, dave)
	if five := decode[Igloo](t, rec); five.Status != IglooStatusWaiting {
		t.Fatalf("five = %d %s, want waiting", rec.Code, rec.Body)
	}
	s.igloos.Now = time.Now
	s.igloos.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "Upgrade until 18:00", nil }
	if _, err := pool.Exec(ctx, `UPDATE group_quotas SET running_cores = 100`); err != nil {
		t.Fatal(err)
	}
	if err := s.igloos.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if _, w, failed := statusOf("five"); w != "" || failed != "Iglu is frozen: Upgrade until 18:00" {
		t.Errorf("a create admitted during a freeze = %q %q", w, failed)
	}
}

func TestGroupOwnersSeeTheTeamsRunningIgloosAndStopIdleOnes(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave") // owns Technology, above Quant Developers
	alice := signIn(t, s, "microsoft", "alice")
	daveID := userID(t, pool, "Dave Diaz")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var tech, quant string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`).Scan(&tech); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Quant Developers') RETURNING id::text`).Scan(&quant); err != nil {
		t.Fatal(err)
	}
	for stmt, args := range map[string][]any{
		`INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`: {quant, tech},
		`INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`:          {tech, daveID},
	} {
		if _, err := pool.Exec(ctx, stmt, args...); err != nil {
			t.Fatal(err)
		}
	}
	ids := map[string]string{}
	for name, row := range map[string][]any{
		"busy":  {quant, "0 minutes"},
		"idle":  {quant, "3 hours"},
		"other": {nil, "5 hours"},
	} {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, billing_group_id, settings_json, last_active_at, status_at)
			VALUES ($1, $2, 'running', $3, '{"igloos.cores": 2, "igloos.memory_mb": 4096}', now() - $4::interval, now() - interval '1 day') RETURNING id::text`,
			daveID, name, row[0], row[1]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	base := "/api/admin/groups/" + tech + "/igloos"

	list := decode[TeamIgloos](t, call(s, http.MethodGet, base, dave))
	if len(list.Igloos) != 2 || list.Igloos[0].Name != "idle" || list.Igloos[0].IdleMinutes < 179 || list.Igloos[0].Cores != 2 ||
		list.CanStopIdle || list.StopAfterMinutes != 120 || list.Igloos[0].CanSaveStop {
		t.Fatalf("the team's igloos = %+v", list)
	}
	if rec := call(s, http.MethodGet, base, alice); rec.Code != http.StatusForbidden {
		t.Errorf("someone who owns no group above = %d", rec.Code)
	}

	if rec := send(s, http.MethodPost, base+"/"+ids["idle"]+"/ask-to-finish", `{"note":"Month end tomorrow."}`, dave); rec.Code != http.StatusOK {
		t.Errorf("ask to finish = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/"+ids["idle"]+"/save-stop", ``, dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "not_allowed" {
		t.Errorf("save & stop while the setting is off = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('quotas.group_owner_can_stop_idle', 'true')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, base+"/"+ids["busy"]+"/save-stop", ``, dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "not_idle" {
		t.Errorf("save & stop of an igloo in use = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/"+ids["other"]+"/save-stop", ``, dave); rec.Code != http.StatusNotFound {
		t.Errorf("save & stop of another team's igloo = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/"+ids["idle"]+"/save-stop", ``, dave); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != IglooStatusSaving {
		t.Errorf("save & stop of an idle igloo = %d %s", rec.Code, rec.Body)
	}
	var actions string
	if err := pool.QueryRow(ctx, `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action IN ('igloo.ask_to_finish', 'igloo.park')`).Scan(&actions); err != nil ||
		actions != "igloo.ask_to_finish,igloo.park" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}

// An igloo whose cores no group grants still counts against one of its
// owner's teams (spec §5.8), a pooled one first.
func TestAnIglooWithNoGrantingGroupBillsToTheOwnersPooledTeam(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var desk string
	if err := pool.QueryRow(ctx, `WITH a AS (INSERT INTO groups (name) VALUES ('Analysts') RETURNING id),
		d AS (INSERT INTO groups (name) VALUES ('Desk') RETURNING id),
		m AS (INSERT INTO group_members (group_id, user_id) SELECT id, $1::uuid FROM a UNION ALL SELECT id, $1::uuid FROM d),
		q AS (INSERT INTO group_quotas (group_id, running_cores) SELECT id, 6 FROM d)
		SELECT id::text FROM d`, daveID).Scan(&desk); err != nil {
		t.Fatal(err)
	}
	// No policy says how many cores, so no group's grant does.
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}

	rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"one","template_id":"base","settings":{}}`, dave)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var billed string
	if err := pool.QueryRow(ctx, `SELECT coalesce(billing_group_id::text, '') FROM igloos WHERE name = 'one'`).Scan(&billed); err != nil || billed != desk {
		t.Errorf("billed to %q (%v), want Desk", billed, err)
	}
}

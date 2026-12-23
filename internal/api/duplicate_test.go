package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// copyIgloo is Alice's stopped igloo alpha with a 10 GB disk on the fake
// cluster, where every person's policy puts duplicating at level.
func copyIgloo(t *testing.T, s *Server, pool *pgxpool.Pool, level string) (id string) {
	t.Helper()
	ctx := t.Context()
	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = fake.Snapshot(ctx, proxmox.FakeNode, 20001, "base", "first configure")
	}
	if err == nil {
		_, err = pool.Exec(ctx, `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)`)
	}
	if err == nil {
		_, err = pool.Exec(ctx, `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant', jsonb_build_object(
				'igloos.max_igloos', 5, 'igloos.max_running_igloos', 5, 'igloos.allowed_templates', jsonb_build_array('base'), 'igloos.cores', 4, 'igloos.memory_mb', 4096,
				'igloos.disk_gb', 20, 'features.duplicate', $1::text)) RETURNING id)
			INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, level)
	}
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid, template_id, template_version, settings_json)
			SELECT id, 'alpha', 'stopped', $1, 20001, 'base', '1', '{"igloos.cores": 16, "igloos.disk_gb": 10, "igloos.memory_mb": 1024}'
			FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.downloads = downloads.New(pool, t.TempDir(), func() time.Duration { return 72 * time.Hour })
	s.downloads.Notify = notify.New(pool)
	s.downloads.Policy = func(_ context.Context, _, field string) (downloads.Rules, []string, error) {
		if field != "features.duplicate" {
			t.Errorf("the rules were read for %s", field)
		}
		return downloads.Rules{Approvers: []string{"line_manager"}, MinApprovals: 2}, nil, nil
	}
	return id
}

// auditDetails are the details of the newest audit event of an action.
func auditDetails(t *testing.T, pool *pgxpool.Pool, action string) map[string]any {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(t.Context(), `SELECT details_json FROM audit_events WHERE action = $1 ORDER BY ts DESC LIMIT 1`, action).Scan(&raw); err != nil {
		t.Fatalf("audit %s: %v", action, err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTheOwnerDuplicatesAnIglooOnceItIsApproved(t *testing.T) {
	s, pool := authServer(t)
	alice, dave := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave")
	id := copyIgloo(t, s, pool, "approval")
	if _, err := pool.Exec(t.Context(), `UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE display_name = 'Alice Adams'`); err != nil {
		t.Fatal(err)
	}
	at := "/api/igloos/" + id + "/duplicate"
	choices := func() DuplicateChoices {
		t.Helper()
		rec := call(s, http.MethodGet, at, alice)
		if rec.Code != http.StatusOK {
			t.Fatalf("choices = %d %s", rec.Code, rec.Body)
		}
		return decode[DuplicateChoices](t, rec)
	}
	if c := choices(); c.May || c.Level != "approval" || deref(c.Code) != "approval_needed" || c.AsAdmin {
		t.Errorf("before asking: %+v", c)
	}
	body := `{"name":"beta","settings":{"igloos.cores":2}}`
	if rec := send(s, http.MethodPost, at, body, alice); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "approval_needed" {
		t.Errorf("without an approval = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at+"-request", `{"reason":"x"}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("asking for someone else's igloo = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, at+"-request", `{"reason":"A clean copy for the audit"}`, alice)
	req := decode[DownloadRequest](t, rec)
	if rec.Code != http.StatusCreated || req.Kind != "duplicate" || req.Status != "pending" || req.FileCount != 0 || req.ApprovalsNeeded != 1 {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at+"-request", `{"reason":"again"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "already_asked" {
		t.Errorf("asking twice = %d %s", rec.Code, rec.Body)
	}
	if c := choices(); c.May || deref(c.Code) != "approval_waiting" {
		t.Errorf("while it waits: %+v", c)
	}
	todo := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", dave))
	if len(todo.Approvals) != 1 || todo.Approvals[0].Kind != ApprovalKindDuplicate || todo.Approvals[0].Subject != "alpha" || todo.Approvals[0].Link != "/approvals/downloads/"+req.Id.String() {
		t.Errorf("Dave's approvals: %+v", todo.Approvals)
	}
	if rec := send(s, http.MethodPost, "/api/downloads/"+req.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("decide = %d %s", rec.Code, rec.Body)
	}
	if d := auditDetails(t, pool, "duplicate.approve"); d["igloo"] != id || d["justification"] != "A clean copy for the audit" || d["files"] != nil {
		t.Errorf("duplicate.approve: %v", d)
	}
	if rec := call(s, http.MethodGet, "/api/downloads/"+req.Id.String()+"/file", alice); rec.Code != http.StatusGone {
		t.Errorf("an approval to duplicate as a download link = %d", rec.Code)
	}

	// The stored settings are cut back to what Alice may have now.
	c := choices()
	if !c.May || c.ApprovedUntil == nil || fmt.Sprint(c.Settings["igloos.cores"]) != "4" || !slices.Contains(c.Adjusted, "igloos.cores") || slices.Contains(c.Adjusted, "igloos.memory_mb") {
		t.Errorf("once approved: %+v", c)
	}
	if len(c.SavePoints) != 1 || c.SavePoints[0].Name != "base" || !c.SavePoints[0].Usable || c.DiskGb < 1 || c.NeedsStop {
		t.Errorf("copy from: %+v, at least %d GB", c.SavePoints, c.DiskGb)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","settings":{"igloos.cores":16}}`, alice); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("more cores than allowed = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"alpha"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "name_taken" {
		t.Errorf("the source's own name = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","save_point":"save-none"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_save_point" {
		t.Errorf("no such save point = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, at, body, alice)
	made := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted || made.Name != "beta" || made.OwnerId.String() != userID(t, pool, "Alice Adams") || fmt.Sprint(made.Settings["igloos.cores"], made.Settings["igloos.memory_mb"]) != "2 1024" {
		t.Fatalf("duplicate = %d %s", rec.Code, rec.Body)
	}
	if d := auditDetails(t, pool, "igloo.duplicate"); d["duplicate"] != made.Id.String() || d["reason"] != nil {
		t.Errorf("igloo.duplicate: %v", d)
	}
	if d := auditDetails(t, pool, "igloo.create"); d["duplicated_from"] != id {
		t.Errorf("igloo.create: %v", d)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"gamma"}`, alice); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "approval_needed" {
		t.Errorf("an approval used twice = %d %s", rec.Code, rec.Body)
	}
}

func TestAnAdminDuplicatesForTheOwnerWithAReason(t *testing.T) {
	s, pool := authServer(t)
	alice, jane, dave := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "dave")
	id := copyIgloo(t, s, pool, "admin_only")
	at := "/api/igloos/" + id + "/duplicate"
	if c := decode[DuplicateChoices](t, call(s, http.MethodGet, at, alice)); c.May || deref(c.Code) != "duplicate_admin_only" {
		t.Errorf("Alice: %+v", c)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","reason":"mine"}`, alice); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "duplicate_admin_only" {
		t.Errorf("Alice duplicating = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, at+"-request", `{"reason":"please"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "not_under_approval" {
		t.Errorf("Alice asking = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, at, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave = %d", rec.Code)
	}
	if c := decode[DuplicateChoices](t, call(s, http.MethodGet, at, jane)); !c.May || !c.AsAdmin {
		t.Errorf("Jane: %+v", c)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","reason":" "}`, jane); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"reason"`) {
		t.Errorf("no reason = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","reason":"Broken disk"}`, jane); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, at, `{"name":"beta","reason":"Broken disk"}`, jane)
	made := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted || made.OwnerId.String() != userID(t, pool, "Alice Adams") || fmt.Sprint(made.Settings["igloos.cores"]) != "4" {
		t.Fatalf("Jane duplicating = %d %s", rec.Code, rec.Body)
	}
	if d := auditDetails(t, pool, "igloo.duplicate"); d["reason"] != "Broken disk" || d["owner"] != made.OwnerId.String() {
		t.Errorf("igloo.duplicate: %v", d)
	}
	if n := notices(t, s, alice, "").Notifications; len(n) != 1 || n[0].Kind != notify.IglooDuplicated || !strings.Contains(n[0].Title, "duplicated your igloo alpha") || !strings.Contains(n[0].Body, "Broken disk") {
		t.Errorf("Alice was told %+v", n)
	}
}

func TestDuplicatingIsOffUntilAPolicyAllowsIt(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane")
	signIn(t, s, "microsoft", "alice")
	at := "/api/igloos/" + copyIgloo(t, s, pool, "off") + "/duplicate"
	if c := decode[DuplicateChoices](t, call(s, http.MethodGet, at, jane)); c.May || c.Level != "off" || deref(c.Code) != "duplicate_off" {
		t.Errorf("an admin's choices: %+v", c)
	}
	if rec := send(s, http.MethodPost, at, `{"name":"beta","reason":"x"}`, jane); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "duplicate_off" {
		t.Errorf("an admin duplicating = %d %s", rec.Code, rec.Body)
	}
}

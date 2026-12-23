package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// billingServer is budgetServer where Alice may make igloos: her cores come
// from Quant, and she is in Research too.
func billingServer(t *testing.T) (f *usageFixture, research string) {
	f = budgetServer(t)
	f.s.igloos = igloos.New(f.pool, proxmox.NewFake(9000), f.s.audit, nil, 20000, 29999)
	f.s.igloos.Settings = f.s.settings
	research = f.row(t, `INSERT INTO groups (name) VALUES ('Research') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $3), ($2, $3)`, f.quant, research, f.aliceID)
	f.exec(t, `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)`)
	f.exec(t, `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Quant', 'grant',
			'{"igloos.max_igloos": 9, "igloos.max_running_igloos": 9, "igloos.cores": 8, "igloos.memory_mb": 16384, "igloos.disk_gb": 100, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT $1, id FROM p`, f.quant)
	return f, research
}

func (f *usageFixture) allowChoice(t *testing.T) {
	t.Helper()
	if err := f.s.settings.Set(t.Context(), "usage.allow_billing_group_choice", json.RawMessage("true")); err != nil {
		t.Fatal(err)
	}
}

func TestTheOwnerPicksTheBillingGroupOnlyWhenAllowed(t *testing.T) {
	f, research := billingServer(t)
	create := func(name, group string) (int, string) {
		t.Helper()
		rec := sendJSONKeyed(f.s, "/api/igloos", "", `{"name":"`+name+`","template_id":"base","settings":{"igloos.cores":2},"billing_group":"`+group+`"}`, f.alice)
		if rec.Code != http.StatusAccepted {
			return rec.Code, decode[Error](t, rec).Error
		}
		ig := decode[Igloo](t, rec)
		if ig.BillingGroup == nil {
			t.Fatal("the igloo does not name its billing group")
		}
		return rec.Code, ig.BillingGroup.String()
	}
	choices := func() *BillingChoices {
		return decode[IglooChoices](t, call(f.s, http.MethodGet, "/api/igloos/choices", f.alice)).Billing
	}

	if c := choices(); c == nil || c.Default == nil || c.Default.Name != "Quant" || len(c.Groups) != 0 {
		t.Errorf("choices with the setting off = %+v, want Quant and no choice", c)
	}
	if code, no := create("off", research); code != http.StatusUnprocessableEntity || no != "billing_group" {
		t.Errorf("another group with the setting off = %d %s", code, no)
	}
	if code, got := create("default", f.quant); code != http.StatusAccepted || got != f.quant {
		t.Errorf("the default group, named = %d %s", code, got)
	}

	f.allowChoice(t)
	c := choices()
	var names []string
	for _, g := range c.Groups {
		names = append(names, g.Name)
	}
	// Quant's parent is hers too; Everyone is a policy layer, not a team.
	if !slices.Equal(names, []string{"Quant", "Research", "Technology"}) {
		t.Errorf("groups offered = %v", names)
	}
	if code, got := create("chosen", research); code != http.StatusAccepted || got != research {
		t.Errorf("her other group = %d %s", code, got)
	}
	other := f.row(t, `INSERT INTO groups (name) VALUES ('Trading') RETURNING id::text`)
	if code, no := create("not-hers", other); code != http.StatusUnprocessableEntity || no != "billing_group" {
		t.Errorf("a group she is not in = %d %s", code, no)
	}
}

func TestTheBillingGroupOfAnIglooChangesWhileItIsStopped(t *testing.T) {
	f, research := billingServer(t)
	f.allowChoice(t)
	id := f.row(t, `INSERT INTO igloos (owner_id, name, status, billing_group_id, template_id, template_version, settings_json)
		VALUES ($1, 'risk', 'running', $2, 'base', '1', '{"igloos.cores": 2, "igloos.memory_mb": 4096, "igloos.disk_gb": 20}') RETURNING id::text`, f.aliceID, f.quant)
	edit := func(group string) (int, string) {
		t.Helper()
		rec := send(f.s, http.MethodPatch, "/api/igloos/"+id, `{"settings":{},"billing_group":"`+group+`"}`, f.alice)
		if rec.Code != http.StatusOK {
			e := decode[Error](t, rec)
			return rec.Code, e.Error + ": " + e.Message
		}
		return rec.Code, f.row(t, `SELECT billing_group_id::text FROM igloos WHERE id = $1`, id)
	}

	// Running, it holds cores in Quant's pools: the change waits for a stop.
	if code, no := edit(research); code != http.StatusConflict || !strings.HasPrefix(no, "running:") {
		t.Errorf("while running = %d %s", code, no)
	}
	if code, got := edit(f.quant); code != http.StatusOK || got != f.quant {
		t.Errorf("no change while running = %d %s", code, got)
	}
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
	// Its disk moves into the new team's pool, which must have room.
	f.exec(t, `INSERT INTO group_quotas (group_id, total_disk_gb) VALUES ($1, 10)`, research)
	if code, no := edit(research); code != http.StatusConflict || !strings.Contains(no, "Research") || !strings.HasPrefix(no, "team_full:") {
		t.Errorf("no room for its disk = %d %s", code, no)
	}
	f.exec(t, `UPDATE group_quotas SET total_disk_gb = 20`)
	if code, got := edit(research); code != http.StatusOK || got != research {
		t.Errorf("while stopped = %d %s", code, got)
	}
	if n := f.row(t, `SELECT count(*)::text FROM audit_events WHERE action = 'igloo.settings' AND details_json->'changes'->'billing_group'->>'after' = $1`, research); n != "1" {
		t.Errorf("%s changes audited", n)
	}
	if err := f.s.settings.Set(t.Context(), "usage.allow_billing_group_choice", json.RawMessage("false")); err != nil {
		t.Fatal(err)
	}
	if code, got := edit(f.quant); code != http.StatusOK || got != f.quant {
		t.Errorf("back to the default with the setting off = %d %s", code, got)
	}
	if code, no := edit(research); code != http.StatusUnprocessableEntity || !strings.HasPrefix(no, "billing_group:") {
		t.Errorf("another team with the setting off = %d %s", code, no)
	}
}

func TestTheDialogShowsTheCostAndTheBudget(t *testing.T) {
	f, research := billingServer(t)
	f.allowChoice(t)
	check := func(body string) SettingsChecked {
		t.Helper()
		rec := send(f.s, http.MethodPost, "/api/igloos/validate-settings", body, f.alice)
		if rec.Code != http.StatusOK {
			t.Fatalf("validate = %d %s", rec.Code, rec.Body)
		}
		return decode[SettingsChecked](t, rec)
	}
	if rec := send(f.s, http.MethodPut, "/api/admin/budgets/"+f.quant, `{"version": 0, "amount": 0.8}`, f.erin); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	got := check(`{"settings":{"igloos.cores":4,"igloos.memory_mb":8192,"igloos.disk_gb":20}}`)
	// 4 cores at £0.05 and 8 GB at £0.01, for 8 hours on 21 days.
	if e := got.Estimate; e == nil || e.Currency != "GBP" || e.HoursPerDay != 8 || e.Days != 21 || e.Monthly < 47.03 || e.Monthly > 47.05 {
		t.Errorf("estimate = %+v", e)
	}
	// A shared GPU has a price of its own: £1 for each of those 168 hours.
	f.exec(t, `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('GPUs', 'grant', '{"gpu.mode": "shared", "gpu.models": ["*"], "gpu.max_per_igloo": 1}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	f.exec(t, `UPDATE usage_rates SET per_gpu_hour_json = '{"Tesla T4": 9, "Tesla T4 (shared)": 1}'`)
	if e := check(`{"settings":{"igloos.cores":4,"igloos.memory_mb":8192,"igloos.disk_gb":20,"gpu.mode":"shared","gpu.models":["Tesla T4"],"gpu.max_per_igloo":1}}`).Estimate; e == nil || e.Monthly-got.Estimate.Monthly < 167.9 || e.Monthly-got.Estimate.Monthly > 168.1 {
		t.Errorf("with a GPU = %+v", e)
	}
	// So has Windows: £0.50 for each hour.
	f.exec(t, `INSERT INTO templates (id, version, name, flavour, status, vmid, kind) VALUES ('windows-11', '1', 'Windows 11', 'windows', 'current', 9100, 'vm_windows')`)
	f.exec(t, `UPDATE usage_rates SET per_windows_vm_hour = 0.5`)
	if e := check(`{"settings":{"igloos.cores":4,"igloos.memory_mb":8192,"igloos.disk_gb":20},"template_id":"windows-11"}`).Estimate; e == nil || e.Monthly-got.Estimate.Monthly < 83.9 || e.Monthly-got.Estimate.Monthly > 84.1 {
		t.Errorf("with Windows = %+v", e)
	}
	if b := got.Budgets; b == nil || len(*b) != 1 || (*b)[0].Group.Name != "Quant" || (*b)[0].Percent != 70 {
		t.Errorf("budgets = %+v", b)
	}
	if b := check(`{"settings":{},"billing_group":"` + research + `"}`).Budgets; b == nil || len(*b) != 0 {
		t.Errorf("Research has no budget: %+v", b)
	}
	if rec := send(f.s, http.MethodPost, "/api/igloos/validate-settings", `{"settings":{},"billing_group":"`+f.row(t, `INSERT INTO groups (name) VALUES ('Trading') RETURNING id::text`)+`"}`, f.alice); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("another team's budget = %d %s", rec.Code, rec.Body)
	}
	// Editing asks about the team an igloo is billed to already, though its owner left it.
	left := f.row(t, `INSERT INTO groups (name) VALUES ('Left') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_budgets (group_id, amount, alert_thresholds) VALUES ($1, 10, '{50}')`, left)
	f.exec(t, `INSERT INTO igloos (owner_id, name, status, vmid, template_id, billing_group_id) VALUES ($1, 'old', 'saved', 299, 'base', $2)`, f.aliceID, left)
	if b := check(`{"settings":{},"billing_group":"` + left + `"}`).Budgets; b == nil || len(*b) != 1 || (*b)[0].Group.Name != "Left" {
		t.Errorf("the budget of the team an igloo is billed to = %+v", b)
	}
	f.exec(t, `DELETE FROM usage_rates`)
	if e := check(`{"settings":{}}`).Estimate; e != nil {
		t.Errorf("an estimate without rates: %+v", e)
	}
}

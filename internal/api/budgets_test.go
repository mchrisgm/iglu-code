package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/notify"
)

// budgetServer is usageServer with the budget rules wired: everyone's
// policies stop at the budget, and Erin is finance's to tell.
func budgetServer(t *testing.T) *usageFixture {
	f := usageServer(t)
	erin := userID(t, f.pool, "Erin Evans")
	f.s.metering.Notices = notify.New(f.pool)
	f.s.metering.Audit = f.s.audit
	f.s.metering.HardStop = func(context.Context, string) (bool, error) { return true, nil }
	f.s.metering.Finance = func(context.Context, string, string) ([]string, error) { return []string{erin}, nil }
	if err := f.s.metering.WatchBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBudgetsAreSetByFinanceAndReadByOwners(t *testing.T) {
	f := budgetServer(t)
	quant, tech := "/api/admin/budgets/"+f.quant, "/api/admin/budgets/"+f.tech

	none := decode[GroupBudget](t, call(f.s, http.MethodGet, quant, f.erin))
	if none.Version != 0 || none.Amount != nil || none.Spent != 0.56 || none.Currency != "GBP" || !none.CanManage || none.Percent != 0 || len(none.AlertThresholds) != 3 {
		t.Fatalf("before any budget: %+v", none)
	}
	// Finance for CC-1 sets Quant's, which is in it, and not Technology's.
	rec := send(f.s, http.MethodPut, quant, `{"version": 0, "amount": 0.8, "alert_thresholds": [60, 90]}`, f.erin)
	got := decode[GroupBudget](t, rec)
	if rec.Code != http.StatusOK || got.Version != 1 || got.Amount == nil || *got.Amount != 0.8 || got.Percent != 70 || got.UsedUp || len(got.AlertThresholds) != 2 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPut, tech, `{"version": 0, "amount": 5}`, f.erin); rec.Code != http.StatusForbidden {
		t.Errorf("finance for CC-1 sets CC-2's = %d", rec.Code)
	}
	if rec := send(f.s, http.MethodPut, quant, `{"version": 0, "amount": 5}`, f.erin); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale PUT = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPut, quant, `{"version": 1, "amount": -5}`, f.erin); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "amount") {
		t.Errorf("a negative budget = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPut, tech, `{"version": 0, "amount": 100}`, f.carol); rec.Code != http.StatusOK {
		t.Fatalf("an administrator = %d %s", rec.Code, rec.Body)
	}

	// The list is cut to the reach of the role.
	for who, want := range map[*http.Cookie]int{f.erin: 1, f.carol: 2} {
		if list := decode[ListBudgets200JSONResponse](t, call(f.s, http.MethodGet, "/api/admin/budgets", who)).Budgets; len(list) != want || !list[0].CanManage || list[0].Group.Name != "Quant" {
			t.Errorf("list = %+v, want %d", list, want)
		}
	}
	// Dave owns Technology, above Quant: he reads both, and may ask only for his own.
	for path, ask := range map[string]bool{tech: true, quant: false} {
		if rec := call(f.s, http.MethodGet, path, f.dave); rec.Code != http.StatusOK || decode[GroupBudget](t, rec).CanManage || *decode[GroupBudget](t, rec).CanAsk != ask {
			t.Errorf("the owner reads %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	for method, path := range map[string]string{http.MethodGet: quant, http.MethodPut: tech} {
		if rec := send(f.s, method, path, `{"version": 1}`, f.alice); rec.Code != http.StatusForbidden {
			t.Errorf("a member: %s = %d", method, rec.Code)
		}
	}
	if rec := send(f.s, http.MethodPut, tech, `{"version": 1, "amount": 5000}`, f.dave); rec.Code != http.StatusForbidden {
		t.Errorf("an owner raises their own budget = %d", rec.Code)
	}
	if rec := call(f.s, http.MethodGet, "/api/admin/budgets", f.dave); rec.Code != http.StatusForbidden {
		t.Errorf("an owner lists budgets = %d", rec.Code)
	}

	if v := f.row(t, `SELECT json::text FROM object_versions WHERE object_type = 'budget' AND object_id = $1`, f.quant); strings.Contains(v, "spent") || !strings.Contains(v, `"amount": 0.8`) {
		t.Errorf("kept version = %s", v)
	}
	if n := f.row(t, `SELECT count(*)::text FROM group_budgets WHERE change_request_id IS NOT NULL`); n != "2" {
		t.Errorf("%s budgets name their change request", n)
	}
	if n := f.row(t, `SELECT count(*)::text FROM audit_events WHERE action = 'budget.change'`); n != "2" {
		t.Errorf("%s changes audited", n)
	}
	// Going back to an earlier version keeps to the budget's own rules.
	if rec := send(f.s, http.MethodPut, quant, `{"version": 1}`, f.erin); rec.Code != http.StatusOK || decode[GroupBudget](t, rec).Amount != nil {
		t.Fatalf("taking the budget away = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPost, "/api/admin/history/budget/"+f.quant+"/1/rollback", ``, f.carol); rec.Code != http.StatusOK {
		t.Errorf("roll back = %d %s", rec.Code, rec.Body)
	}
	if b := decode[GroupBudget](t, call(f.s, http.MethodGet, quant, f.erin)); b.Amount == nil || *b.Amount != 0.8 || b.Version != 3 {
		t.Errorf("after the roll back %+v", b)
	}
}

func TestATopUpIsDecidedBySomeoneElse(t *testing.T) {
	f := budgetServer(t)
	path := "/api/admin/budgets/" + f.tech
	ask := path + "/top-ups"
	if rec := send(f.s, http.MethodPost, ask, `{"amount": 10, "reason": "Quarter end"}`, f.dave); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "no_budget" {
		t.Errorf("without a budget = %d %s", rec.Code, rec.Body)
	}
	f.exec(t, `INSERT INTO group_budgets (group_id, amount) VALUES ($1, 1)`, f.tech) // £1.12 is spent
	for body, field := range map[string]string{`{"amount": 0, "reason": "x"}`: "amount", `{"amount": 1, "reason": " "}`: "reason"} {
		if rec := send(f.s, http.MethodPost, ask, body, f.dave); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), field) {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := send(f.s, http.MethodPost, ask, `{"amount": 10, "reason": "Quarter end"}`, f.alice); rec.Code != http.StatusForbidden {
		t.Errorf("a member asks = %d", rec.Code)
	}
	rec := send(f.s, http.MethodPost, ask, `{"amount": 10, "reason": "Quarter end"}`, f.dave)
	asked := decode[BudgetTopUp](t, rec)
	if rec.Code != http.StatusCreated || asked.Status != "pending" || !asked.Mine {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPost, ask, `{"amount": 10, "reason": "Again"}`, f.dave); rec.Code != http.StatusConflict {
		t.Errorf("a second one = %d %s", rec.Code, rec.Body)
	}
	if b := decode[GroupBudget](t, call(f.s, http.MethodGet, path, f.carol)); !b.Waiting || !b.UsedUp || len(*b.TopUps) != 1 || (*b.TopUps)[0].Mine || (*b.TopUps)[0].RequestedBy.Name != "Dave Diaz" {
		t.Errorf("waiting: %+v", b)
	}
	if list := decode[ListBudgets200JSONResponse](t, call(f.s, http.MethodGet, "/api/admin/budgets", f.carol)).Budgets; len(list) != 1 || !list[0].Waiting || list[0].TopUps != nil {
		t.Errorf("the list: %+v", list)
	}
	decide := ask + "/" + asked.Id.String() + "/decision"
	// Dave may decide budgets too now, and still not his own request.
	f.exec(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json) SELECT id, 'user', $1, '{"type":"global"}' FROM roles WHERE name = 'finance'`, f.daveID)
	if rec := send(f.s, http.MethodPost, decide, `{"approve": true}`, f.dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "own_request" {
		t.Errorf("his own = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPost, decide, `{"approve": true, "note": "Once"}`, f.carol); rec.Code != http.StatusOK || decode[BudgetTopUp](t, rec).Status != "approved" {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPost, decide, `{"approve": false}`, f.carol); rec.Code != http.StatusConflict {
		t.Errorf("twice = %d %s", rec.Code, rec.Body)
	}
	if b := decode[GroupBudget](t, call(f.s, http.MethodGet, path, f.dave)); b.UsedUp || b.ToppedUp != 10 || b.Percent != 10 {
		t.Errorf("topped up: %+v", b)
	}
	if n := f.row(t, `SELECT string_agg(action, ' ' ORDER BY id) FROM audit_events WHERE action LIKE 'budget.top_up%'`); n != "budget.top_up_ask budget.top_up_approve" {
		t.Errorf("audited: %s", n)
	}
}

func TestMyUsageShowsTheCostAndHowBudgetsStand(t *testing.T) {
	f := budgetServer(t)
	if rec := call(f.s, http.MethodGet, "/api/me/usage"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	f.exec(t, `INSERT INTO igloos (owner_id, name, status, billing_group_id) VALUES ($1, 'risk', 'stopped', $2)`, f.aliceID, f.quant)
	f.exec(t, `INSERT INTO group_budgets (group_id, amount) VALUES ($1, 1)`, f.tech) // above Quant; £1.12 is spent
	rec := call(f.s, http.MethodGet, "/api/me/usage", f.alice)
	got := decode[MyUsage](t, rec)
	if rec.Code != 200 || got.Month != "2026-12" || got.MonthName != "December" || got.Currency != "GBP" || got.Cost.Total != 0.56 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(got.Budgets) != 1 || got.Budgets[0].Group.Name != "Technology" || got.Budgets[0].State != "used_up" || got.Budgets[0].Percent != 112 || !got.Budgets[0].BlocksStarts {
		t.Errorf("budgets %+v", got.Budgets)
	}
	if strings.Contains(rec.Body.String(), "spent") || strings.Contains(rec.Body.String(), "amount") {
		t.Errorf("a member sees the amounts: %s", rec.Body)
	}
}

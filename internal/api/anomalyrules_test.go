package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestAnomalyRulesAreManagedUnderChangeApproval(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // approves
	signIn(t, s, "microsoft", "fiona")          // a second approver ends bootstrap mode
	harry := signIn(t, s, "microsoft", "harry") // security: holds alerts.manage
	erin := signIn(t, s, "microsoft", "erin")   // auditor: neither
	dave := signIn(t, s, "microsoft", "dave")   // no role
	const path = "/api/admin/anomaly-rules"

	if rec := send(s, http.MethodGet, path, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("someone with no role lists rules: %d", rec.Code)
	}
	list := decode[ListAnomalyRules200JSONResponse](t, send(s, http.MethodGet, path, "", harry))
	i := slices.IndexFunc(list.Rules, func(r AnomalyRule) bool { return r.Id == "gpu-idle" })
	if len(list.Rules) != 18 || i < 0 || !list.Rules[i].Builtin || *list.Rules[i].Condition.StopAfterMinutes != 120 || list.Rules[i].Condition.Hosts != nil {
		t.Fatalf("rules = %+v", list.Rules)
	}
	if n := len(list.Signals); n != 20 || list.Signals[0].Id != "cpu" || list.Signals[0].Unit != AnomalySignalUnitPercent {
		t.Errorf("%d signals, first %+v", n, list.Signals[0])
	}

	var desk string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&desk); err != nil {
		t.Fatal(err)
	}
	draft := func(more string) string {
		return fmt.Sprintf(`{"name":"Long jobs","window_minutes":60,"threshold":12.5,"severity":"low","exempt_groups":[%q],"actions":["notify_owner"],"cooldown_minutes":1440,"enabled":true,%s}`, desk, more)
	}
	create := draft(`"id":"long-jobs","signal":"job_runtime"`)
	if rec := propose(s, http.MethodPost, path, create, "Jobs hang", erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor adds a rule: %d", rec.Code)
	}
	rec := propose(s, http.MethodPost, path, create, "Jobs hang", harry)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a new rule waits for a second person: %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodGet, path+"/long-jobs", "", harry); rec.Code != http.StatusNotFound {
		t.Errorf("it is there before the approval: %d", rec.Code)
	}
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	got := decode[AnomalyRule](t, send(s, http.MethodGet, path+"/long-jobs", "", harry))
	if got.Threshold != 12.5 || got.Version != 1 || len(got.ExemptGroups) != 1 || got.ExemptGroups[0].Name != "Desk" || len(got.Actions) != 2 {
		t.Fatalf("the rule = %+v", got)
	}
	// What cannot work is refused before anyone is asked.
	rec = propose(s, http.MethodPut, path+"/long-jobs", strings.Replace(draft(`"version":1`), "12.5", "-1", 1), "x", harry)
	if e := decode[Error](t, rec); rec.Code/100 != 4 {
		t.Errorf("a negative limit = %d %+v", rec.Code, e)
	}
	rec = propose(s, http.MethodPut, path+"/long-jobs", strings.Replace(draft(`"version":1`), "12.5", "24", 1), "Too many", harry)
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)

	versions := history(t, s, "/api/admin/history/anomaly_rule/long-jobs", harry)
	if len(versions) != 2 || versions[0].Version != 2 {
		t.Fatalf("history = %+v", versions)
	}
	rec = propose(s, http.MethodPost, "/api/admin/history/anomaly_rule/long-jobs/1/rollback", ``, "It was right", harry)
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	if got := decode[AnomalyRule](t, send(s, http.MethodGet, path+"/long-jobs", "", harry)); got.Threshold != 12.5 || got.Version != 3 || len(got.ExemptGroups) != 1 {
		t.Errorf("rolled back to %+v", got)
	}
	if rec := send(s, http.MethodGet, path+"/long-jobs/export", "", carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "exempt_groups:\n  - desk\n") || !strings.Contains(rec.Body.String(), "threshold: 12.5") {
		t.Errorf("Export as YAML = %d %s", rec.Code, rec.Body)
	}

	// The rule's groups stay as long as it names them.
	rec = propose(s, http.MethodDelete, "/api/admin/groups/"+desk, "", "Unused", carol)
	if rec.Code == http.StatusAccepted {
		rec = send(s, http.MethodPost, "/api/admin/change-requests/"+decode[proposed](t, rec).ChangeRequest.Id.String()+"/approve", `{}`, signIn(t, s, "microsoft", "fiona"))
	}
	if !strings.Contains(rec.Body.String(), "The anomaly rule Long jobs names Desk.") {
		t.Errorf("deleting a group a rule names = %d %s", rec.Code, rec.Body)
	}

	rec = propose(s, http.MethodDelete, path+"/crypto-mining", "", "No", harry)
	if rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "builtin" {
		t.Errorf("deleting a built-in rule = %d %s", rec.Code, rec.Body)
	}
	rec = propose(s, http.MethodDelete, path+"/long-jobs", "", "Done", harry)
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	if rec := send(s, http.MethodGet, path+"/long-jobs", "", harry); rec.Code != http.StatusNotFound {
		t.Errorf("a deleted rule = %d", rec.Code)
	}
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'anomaly_rule.%'`).Scan(&actions); err != nil ||
		actions != "anomaly_rule.create,anomaly_rule.change,anomaly_rule.change,anomaly_rule.delete" {
		t.Errorf("audited %q, %v", actions, err)
	}
}

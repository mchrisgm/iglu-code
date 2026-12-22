package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/alerts"
)

func TestAlertsAreReadAndHandled(t *testing.T) {
	s, pool := changeServer(t)
	harry := signIn(t, s, "microsoft", "harry") // security
	signIn(t, s, "microsoft", "carol")          // admin: may take alerts too
	erin := signIn(t, s, "microsoft", "erin")   // auditor: none of it
	signIn(t, s, "microsoft", "alice")
	person := func(name string) (id string) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT id::text FROM users WHERE display_name LIKE $1 || ' %'`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	add := func(rule, who string) (id string) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `INSERT INTO alerts (rule_id, rule_name, severity, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at, actions_json)
			VALUES ($1, 'Denied-connection storm', 'medium', $2, gen_random_uuid(), $1, '{"igloo_name": "risk"}',
				'{"signal": "egress_denied", "unit": "count", "summary": "80 refused connections in 10 minutes.", "value": 80, "threshold": 50, "window_minutes": 10, "step_minutes": 1,
				  "series": [{"at": "2026-12-22T10:00:00Z", "value": 80}], "lines": [{"at": "2026-12-22T10:00:00Z", "what": "evil.example:443", "count": 80, "outcome": "not_allowed"}]}',
				now(), now(), now(), now(), '[{"action": "notify_owner", "status": "done", "at": "2026-12-22T10:00:00Z"}]') RETURNING id::text`, rule, person(who)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const path = "/api/admin/alerts"
	about := add("denied-storm", "Alice")
	self := add("about-harry", "Harry")

	if rec := send(s, http.MethodGet, path, "", erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor lists alerts: %d", rec.Code)
	}
	list := decode[ListAlerts200JSONResponse](t, send(s, http.MethodGet, path+"?status=open&status=acknowledged&severity=medium", "", harry))
	if len(list.Alerts) != 1 || list.Alerts[0].Id.String() != about || !strings.HasPrefix(list.Alerts[0].Person.Name, "Alice ") || list.Alerts[0].Igloo.Name != "risk" || list.Alerts[0].Igloo.Status != nil ||
		list.Unresolved.Medium != 1 || list.NextBefore != nil {
		t.Fatalf("alerts = %+v", list)
	}
	if rec := send(s, http.MethodGet, path+"/"+self, "", harry); rec.Code != http.StatusNotFound {
		t.Errorf("Harry reads an alert about Harry: %d", rec.Code)
	}
	got := decode[AlertDetail](t, send(s, http.MethodGet, path+"/"+about, "", harry))
	if e := got.Evidence; e.Label != "Connections the network refused an igloo" || e.Value != 80 || len(e.Series) != 1 || len(e.Lines) != 1 || e.Lines[0].What != "evil.example:443" || len(got.Actions) != 1 {
		t.Errorf("the alert = %+v", got)
	}

	if rec := send(s, http.MethodPost, path+"/"+about+"/ack", "", erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor acknowledges: %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/ack", "", harry); rec.Code != http.StatusOK || decode[AlertDetail](t, rec).StatusBy.Name != "Harry Hill" {
		t.Errorf("acknowledge = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/ack", "", harry); rec.Code != http.StatusConflict {
		t.Errorf("acknowledged twice = %d", rec.Code)
	}
	people := decode[ListAlertAssignees200JSONResponse](t, send(s, http.MethodGet, path+"/"+about+"/assignees", "", harry)).People
	if len(people) != 2 || people[0].Name != "Carol Clark" {
		t.Fatalf("who can take it = %+v", people)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/assign", `{"user":"`+people[0].Id.String()+`"}`, harry); rec.Code != http.StatusOK || decode[AlertDetail](t, rec).Assignee.Name != "Carol Clark" {
		t.Errorf("assign = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/assign", `{"user":"`+person("Alice")+`"}`, harry); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("assigned to whom it is about = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/false-positive", `{"note":"A crawler for the desk"}`, harry); rec.Code != http.StatusOK || decode[AlertDetail](t, rec).Note != "A crawler for the desk" {
		t.Errorf("false positive = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+about+"/resolve", `{"note":"Again"}`, harry); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "closed" {
		t.Errorf("closed twice = %d %s", rec.Code, rec.Body)
	}
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action || ' ' || (details_json->>'rule'), ', ' ORDER BY id) FROM audit_events WHERE target_id = $1`, about).Scan(&actions); err != nil ||
		actions != "alert.acknowledge denied-storm, alert.assign denied-storm, alert.false_positive denied-storm" {
		t.Errorf("audited %q, %v", actions, err)
	}
	if n := decode[ListAlerts200JSONResponse](t, send(s, http.MethodGet, path, "", harry)).Unresolved; n != (AlertCounts{}) {
		t.Errorf("unresolved = %+v", n)
	}
}

// Every signal a rule can measure has a name for people.
func TestSignalsHaveLabels(t *testing.T) {
	t.Parallel()
	for _, sig := range alerts.Signals {
		if sig.Label == "" || strings.Contains(sig.Label, "_") {
			t.Errorf("signal %s is called %q", sig.ID, sig.Label)
		}
	}
}

package alerts

import (
	"context"
	"slices"
	"testing"
	"time"
)

// person adds someone in a cost centre.
func (f *fixture) person(t *testing.T, name, centre string) string {
	t.Helper()
	return f.row(t, `INSERT INTO users (display_name, cost_centre) VALUES ($1, $2) RETURNING id::text`, name, centre)
}

// alert adds one about a person and igloo, some minutes ago.
func (f *fixture) alert(t *testing.T, rule, severity string, user, igloo any, subject string, minutes int) string {
	t.Helper()
	return f.row(t, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at, actions_json)
		VALUES ($1, initcap($1), $2, $3, $4, $1, $5, '{"signal": "cpu", "unit": "percent", "summary": "It was busy.", "value": 95, "threshold": 90, "window_minutes": 30}', $6, $6, $6, $6,
			'[{"action": "notify_owner", "status": "done"}, {"action": "stop", "status": "waiting", "due_at": "2026-12-22T16:00:00Z"}]') RETURNING id::text`,
		rule, severity, user, igloo, subject, f.at(minutes))
}

func names(list []Seen) (out []string) {
	for _, a := range list {
		out = append(out, a.RuleID)
	}
	return out
}

func TestWhoSeesWhichAlert(t *testing.T) {
	f := newFixture(t)
	harry := f.person(t, "Harry", "100")
	bob := f.person(t, "Bob", "200")
	f.exec(t, `UPDATE users SET cost_centre = '100' WHERE id = $1`, f.owner)
	team := f.row(t, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`)
	f.alert(t, "alice", "high", f.owner, f.igloo, `{"igloo_name": "risk"}`, 50)
	f.alert(t, "bob", "low", bob, nil, `{}`, 40)
	f.alert(t, "harry", "critical", harry, nil, `{}`, 30)
	f.alert(t, "nobody", "medium", nil, nil, `{"thing": "203.0.0.0/16"}`, 20)
	f.alert(t, "desk", "low", nil, nil, `{"group_id": "`+team+`", "thing": "cores"}`, 10)

	everyone := Viewer{ID: harry, Everywhere: true}
	for what, c := range map[string]struct {
		v    Viewer
		want []string
	}{
		"a role without limits, less what is about its holder": {everyone, []string{"desk", "nobody", "bob", "alice"}},
		"a cost centre":                                 {Viewer{ID: harry, CostCentres: []string{"200"}}, []string{"bob"}},
		"a group, with its team's own":                  {Viewer{ID: harry, Groups: []string{team}}, []string{"desk"}},
		"across a barrier":                              {Viewer{ID: harry, Everywhere: true, Barred: []string{f.owner, bob}}, []string{"desk", "nobody"}},
		"across a barrier with a crossing to the igloo": {Viewer{ID: harry, Everywhere: true, Barred: []string{f.owner, bob}, Opened: []string{f.igloo}}, []string{"desk", "nobody", "alice"}},
		"no role": {Viewer{ID: harry}, nil},
		"the group of a member, though the alert names the person": {Viewer{ID: harry, Groups: []string{f.row(t, `WITH g AS (INSERT INTO groups (name) VALUES ('Risk') RETURNING id) INSERT INTO group_members (group_id, user_id) SELECT id, $1 FROM g RETURNING group_id::text`, bob)}}, []string{"bob"}},
	} {
		got, err := f.svc.List(t.Context(), c.v, Filter{Limit: 50})
		if err != nil || !slices.Equal(names(got), c.want) {
			t.Errorf("%s sees %q, want %q (%v)", what, names(got), c.want, err)
		}
	}

	open, err := f.svc.Open(t.Context(), everyone)
	if err != nil || open["low"] != 2 || open["high"] != 1 || open["medium"] != 1 || open["critical"] != 0 {
		t.Errorf("open alerts = %v, %v", open, err)
	}
	for what, c := range map[string]struct {
		f    Filter
		want []string
	}{
		"severities": {Filter{Severities: []string{"high", "medium"}}, []string{"nobody", "alice"}},
		"a person":   {Filter{User: bob}, []string{"bob"}},
		"an igloo":   {Filter{Igloo: f.igloo}, []string{"alice"}},
		"a rule":     {Filter{Rule: "desk"}, []string{"desk"}},
		"a status":   {Filter{Statuses: []string{"resolved"}}, nil},
	} {
		c.f.Limit = 50
		got, err := f.svc.List(t.Context(), everyone, c.f)
		if err != nil || !slices.Equal(names(got), c.want) {
			t.Errorf("filter by %s: %q, want %q (%v)", what, names(got), c.want, err)
		}
	}
	first, err := f.svc.List(t.Context(), everyone, Filter{Limit: 2})
	if err != nil || len(first) != 2 {
		t.Fatalf("first page %q, %v", names(first), err)
	}
	next, err := f.svc.List(t.Context(), everyone, Filter{Limit: 2, Before: first[1].ID})
	if err != nil || !slices.Equal(names(next), []string{"bob", "alice"}) {
		t.Errorf("next page %q, %v", names(next), err)
	}
	if a := next[1]; a.Person.Name != "Alice" || a.Igloo.Name != "risk" || a.Igloo.Status != "running" || a.Evidence.Value != 95 || len(a.Actions) != 2 {
		t.Errorf("Alice's alert = %+v", a)
	}
	if first[0].Team.Name != "Desk" {
		t.Errorf("the team's alert = %+v", first[0])
	}
}

func TestAnAlertIsHandled(t *testing.T) {
	f := newFixture(t)
	harry, ivan, alice := f.person(t, "Harry", ""), f.person(t, "Ivan", ""), f.owner
	v := Viewer{ID: harry, Everywhere: true}
	f.svc.Handlers = func(context.Context, string, string) ([]string, error) { return []string{harry, ivan, alice}, nil }
	id := f.alert(t, "mining", "high", alice, f.igloo, `{"igloo_name": "risk"}`, 5)
	about := f.alert(t, "about-harry", "high", harry, nil, `{}`, 5)

	code := func(err error) string {
		if p := problem(err); p != nil {
			return p.Code
		}
		if err != nil {
			t.Fatal(err)
		}
		return ""
	}
	if _, err := f.svc.SetStatus(t.Context(), v, about, "resolved", "It was nothing"); code(err) != "not_found" {
		t.Errorf("Harry closes an alert about Harry: %v", err)
	}
	if _, err := f.svc.SetStatus(t.Context(), Viewer{ID: harry}, id, "acknowledged", ""); code(err) != "not_found" {
		t.Errorf("without a role: %v", err)
	}
	got, err := f.svc.SetStatus(t.Context(), v, id, "acknowledged", "")
	if err != nil || got.Status != "acknowledged" || got.StatusBy.Name != "Harry" || !got.StatusAt.Equal(f.now) || got.Actions[1].Status != "waiting" {
		t.Fatalf("acknowledged = %+v, %v", got, err)
	}
	if _, err := f.svc.SetStatus(t.Context(), v, id, "acknowledged", ""); code(err) != "acknowledged" {
		t.Errorf("acknowledged twice: %v", err)
	}

	who, err := f.svc.Assignees(t.Context(), v, id)
	if err != nil || len(who) != 2 || who[0].Name != "Harry" || who[1].Name != "Ivan" {
		t.Errorf("who can take it = %v, %v; never whom it is about", who, err)
	}
	if _, err := f.svc.Assign(t.Context(), v, id, alice); code(err) != "invalid" {
		t.Errorf("given to whom it is about: %v", err)
	}
	if got, err = f.svc.Assign(t.Context(), v, id, ivan); err != nil || got.Assignee.Name != "Ivan" {
		t.Errorf("given to Ivan = %+v, %v", got.Assignee, err)
	}
	if n := f.toldTo(ivan); len(n) != 1 || n[0].Link != "/admin/alerts/"+id {
		t.Errorf("Ivan was told %+v", n)
	}
	if got, err = f.svc.Assign(t.Context(), v, id, ""); err != nil || got.Assignee.ID != "" {
		t.Errorf("given to nobody = %+v, %v", got.Assignee, err)
	}

	if _, err := f.svc.SetStatus(t.Context(), v, id, "resolved", "  "); code(err) != "invalid" {
		t.Errorf("resolved without a note: %v", err)
	}
	f.now = f.now.Add(time.Minute)
	got, err = f.svc.SetStatus(t.Context(), v, id, "resolved", " A training run ")
	if err != nil || got.Status != "resolved" || got.Note != "A training run" {
		t.Fatalf("resolved = %+v, %v", got, err)
	}
	// Whoever closed it decided: the igloo is not stopped after all.
	if a := got.Actions; a[0].Status != "done" || a[1].Status != "cancelled" || a[1].Note == "" {
		t.Errorf("actions = %+v", a)
	}
	if _, err := f.svc.SetStatus(t.Context(), v, id, "false_positive", ""); code(err) != "closed" {
		t.Errorf("closed twice: %v", err)
	}
	if _, err := f.svc.Assign(t.Context(), v, id, ivan); code(err) != "closed" {
		t.Errorf("a closed alert is given to someone: %v", err)
	}
}

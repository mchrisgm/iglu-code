package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// passTutorial completes a tutorial with every quiz answered right.
func passTutorial(t *testing.T, s *Server, who *http.Cookie, id string) {
	t.Helper()
	cat, err := learning.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	answers, last := map[string]int{}, 0
	for i, st := range cat[id].Steps {
		if st.When == "home" {
			continue
		}
		last = i
		if st.Quiz != nil {
			answers[strconv.Itoa(i)] = st.Quiz.Answer
		}
	}
	body, _ := json.Marshal(map[string]any{"step": last, "answers": answers, "completed": true})
	if rec := send(s, http.MethodPut, "/api/tutorials/"+id+"/progress", string(body), who); rec.Code != http.StatusOK {
		t.Fatalf("pass %s = %d %s", id, rec.Code, rec.Body)
	}
}

// Spec §29.3 required training: due dates from the first sign-in, overdue
// notices to the person and their group's owners, a pass that unlocks data
// gated on it (and is audited), and a retake once the pass lapses.
func TestRequiredTrainingIsDueGatesDataAndLapses(t *testing.T) {
	s, pool := changeServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank")
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "carol")
	daveID, carol := userID(t, pool, "Dave Diaz"), userID(t, pool, "Carol Clark")
	for _, q := range []string{
		`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`,
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Training', 'grant',
			'{"learning.required_tutorials": [{"id": "handling-firm-data", "due_days": 14}], "learning.recert_days": 365,
			  "data.data_access": [{"source": "env:uat", "mode": "read", "conditions": {"require_tutorials": ["handling-firm-data"]}}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(`{"slug":"trades-uat","name":"Trades UAT","type":"postgres","environment":"uat",
		"classification":"confidential","owners":[%q],"config":{"host":"trades.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-ro"}}`, carol), frank); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}
	required := func() RequiredTraining {
		t.Helper()
		got := decode[Onboarding](t, send(s, http.MethodGet, "/api/me/onboarding", "", dave)).Required
		if len(got) != 1 {
			t.Fatalf("required = %+v", got)
		}
		return got[0]
	}
	if r := required(); r.Id != "handling-firm-data" || r.Status != "due" || r.DueAt.Before(time.Now().Add(13*24*time.Hour)) {
		t.Errorf("a newcomer's training = %+v (due in 14 days)", r)
	}
	gate := func() GateTutorial {
		t.Helper()
		got := decode[ListMyDataSources200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources", "", dave)).Tutorials
		if len(got) != 1 {
			t.Fatalf("gate tutorials = %+v", got)
		}
		return got[0]
	}
	if g := gate(); g.Id != "handling-firm-data" || g.Title != "Handling firm data in Iglu" || g.Passed {
		t.Errorf("before the pass = %+v", g)
	}

	// Twenty days in, it is overdue: Dave and his group's owner hear once.
	research, _ := twoGroups(t, pool)
	if _, err := pool.Exec(ctx, `UPDATE users SET created_at = now() - interval '20 days' WHERE id = $1`, daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, research, daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, research, carol); err != nil {
		t.Fatal(err)
	}
	if r := required(); r.Status != "overdue" {
		t.Errorf("after 20 days = %+v", r)
	}
	reminders := &learning.Reminders{Progress: s.learning, Fields: s.entitlements, Groups: groups.New(pool), Notify: notify.New(pool), Now: time.Now}
	for range 2 {
		if err := reminders.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var told []string
	rows, err := pool.Query(ctx, `SELECT user_id::text FROM notifications WHERE kind = 'training.overdue' ORDER BY user_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var u string
		_ = rows.Scan(&u)
		told = append(told, u)
	}
	if len(told) != 2 {
		t.Errorf("overdue notices went to %v, want Dave and Carol once each", told)
	}

	// The pass counts, unlocks the data and is audited.
	passTutorial(t, s, dave, "handling-firm-data")
	if r := required(); r.Status != "passed" || r.RetakeAt == nil {
		t.Errorf("after the pass = %+v", r)
	}
	if g := gate(); !g.Passed {
		t.Errorf("the gate after the pass = %+v", g)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('tutorial.passed', 'tutorial.gate_unlocked') AND target_id = 'handling-firm-data'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("audit entries = %d (%v), want the pass and the unlock", n, err)
	}

	// A year on, it lapses: due again in 14 days, on a date that holds.
	if _, err := pool.Exec(ctx, `UPDATE tutorial_progress SET passed_at = now() - interval '400 days' WHERE user_id = $1`, daveID); err != nil {
		t.Fatal(err)
	}
	first := required()
	if first.Status != "due" || first.DueAt.Before(time.Now().Add(13*24*time.Hour)) {
		t.Errorf("a lapsed pass = %+v", first)
	}
	if again := required(); !again.DueAt.Equal(first.DueAt) {
		t.Errorf("the retake date moved: %v then %v", first.DueAt, again.DueAt)
	}
	if g := gate(); g.Passed {
		t.Errorf("a lapsed pass still opens the gate: %+v", g)
	}
}

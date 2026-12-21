package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Spec §29.3 reporting: completion by group and tutorial for learning.report
// and for a group's owners, as JSON and CSV; and training beside each person
// in access reviews (§13.3).
func TestTheCompletionReportAndAccessReviewsShowTraining(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank") // policy_admin: learning.report, reviews.manage
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	alice := signIn(t, s, "microsoft", "alice")
	daveID, ninaID, aliceID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Nina Nash"), userID(t, pool, "Alice Adams")
	var desk string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&desk); err != nil {
		t.Fatal(err)
	}
	var tech string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Tech') RETURNING id::text`).Scan(&tech); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		fmt.Sprintf(`INSERT INTO group_parents (group_id, parent_group_id) VALUES ('%s', '%s')`, desk, tech),
		fmt.Sprintf(`INSERT INTO group_owners (group_id, user_id) VALUES ('%s', '%s')`, desk, daveID),
		fmt.Sprintf(`INSERT INTO group_members (group_id, user_id) VALUES ('%s', '%s'), ('%s', '%s')`, desk, ninaID, desk, aliceID),
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Training', 'grant',
			'{"learning.required_tutorials": [{"id": "handling-firm-data", "due_days": 14}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`,
		// Nina joined a month ago, so her training is overdue.
		fmt.Sprintf(`UPDATE users SET created_at = now() - interval '30 days' WHERE id = '%s'`, ninaID),
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	passTutorial(t, s, alice, "handling-firm-data")
	passTutorial(t, s, nina, "welcome")
	if rec := send(s, http.MethodPut, "/api/tutorials/find-anything/progress", `{"step":1}`, alice); rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}

	type body struct{ Rows []LearningReportRow }
	deskRows := func(rows []LearningReportRow) map[string]LearningReportRow {
		out := map[string]LearningReportRow{}
		for _, r := range rows {
			if r.GroupId.String() == desk {
				out[r.TutorialId] = r
			}
		}
		return out
	}
	all := decode[body](t, call(s, http.MethodGet, "/api/admin/learning/report", frank)).Rows
	got := deskRows(all)
	if r := got["handling-firm-data"]; r.Members != 2 || r.Completed != 1 || r.Overdue != 1 || r.AverageScore == nil || *r.AverageScore != 100 || r.TutorialTitle == "" {
		t.Errorf("Desk, required training = %+v", r)
	}
	if r := got["find-anything"]; r.InProgress != 1 || r.Completed != 0 || r.AverageScore != nil {
		t.Errorf("Desk, a tutorial in progress = %+v", r)
	}
	if r := got["welcome"]; r.Completed != 1 {
		t.Errorf("Desk, welcome = %+v", r)
	}
	// Tech counts the members of Desk, nested under it; Everyone counts everyone.
	var techRequired, everyone int
	for _, r := range all {
		switch {
		case r.GroupId.String() == tech && r.TutorialId == "handling-firm-data":
			techRequired = r.Overdue*10 + r.Completed
		case r.GroupName == "Everyone" && r.TutorialId == "handling-firm-data":
			everyone = r.Members
		}
	}
	if techRequired != 11 || everyone != 4 {
		t.Errorf("Tech's overdue and passed = %d, Everyone's members = %d", techRequired, everyone)
	}

	// The owner sees their own group only; someone with neither is refused.
	own := decode[body](t, call(s, http.MethodGet, "/api/admin/learning/report", dave)).Rows
	if len(own) != len(got) {
		t.Errorf("the owner's report = %+v, want Desk's %d rows", own, len(got))
	}
	if rec := call(s, http.MethodGet, "/api/admin/learning/report", nina); rec.Code != http.StatusForbidden {
		t.Errorf("a member's report = %d", rec.Code)
	}
	rec := call(s, http.MethodGet, "/api/admin/learning/report?format=csv", dave)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.HasPrefix(rec.Body.String(), "group,members,tutorial,title,completed,in_progress,overdue,average_score\n") ||
		!strings.Contains(rec.Body.String(), "Desk,2,handling-firm-data,") {
		t.Errorf("CSV = %d %s %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}

	// Access reviews show each person's training.
	start := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	due := time.Now().AddDate(0, 0, 14).UTC().Format(time.RFC3339)
	rec = send(s, http.MethodPost, "/api/admin/access-reviews", fmt.Sprintf(`{"name":"Desk Q1","group_ids":[%q],"reviewer_rule":"group_owners","cadence":"one_off",
		"start_at":%q,"due_at":%q,"auto_action_on_no_response":"keep"}`, desk, start, due), frank)
	if rec.Code != http.StatusCreated {
		t.Fatalf("review = %d %s", rec.Code, rec.Body)
	}
	mine := decode[ListMyReviews200JSONResponse](t, call(s, http.MethodGet, "/api/reviews/mine", dave)).Items
	training := map[string]string{}
	for _, it := range mine {
		if it.Training != nil {
			training[*it.UserName] = fmt.Sprintf("%d/%d overdue %d", it.Training.Passed, it.Training.Required, it.Training.Overdue)
		}
	}
	if training["Nina Nash"] != "0/1 overdue 1" || training["Alice Adams"] != "1/1 overdue 0" {
		t.Errorf("training in the review = %v", training)
	}
}

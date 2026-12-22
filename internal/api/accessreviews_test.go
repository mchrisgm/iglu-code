package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAnOwnerReviewsTheirGroupThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy_admin: reviews.manage
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	daveID, ninaID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Nina Nash")
	var group string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, group, daveID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, ninaID); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	due := time.Now().AddDate(0, 0, 14).UTC().Format(time.RFC3339)
	body := fmt.Sprintf(`{"name":"Desk Q1","group_ids":[%q],"reviewer_rule":"group_owners","cadence":"quarterly",
		"start_at":%q,"due_at":%q,"auto_action_on_no_response":"keep"}`, group, start, due)

	if rec := send(s, http.MethodPost, "/api/admin/access-reviews", body, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without reviews.manage = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/access-reviews", `{"name":"x","reviewer_rule":"named_users","cadence":"one_off",
		"start_at":"2027-01-01T00:00:00Z","due_at":"2027-01-02T00:00:00Z","auto_action_on_no_response":"keep"}`, frank); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a named review with nobody named = %d %s", rec.Code, rec.Body)
	}
	// What the group gives beyond Everyone's is on the item (spec §13.3).
	if rec := send(s, http.MethodPost, "/api/admin/settings/igloos.max_running_igloos/group-values",
		fmt.Sprintf(`{"group":%q,"value":7}`, group), frank); rec.Code != http.StatusOK {
		t.Fatalf("group value = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, "/api/admin/access-reviews", body, frank)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	review := decode[AccessReview](t, rec)
	if review.Status != "open" || review.Items != 1 {
		t.Fatalf("review = %+v", review)
	}

	mine := decode[ListMyReviews200JSONResponse](t, call(s, http.MethodGet, "/api/reviews/mine", dave))
	if mine.RemovesAtOnce {
		t.Fatal("removals wait for the close by default")
	}
	if len(mine.Items) != 1 || mine.Items[0].UserName == nil || *mine.Items[0].UserName != "Nina Nash" {
		t.Fatalf("Dave's reviews = %+v", mine.Items)
	}
	if gives := mine.Items[0].GroupEntitlements; gives == nil || len(*gives) != 1 || (*gives)[0].Key != "igloos.max_running_igloos" || (*gives)[0].Value != 7.0 {
		t.Fatalf("what the group gives = %+v", gives)
	}
	if own := decode[ListMyReviews200JSONResponse](t, call(s, http.MethodGet, "/api/reviews/mine", nina)); len(own.Items) != 0 {
		t.Fatalf("Nina sees her own access: %+v", own.Items)
	}
	if me := decode[Me](t, call(s, http.MethodGet, "/api/me", dave)); me.ReviewItems != 1 {
		t.Fatalf("Dave's /api/me says %d review items", me.ReviewItems)
	}
	item := mine.Items[0].Id.String()
	decide := func(who *http.Cookie, b string) int {
		return send(s, http.MethodPost, "/api/reviews/items/"+item+"/decide", b, who).Code
	}
	if code := decide(nina, `{"decision":"keep"}`); code != http.StatusForbidden {
		t.Fatalf("Nina deciding her own access = %d", code)
	}
	if code := decide(dave, `{"decision":"remove"}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("a removal without a reason = %d", code)
	}
	if code := decide(dave, `{"decision":"remove","reason":"Moved to another desk"}`); code != http.StatusOK {
		t.Fatalf("remove = %d", code)
	}
	got := decode[GetAccessReview200JSONResponse](t, call(s, http.MethodGet, "/api/admin/access-reviews/"+review.Id.String(), frank))
	if got.Review.Decided != 1 || got.Review.Removed != 1 || got.Items[0].Decision == nil || *got.Items[0].Decision != "remove" {
		t.Fatalf("after the decision = %+v", got)
	}
	report := "/api/admin/access-reviews/" + review.Id.String() + "/report?format="
	if rec := call(s, http.MethodGet, report+"csv", dave); rec.Code != http.StatusForbidden {
		t.Fatalf("a report for someone without reviews.manage = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, report+"pdf", frank); rec.Code != http.StatusBadRequest {
		t.Fatalf("an unknown report format = %d", rec.Code)
	}
	rec = call(s, http.MethodGet, report+"csv", frank)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), "subject_type,group,person,") ||
		!strings.Contains(rec.Body.String(), "membership,Desk,Nina Nash,Dave Diaz,remove,Dave Diaz,") {
		t.Fatalf("csv report = %d %s", rec.Code, rec.Body)
	}
	rec = call(s, http.MethodGet, report+"html", frank)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "100% (1 of 1)") ||
		!strings.Contains(rec.Body.String(), "Moved to another desk") || !strings.Contains(rec.Header().Get("Content-Disposition"), ".html") {
		t.Fatalf("html report = %d %s", rec.Code, rec.Body)
	}
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action IN ('access_review.create', 'access_review.decide', 'access_review.start', 'access_review.report')`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 4 { // the start is the service's, which has no audit log in this test server
		t.Fatalf("audited %d create, decide and report events", events)
	}
}

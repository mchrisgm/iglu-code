package api

import (
	"net/http"
	"strings"
	"testing"
)

type noticeList struct {
	Notifications []Notification
	Unread        int
	NextBefore    *string `json:"next_before"`
}

func notices(t *testing.T, s *Server, who *http.Cookie, query string) noticeList {
	t.Helper()
	rec := call(s, http.MethodGet, "/api/notifications"+query, who)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET notifications = %d %s", rec.Code, rec.Body)
	}
	return decode[noticeList](t, rec)
}

func TestAccessRequestsTellDecidersAndTheRequester(t *testing.T) {
	s, _ := authServer(t)
	nina := signIn(t, s, "microsoft", "nina") // in no group, so deciders with the role are told
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: access_requests.decide
	dave := signIn(t, s, "microsoft", "dave")

	made := decode[AccessRequest](t, send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"Training","days":3}`, nina))
	got := notices(t, s, jane, "")
	if got.Unread != 1 || len(got.Notifications) != 1 || got.Notifications[0].Kind != "access_request.pending" || got.Notifications[0].Link != "/requests" ||
		got.Notifications[0].Title != "Nina Nash asked for access" || !strings.Contains(got.Notifications[0].Body, ": 8, for 3 days. Training") {
		t.Fatalf("Jane's notices = %+v", got)
	}
	if n := notices(t, s, dave, ""); n.Unread != 0 || len(n.Notifications) != 0 {
		t.Errorf("Dave, who cannot decide, got %+v", n)
	}
	if rec := send(s, http.MethodPost, "/api/access-requests/"+made.Id.String()+"/decision", `{"approve":false,"note":"Not now"}`, jane); rec.Code != http.StatusOK {
		t.Fatalf("decide = %d %s", rec.Code, rec.Body)
	}
	got = notices(t, s, nina, "")
	if got.Unread != 1 || got.Notifications[0].Kind != "access_request.decided" || got.Notifications[0].Severity != NotificationSeverityWarning ||
		!strings.HasSuffix(got.Notifications[0].Body, ": 8, for 3 days. Jane Jones wrote: Not now") {
		t.Fatalf("Nina's notices = %+v", got)
	}

	// Marking read counts down; an id that is not yours changes nothing.
	janes := notices(t, s, jane, "").Notifications[0].Id.String()
	rec := send(s, http.MethodPost, "/api/notifications/read", `{"ids":["`+janes+`"]}`, nina)
	if rec.Code != http.StatusOK || decode[struct{ Unread int }](t, rec).Unread != 1 {
		t.Errorf("Nina marking Jane's notice = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, "/api/notifications/read", `{}`, nina)
	if rec.Code != http.StatusOK || decode[struct{ Unread int }](t, rec).Unread != 0 {
		t.Errorf("mark all read = %d %s", rec.Code, rec.Body)
	}
	if n := notices(t, s, jane, "?limit=1"); len(n.Notifications) != 1 || n.NextBefore == nil || *n.NextBefore != janes {
		t.Errorf("a full page has no cursor: %+v", n)
	}
	if n := notices(t, s, nina, ""); n.Notifications[0].ReadAt == nil {
		t.Errorf("still unread: %+v", n.Notifications[0])
	}
	if rec := call(s, http.MethodGet, "/api/notifications"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}
}

func TestPeopleMuteKindsButNotCriticalOnes(t *testing.T) {
	s, _ := authServer(t)
	nina := signIn(t, s, "microsoft", "nina")
	put := func(kind, body string) int {
		t.Helper()
		return send(s, http.MethodPut, "/api/notifications/kinds/"+kind, body, nina).Code
	}
	if c := put("access_request.decided", `{"muted":true}`); c != http.StatusNoContent {
		t.Fatalf("mute = %d", c)
	}
	for kind, want := range map[string]int{"alert.audit_chain": http.StatusUnprocessableEntity, "no.such": http.StatusUnprocessableEntity} {
		if c := put(kind, `{"muted":true}`); c != want {
			t.Errorf("mute %s = %d, want %d", kind, c, want)
		}
	}
	rec := call(s, http.MethodGet, "/api/notifications/kinds", nina)
	kinds := decode[struct{ Kinds []NotificationKind }](t, rec).Kinds
	if rec.Code != http.StatusOK || len(kinds) == 0 {
		t.Fatalf("kinds = %d %s", rec.Code, rec.Body)
	}
	for _, k := range kinds {
		if k.Muted != (k.Id == "access_request.decided") {
			t.Errorf("%s muted = %v", k.Id, k.Muted)
		}
		if k.Critical != (k.Id == "alert.audit_chain" || k.Id == "alert.break_glass" || k.Id == "alert.company_sign_in" || k.Id == "alert.change_approval" || k.Id == "alert.critical" || k.Id == "alert.drive_unavailable" || k.Id == "alert.scim_leavers" || k.Id == "device.new" || k.Id == "igloo.duplicated" || k.Id == "igloo.exported" || k.Id == "igloo.workspace_logs" || k.Id == "igloo.support_access" || k.Id == "igloo.emergency_stop" || k.Id == "igloo.host_maintenance" || k.Id == "site.inspected") || k.Label == "" {
			t.Errorf("%+v", k)
		}
	}
	if c := put("access_request.decided", `{"muted":false}`); c != http.StatusNoContent {
		t.Errorf("unmute = %d", c)
	}
}

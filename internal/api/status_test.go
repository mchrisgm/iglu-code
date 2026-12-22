package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/status"
)

func statusOf(t *testing.T, s *Server, cookies ...*http.Cookie) map[string]string {
	t.Helper()
	rec := call(s, http.MethodGet, "/status.json", cookies...)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status.json = %d %s", rec.Code, rec.Body)
	}
	page := decode[StatusPage](t, rec)
	out := map[string]string{"": string(page.Status)}
	for _, c := range page.Components {
		out[c.Id] = string(c.State)
		if c.Message != nil {
			out[c.Id+".message"] = *c.Message
		}
	}
	return out
}

func TestTheStatusPageShowsChecksAndOverrides(t *testing.T) {
	s, pool := authServer(t)
	s.statusStore = status.NewStore(pool)
	s.status = status.New(status.Sources{
		Checks: func(context.Context) map[string]error {
			return map[string]error{"database": nil, "entra": errors.New("down")}
		},
		Overrides: s.statusStore.Overrides,
	})

	// Anyone on the LAN sees it, and a failing check shows (spec §19.6, §33).
	got := statusOf(t, s)
	if got["sign-in"] != "outage" || got["egress"] != "operational" || got[""] != "outage" {
		t.Fatalf("status = %v", got)
	}
	page := call(s, http.MethodGet, "/status")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Sign-in") ||
		!strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(page.Header().Get("Content-Security-Policy"), "style-src "+status.StyleHash) {
		t.Fatalf("GET /status = %d %v %s", page.Code, page.Header(), page.Body)
	}

	jane := signIn(t, s, "microsoft", "jane") // helpdesk: status.manage
	dave := signIn(t, s, "microsoft", "dave")
	const egress = "/api/admin/status/components/egress/override"
	if rec := send(s, http.MethodPut, egress, `{"state":"maintenance"}`, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("Dave's override = %d", rec.Code)
	}
	for body, code := range map[string]int{
		`{"state":"broken"}`: http.StatusBadRequest,
		`{"state":"outage","expires_at":"2000-01-01T00:00:00Z"}`:          http.StatusBadRequest,
		`{"state":"outage","message":"` + strings.Repeat("x", 281) + `"}`: http.StatusBadRequest,
	} {
		if rec := send(s, http.MethodPut, egress, body, jane); rec.Code != code {
			t.Errorf("PUT %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPut, "/api/admin/status/components/node-9/override", `{"state":"outage"}`, jane); rec.Code != http.StatusNotFound {
		t.Fatalf("override of a node the page does not show = %d", rec.Code)
	}
	if rec := send(s, http.MethodPut, egress, `{"state":"maintenance","message":"Firewall work until 14:00"}`, jane); rec.Code != http.StatusNoContent {
		t.Fatalf("Jane's override = %d %s", rec.Code, rec.Body)
	}
	got = statusOf(t, s)
	if got["egress"] != "maintenance" || got["egress.message"] != "Firewall work until 14:00" {
		t.Fatalf("after the override: %v", got)
	}
	if rec := send(s, http.MethodDelete, egress, "", jane); rec.Code != http.StatusNoContent {
		t.Fatalf("clear = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, egress, "", jane); rec.Code != http.StatusNotFound {
		t.Fatalf("clear again = %d", rec.Code)
	}
	if got = statusOf(t, s); got["egress"] != "operational" {
		t.Fatalf("after clearing: %v", got)
	}
	audited := events(t, pool)
	if !slices.ContainsFunc(audited, func(e string) bool {
		return strings.HasPrefix(e, "status.override_set success") && strings.Contains(e, "Firewall work")
	}) ||
		!slices.ContainsFunc(audited, func(e string) bool { return strings.HasPrefix(e, "status.override_cleared success") }) {
		t.Fatalf("audit = %v", audited)
	}

	// With status.public_on_lan off, only signed-in people see it.
	carol := signIn(t, s, "microsoft", "carol")
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"status.public_on_lan","value":false}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("setting = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/status.json"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /status.json = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/status"); rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), "Egress") {
		t.Fatalf("anonymous /status = %d %s", rec.Code, rec.Body)
	}
	statusOf(t, s, dave)
}

func TestAdminsPostIncidentsAndMaintenance(t *testing.T) {
	s, pool := authServer(t)
	s.statusStore = status.NewStore(pool)
	var pve error
	s.status = status.New(status.Sources{
		Checks: func(context.Context) map[string]error {
			return map[string]error{"database": nil, "proxmox": pve}
		},
		Nodes:     func(context.Context) ([]status.Node, error) { return []status.Node{{Name: "pve-a", Online: true}}, nil },
		Overrides: s.statusStore.Overrides,
		Incidents: s.statusStore.Incidents,
		Days:      s.statusStore.Days,
	})
	jane := signIn(t, s, "microsoft", "jane")
	const posts = "/api/admin/status/incidents"
	for body, field := range map[string]string{
		`{"kind":"incident","title":"  "}`:                                      "title",
		`{"kind":"incident","title":"x","components":["pve-a"]}`:                "components",
		`{"kind":"incident","title":"x","impact":"maintenance"}`:                "impact",
		`{"kind":"maintenance","title":"x","starts_at":"2030-01-01T00:00:00Z"}`: "ends_at",
		`{"kind":"maintenance","title":"x","ends_at":"2030-01-01T00:00:00Z"}`:   "starts_at",
		`{"kind":"rumour","title":"x"}`:                                         "kind",
	} {
		rec := send(s, http.MethodPost, posts, body, jane)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"`+field+`"`) {
			t.Errorf("POST %s = %d %s", body, rec.Code, rec.Body)
		}
	}

	rec := send(s, http.MethodPost, posts, `{"kind":"incident","title":"Git pushes fail","body":"We are **looking**.","components":["git-access"],"impact":"outage"}`, jane)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST incident = %d %s", rec.Code, rec.Body)
	}
	inc := decode[StatusIncident](t, rec)
	rec = send(s, http.MethodPost, posts, `{"kind":"maintenance","title":"Firewall upgrade","components":["egress"],"starts_at":"2030-01-01T20:00:00Z","ends_at":"2030-01-01T22:00:00Z"}`, jane)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST maintenance = %d %s", rec.Code, rec.Body)
	}

	page := decode[StatusPage](t, call(s, http.MethodGet, "/status.json"))
	if len(page.Incidents.Active) != 1 || len(page.Incidents.Upcoming) != 1 || page.Incidents.Upcoming[0].Impact != "maintenance" {
		t.Fatalf("incidents = %+v", page.Incidents)
	}
	if got := statusOf(t, s); got["git-access"] != "outage" || got["egress"] != "operational" {
		t.Fatalf("states = %v", got)
	}
	html := call(s, http.MethodGet, "/status").Body.String()
	// Who posted is for admins: anyone on the LAN reads these pages (§19.6).
	for _, path := range []string{"/status", "/status.json", "/status/feed.atom"} {
		if rec := call(s, http.MethodGet, path); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Git pushes fail") ||
			strings.Contains(strings.ToLower(rec.Body.String()), "jane") || strings.Contains(rec.Body.String(), userID(t, pool, "Jane Jones")) {
			t.Errorf("%s = %d, names who posted or lacks the incident: %s", path, rec.Code, rec.Body)
		}
	}
	for _, want := range []string{"Happening now", "Git pushes fail", "<strong>looking</strong>", "Planned maintenance", "Firewall upgrade"} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	at := "/api/admin/status/incidents/" + inc.Id.String()
	if rec := send(s, http.MethodPatch, at, `{"version":7,"update":"x"}`, jane); rec.Code != http.StatusConflict {
		t.Fatalf("stale PATCH = %d", rec.Code)
	}
	rec = send(s, http.MethodPatch, at, `{"version":1,"update":"Fixed by restarting the broker.","resolve":true}`, jane)
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve = %d %s", rec.Code, rec.Body)
	}
	if done := decode[StatusIncident](t, rec); done.ResolvedAt == nil || len(done.Updates) != 1 || done.Version != 2 {
		t.Fatalf("resolved = %+v", done)
	}
	if rec := send(s, http.MethodPatch, at, `{"version":2,"resolve":false}`, jane); rec.Code != http.StatusBadRequest {
		t.Fatalf("reopen = %d", rec.Code)
	}
	if got := statusOf(t, s); got["git-access"] != "operational" {
		t.Fatalf("after resolving: %v", got)
	}
	if list := decode[ListStatusIncidents200JSONResponse](t, call(s, http.MethodGet, posts, jane)); len(list.Incidents) != 2 {
		t.Fatalf("admin list = %d", len(list.Incidents))
	}

	// While Proxmox is away the page shows no nodes, but a post about one can
	// still be updated.
	rec = send(s, http.MethodPost, posts, `{"kind":"incident","title":"A node is slow","components":["node-1"]}`, jane)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST about a node = %d %s", rec.Code, rec.Body)
	}
	node := posts + "/" + decode[StatusIncident](t, rec).Id.String()
	pve = errors.New("down")
	s.status.Forget()
	if rec := send(s, http.MethodPatch, node, `{"version":1,"update":"Moving igloos off it."}`, jane); rec.Code != http.StatusOK {
		t.Fatalf("PATCH while Proxmox is away = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, node, `{"version":2,"components":["nothing"]}`, jane); rec.Code != http.StatusBadRequest {
		t.Fatalf("PATCH to an unknown component = %d", rec.Code)
	}
	audited := events(t, pool)
	if !slices.ContainsFunc(audited, func(e string) bool { return strings.HasPrefix(e, "status.incident_create success") }) ||
		!slices.ContainsFunc(audited, func(e string) bool {
			return strings.HasPrefix(e, "status.incident_change success") && strings.Contains(e, `"resolved": true`)
		}) {
		t.Fatalf("audit = %v", audited)
	}

	// A measured minute shows as history with uptime.
	st, err := s.status.Current(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	record := s.statusStore.EachMinute(func() time.Time { return clock }, func(context.Context) (status.Status, error) { return st, nil })
	for range 6 { // it runs several times a minute and counts each minute once
		if err := record(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	clock = clock.Add(time.Minute)
	if err := record(context.Background()); err != nil {
		t.Fatal(err)
	}
	var minutes int
	if err := pool.QueryRow(context.Background(), "SELECT max(minutes) FROM status_days").Scan(&minutes); err != nil || minutes != 2 {
		t.Fatalf("minutes = %d, %v", minutes, err)
	}
	s.status.Forget()
	page = decode[StatusPage](t, call(s, http.MethodGet, "/status.json"))
	c := page.Components[0]
	if c.Uptime == nil || *c.Uptime != 100 || c.History == nil || len(*c.History) != 90 || (*c.History)[89].State == nil {
		t.Fatalf("component = %+v", c)
	}
}

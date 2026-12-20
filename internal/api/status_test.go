package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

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

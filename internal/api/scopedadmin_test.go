package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Spec §4.1: a role limited to a cost centre works on the igloos and sites
// of that cost centre, and on nobody else's.
func TestARoleForACostCentreReachesItsOwnIgloosAndSites(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "harry")
	dave := signIn(t, s, "microsoft", "dave")
	aliceIgloo := hostingIgloo(t, s, pool) // sets s.igloos and s.hosting
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run(`UPDATE users SET cost_centre = CASE display_name WHEN 'Alice Adams' THEN 'CC-42' ELSE 'CC-99' END`)
	run(`INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $1, '{"type":"cost_centres","values":["CC-42"]}'::jsonb FROM roles r WHERE r.name IN ('helpdesk', 'security', 'admin')`,
		userID(t, pool, "Dave Diaz"))
	rec := send(s, http.MethodPost, "/api/igloos/"+aliceIgloo+"/sites", `{"name":"myriskapp","type":"live_port","port":8501}`, alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create site = %d %s", rec.Code, rec.Body)
	}
	site := "/api/admin/sites/" + decode[Site](t, rec).Id.String()
	igloo := "/api/admin/igloos/" + aliceIgloo

	// Stopped, so no agent is asked: 409 is past the guard and the handler's check.
	run(`UPDATE igloos SET status = 'stopped'`)
	routes := []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, igloo + "/live", "", http.StatusOK},
		{http.MethodGet, igloo + "/processes", "", http.StatusConflict},
		{http.MethodGet, igloo + "/ports", "", http.StatusConflict},
		{http.MethodPost, igloo + "/workspace-logs", `{"unit":"iglu-agent","reason":"helping with a fault"}`, http.StatusConflict},
		{http.MethodPost, igloo + "/message", `{"text":"hello"}`, http.StatusOK},
		{http.MethodPost, site + "/inspect", `{"reason":"checking a report"}`, http.StatusOK},
		{http.MethodPatch, site, `{"exposure":"private","reason":"too wide"}`, http.StatusOK},
		{http.MethodPost, site + "/suspend", `{"reason":"checking a report"}`, http.StatusOK},
		{http.MethodPost, site + "/unsuspend", "", http.StatusOK},
		{http.MethodPost, site + "/revoke", `{"reason":"checking a report"}`, http.StatusNoContent},
	}
	// Outside the cost centre first, so nothing is changed yet.
	run(`UPDATE users SET cost_centre = 'CC-99' WHERE display_name = 'Alice Adams'`)
	for _, c := range routes {
		if rec := send(s, c.method, c.path, c.body, dave); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
			t.Errorf("another cost centre: %s %s = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	listed := func() int {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/sites", dave)
		if rec.Code != http.StatusOK {
			t.Fatalf("list sites = %d %s", rec.Code, rec.Body)
		}
		return len(decode[ListAdminSites200JSONResponse](t, rec).Sites)
	}
	if n := listed(); n != 0 {
		t.Errorf("another cost centre: %d sites listed", n)
	}
	run(`UPDATE users SET cost_centre = 'CC-42' WHERE display_name = 'Alice Adams'`)
	if n := listed(); n != 1 {
		t.Errorf("own cost centre: %d sites listed", n)
	}
	for _, c := range routes {
		if rec := send(s, c.method, c.path, c.body, dave); rec.Code != c.want {
			t.Errorf("own cost centre: %s %s = %d %s, want %d", c.method, c.path, rec.Code, rec.Body, c.want)
		}
	}

	// A message changes nothing of theirs, so an old sign-in is enough (D-312).
	run(`UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`)
	if rec := send(s, http.MethodPost, igloo+"/message", `{"text":"hello"}`, dave); rec.Code != http.StatusOK {
		t.Errorf("message with an old sign-in = %d %s", rec.Code, rec.Body)
	}
}

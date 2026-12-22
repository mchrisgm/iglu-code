package api

import (
	"net/http"
	"testing"
)

// Spec §29.2: an admin finds suspended people, held names and other people's
// sites; nobody else does.
func TestAdminsFindSuspendedPeopleSitesAndHeldNames(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "alice")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	alice := userID(t, pool, "Alice Adams")
	exec(`WITH ig AS (INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'host', 'running') RETURNING id)
		INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure) SELECT id, $1, 'zebrasite', 'live_port', 8501, 'private' FROM ig`, alice)
	exec(`INSERT INTO site_names (name, kind, until) VALUES ('zebraheld', 'cooldown', now() + interval '1 day')`)
	exec(`UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, alice)
	find := func(who *http.Cookie, q string) map[string][]SearchResult {
		out := map[string][]SearchResult{}
		for _, g := range decode[SearchResults](t, send(s, http.MethodGet, "/api/search?q="+q, "", who)).Groups {
			out[string(g.Type)] = g.Results
		}
		return out
	}
	if got := find(carol, "alice")["person"]; len(got) != 1 {
		t.Errorf("an admin's suspended person = %+v", got)
	}
	got := find(carol, "zebra")
	if len(got["site"]) != 1 || got["site"][0].Link == nil || *got["site"][0].Link != "/admin/hosting" || len(got["site_name"]) != 1 {
		t.Errorf("an admin's sites and names = %+v", got)
	}
	if got := find(dave, "alice")["person"]; len(got) != 0 {
		t.Errorf("a suspended person found without users.read: %+v", got)
	}
	if got := find(dave, "zebra"); len(got) != 0 {
		t.Errorf("someone else's site found without hosting.read_all: %+v", got)
	}

	// A scoped admin finds what is in their scope and nothing beyond it.
	signIn(t, s, "microsoft", "nina")
	made(t, s, carol, `{"name":"desk_hosting","permissions":["hosting.read_all"]}`)
	exec(`UPDATE users SET cost_centre = CASE display_name WHEN 'Alice Adams' THEN 'CC-1' ELSE 'CC-2' END`)
	exec(`WITH ig AS (INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'host', 'running') RETURNING id)
		INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure) SELECT id, $1, 'zebranina', 'live_port', 8501, 'private' FROM ig`, userID(t, pool, "Nina Nash"))
	exec(`INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT id, 'user', $1, '{"type":"cost_centres","values":["CC-1"]}'::jsonb FROM roles WHERE name = 'desk_hosting'`, userID(t, pool, "Dave Diaz"))
	if got := find(signIn(t, s, "microsoft", "dave"), "zebra"); len(got["site"]) != 1 || got["site"][0].Title != "zebrasite" || len(got["site_name"]) != 0 {
		t.Errorf("a scoped admin found %+v, want Alice's site only", got)
	}
}

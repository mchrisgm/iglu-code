package api

import (
	"net/http"
	"strings"
	"testing"
)

// An author sees a draft as someone takes it: steps that do not apply left
// out and variables filled from that person's access (spec §29.3).
func TestTutorialPreviewAsAPerson(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	var aliceID, carolID string
	for code, id := range map[string]*string{"carol": &carolID, "alice": &aliceID} {
		who := carol
		if code == "alice" {
			who = alice
		}
		me := decode[Me](t, call(s, http.MethodGet, "/api/me", who))
		*id = me.Id.String()
	}
	const doc = `{"id":"p","version":1,"title":"P","audience":["admin"],"duration_min":1,"requires":"'learning.manage' in permissions",
		"steps":[{"title":"All","body":"Use {{first_entitled('apps')}}."},{"title":"Authors","when":"'learning.manage' in permissions"}]}`
	preview := func(user string, who *http.Cookie) (int, string) {
		body := `{"document":` + doc + `}`
		if user != "" {
			body = `{"user":"` + user + `","document":` + doc + `}`
		}
		rec := send(s, http.MethodPost, "/api/admin/tutorials/preview", body, who)
		return rec.Code, rec.Body.String()
	}
	if code, body := preview("", carol); code != http.StatusOK || !strings.Contains(body, `"offered":true`) || strings.Contains(body, "{{") || !strings.Contains(body, "Authors") {
		t.Errorf("as oneself = %d %s", code, body)
	}
	if code, body := preview(aliceID, carol); code != http.StatusOK || !strings.Contains(body, `"offered":false`) || strings.Contains(body, "Authors") {
		t.Errorf("as a developer = %d %s", code, body)
	}
	var seen int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'tutorial.preview_as' AND target_id = $1`, aliceID).Scan(&seen); err != nil || seen != 1 {
		t.Errorf("preview_as audited %d times (%v)", seen, err)
	}
	if code, _ := preview("", alice); code != http.StatusForbidden {
		t.Errorf("without learning.manage = %d", code)
	}
	// Across an information barrier she is not there at all.
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, carolID, trading, aliceID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b`, research, trading); err != nil {
		t.Fatal(err)
	}
	if code, body := preview(aliceID, carol); code != http.StatusNotFound {
		t.Errorf("across a barrier = %d %s", code, body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE barriers SET enabled = false`); err != nil {
		t.Fatal(err)
	}
	// Seeing another person's access needs roles.read as well.
	rec := send(s, http.MethodPost, "/api/admin/roles", `{"name":"author","permissions":["learning.manage"]}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("role = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT id, 'user', $1::uuid FROM roles WHERE name = 'author'`, aliceID); err != nil {
		t.Fatal(err)
	}
	if code, body := preview("", alice); code != http.StatusOK {
		t.Errorf("an author as themselves = %d %s", code, body)
	}
	if code, body := preview(carolID, alice); code != http.StatusForbidden {
		t.Errorf("an author as someone else = %d %s", code, body)
	}
}

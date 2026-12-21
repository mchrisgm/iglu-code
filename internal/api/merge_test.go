package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnAdminMergesAPersonIntoAnother(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: may suspend, not merge
	hugo := signIn(t, s, "github", "hugo")      // GitHub only
	signIn(t, s, "microsoft", "dave")
	hugoID, daveID := userID(t, pool, "Hugo Hale"), userID(t, pool, "Dave Diaz")
	merge := func(who *http.Cookie, from, into string) int {
		return send(s, http.MethodPost, "/api/admin/users/"+from+"/merge", `{"into":"`+into+`"}`, who).Code
	}

	if got := merge(jane, hugoID, daveID); got != http.StatusForbidden {
		t.Errorf("helpdesk merge = %d, want 403", got)
	}
	if got := merge(carol, hugoID, hugoID); got != http.StatusConflict {
		t.Errorf("merge into themselves = %d, want 409", got)
	}
	if got := merge(carol, hugoID, daveID); got != http.StatusOK {
		t.Fatalf("merge = %d, want 200", got)
	}
	if call(s, http.MethodGet, "/api/me", hugo).Code != http.StatusUnauthorized {
		t.Error("the merged person is still signed in")
	}
	// Hugo's GitHub account now signs Dave in.
	again := signIn(t, s, "github", "hugo")
	var me struct{ ID string }
	if err := json.Unmarshal(call(s, http.MethodGet, "/api/me", again).Body.Bytes(), &me); err != nil || me.ID != daveID {
		t.Errorf("GitHub sign-in after the merge is user %q (%v), want Dave %s", me.ID, err, daveID)
	}

	// Dave keeps his Microsoft name after the GitHub sign-in.
	list := call(s, http.MethodGet, "/api/admin/users?q=hugo&status=suspended", carol).Body.String()
	if !strings.Contains(list, `"suspended_by":"merged"`) || !strings.Contains(list, `"merged_into":"Dave Diaz"`) || !strings.Contains(list, `"can_merge":false`) {
		t.Errorf("the list does not show Hugo as merged into Dave: %s", list)
	}
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'user.merge' AND target_id = $1 AND details_json->>'into' = $2", hugoID, daveID).Scan(&n); err != nil || n != 1 {
		t.Errorf("user.merge audit events = %d (%v), want 1", n, err)
	}
	if got := merge(carol, hugoID, daveID); got != http.StatusConflict {
		t.Errorf("merging again = %d, want 409", got)
	}
}

// Spec §4.1, §5.9: merging moves group memberships, so it meets the checks
// every other way into a group meets.
func TestMergeMeetsTheGroupChecks(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	signIn(t, s, "github", "hugo")
	signIn(t, s, "microsoft", "dave")
	hugoID, daveID := userID(t, pool, "Hugo Hale"), userID(t, pool, "Dave Diaz")
	research, trading := twoGroups(t, pool)
	merge := func() *httptest.ResponseRecorder {
		return send(s, http.MethodPost, "/api/admin/users/"+hugoID+"/merge", `{"into":"`+daveID+`"}`, carol)
	}
	join := func(group, user string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, user); err != nil {
			t.Fatal(err)
		}
	}

	// Across an information barrier: Hugo is on one side, Dave on the other.
	join(trading, hugoID)
	join(research, daveID)
	barrier := `{"name":"Research and Trading","mode":"block","owner":"` + userID(t, pool, "Carol Clark") + `","enabled":true,"side_a":["` + research + `"],"side_b":["` + trading + `"]}`
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	if rec := send(s, http.MethodPost, "/api/admin/barriers", barrier, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	if rec := merge(); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "barrier_conflict" {
		t.Fatalf("merge across a barrier = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM group_members WHERE group_id = $1`, trading); err != nil {
		t.Fatal(err)
	}

	// Membership through a linked GitHub team or Entra group moves with the
	// account, so it counts as much as one added by hand.
	for provider, who := range map[string]string{"github": hugoID, "microsoft": daveID} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO external_groups (provider, subject, group_id, name)
			SELECT provider, subject, 'team-1', 'Team' FROM identities WHERE user_id = $1 AND provider = $2`, who, provider); err != nil {
			t.Fatal(err)
		}
	}
	link := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, trading); err != nil {
			t.Fatal(err)
		}
	}
	link(`INSERT INTO group_external_links (group_id, provider, group_ref) VALUES ($1, 'github', 'team-1')`)
	if rec := merge(); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "barrier_conflict" {
		t.Fatalf("merge across a barrier held through a GitHub team = %d %s", rec.Code, rec.Body)
	}
	link(`DELETE FROM group_external_links WHERE group_id = $1`)
	if _, err := pool.Exec(t.Context(), `DELETE FROM external_groups WHERE group_id = 'team-1'`); err != nil {
		t.Fatal(err)
	}

	// Into a group that holds a role the admin could not give by hand.
	var role string
	if err := pool.QueryRow(t.Context(), `SELECT id::text FROM roles WHERE name = 'command_auditor'`).Scan(&role); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json, created_by)
		VALUES ($1, 'iglu_group', $2, '{"type":"global"}', $3)`, role, trading, daveID); err != nil {
		t.Fatal(err)
	}
	join(trading, hugoID)
	if rec := merge(); rec.Code != http.StatusForbidden {
		t.Fatalf("merge into a role group = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM group_members WHERE group_id = $1`, trading); err != nil {
		t.Fatal(err)
	}

	// An ordinary merge still works.
	join(research, hugoID)
	if rec := merge(); rec.Code != http.StatusOK {
		t.Errorf("ordinary merge = %d %s", rec.Code, rec.Body)
	}
}

package api

import (
	"encoding/json"
	"net/http"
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

	// Signing in took the name from GitHub, so Dave is now called Hugo Hale too.
	list := call(s, http.MethodGet, "/api/admin/users?q=hugo&status=suspended", carol).Body.String()
	if !strings.Contains(list, `"suspended_by":"merged"`) || !strings.Contains(list, `"merged_into":"Hugo Hale"`) || !strings.Contains(list, `"can_merge":false`) {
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

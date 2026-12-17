package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestAnAdminFindsAPersonToGiveARoleTo(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "alice")
	signIn(t, s, "github", "hugo")
	const people = "/api/admin/role-assignments/people"

	rec := call(s, http.MethodGet, people+"?q=ALICE", carol)
	got := decode[struct{ People []Person }](t, rec)
	if rec.Code != http.StatusOK || len(got.People) != 1 || got.People[0].Name != "Alice Adams" ||
		got.People[0].Id.String() != userID(t, pool, "Alice Adams") || got.People[0].Login != "alice@firm.example" {
		t.Errorf("?q=ALICE = %d %s", rec.Code, rec.Body)
	}
	// Nobody found is an empty list, never null; so is no query at all.
	for _, query := range []string{"?q=hugo", "?q=a", "", "?q=alice" + strings.Repeat("+", 96)} {
		rec := call(s, http.MethodGet, people+query, carol)
		if got := decode[struct{ People []Person }](t, rec); rec.Code != http.StatusOK || got.People == nil || len(got.People) != 0 {
			t.Errorf("%q = %d %s, want an empty list", query, rec.Code, rec.Body)
		}
	}

	erin := signIn(t, s, "microsoft", "erin") // auditor: reads roles, cannot give them
	rec = call(s, http.MethodGet, people+"?q=alice", erin)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "forbidden" {
		t.Errorf("an auditor searching = %d %+v", rec.Code, got)
	}
}

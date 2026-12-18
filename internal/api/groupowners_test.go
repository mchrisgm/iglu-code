package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
)

func TestAnOwnerSeesTheirGroupsAndManagesTheirMembersWithoutARole(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	for _, code := range []string{"carol", "dave", "alice", "bob"} {
		signIn(t, s, "microsoft", code)
	}
	carolID, daveID, aliceID, bobID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Alice Adams"), userID(t, pool, "Bob Brown")
	newGroup := func(d groups.Draft) string {
		t.Helper()
		g, err := s.groups.Create(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return g.ID
	}
	const base = "/api/admin/groups"
	tech := newGroup(groups.Draft{Name: "Technology", Owners: []string{carolID}})
	quants := newGroup(groups.Draft{Name: "Quant Developers", CostCentre: "CC-700", Owners: []string{daveID}, Parents: []string{tech}})
	rates := newGroup(groups.Draft{Name: "Rates", Owners: []string{carolID}, Parents: []string{quants}})
	risk := newGroup(groups.Draft{Name: "Risk", Owners: []string{aliceID}})
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM groups WHERE is_builtin`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	dave := signIn(t, s, "microsoft", "dave") // no role at all
	want := func(what string, rec interface {
		Result() *http.Response
	}, status int) {
		t.Helper()
		if got := rec.Result().StatusCode; got != status {
			t.Errorf("%s = %d, want %d", what, got, status)
		}
	}

	// Seeing: the groups Dave owns and the groups below them, nothing else.
	rec := call(s, http.MethodGet, base, dave)
	if got := groupNames(decode[struct{ Groups []Group }](t, rec).Groups); rec.Code != http.StatusOK || !slices.Equal(got, []string{"Quant Developers", "Rates"}) {
		t.Errorf("an owner's groups = %d %v", rec.Code, got)
	}
	for id, status := range map[string]int{quants: http.StatusOK, rates: http.StatusOK, tech: http.StatusForbidden, risk: http.StatusForbidden, everyone: http.StatusForbidden,
		"00000000-0000-4000-8000-000000000000": http.StatusForbidden} {
		want("GET "+id, call(s, http.MethodGet, base+"/"+id, dave), status)
		want("GET members of "+id, call(s, http.MethodGet, base+"/"+id+"/members", dave), status)
	}

	// Editing: the members of a group Dave owns himself.
	add := fmt.Sprintf(`{"users":[%q]}`, bobID)
	want("adding to an owned group", send(s, http.MethodPost, base+"/"+quants+"/members", add, dave), http.StatusNoContent)
	want("previewing an import", send(s, http.MethodPost, base+"/"+quants+"/members/import", `{"format":"list","text":"alice@firm.example"}`, dave), http.StatusOK)
	want("removing from an owned group", send(s, http.MethodDelete, base+"/"+quants+"/members/"+bobID, "", dave), http.StatusNoContent)
	// A group below is seen, not edited.
	want("adding to a group below", send(s, http.MethodPost, base+"/"+rates+"/members", add, dave), http.StatusForbidden)
	want("importing to a group below", send(s, http.MethodPost, base+"/"+rates+"/members/import", `{"format":"list","text":"bob@firm.example"}`, dave), http.StatusForbidden)
	want("removing from a group below", send(s, http.MethodDelete, base+"/"+rates+"/members/"+bobID, "", dave), http.StatusForbidden)
	// What the group is stays with those who manage groups.
	want("changing an owned group", send(s, http.MethodPatch, base+"/"+quants, `{"version":1,"description":"Mine"}`, dave), http.StatusForbidden)
	want("deleting an owned group", send(s, http.MethodDelete, base+"/"+quants, "", dave), http.StatusForbidden)
	want("replacing the owners", send(s, http.MethodPut, base+"/"+quants+"/owners", fmt.Sprintf(`{"version":1,"owners":[%q]}`, daveID), dave), http.StatusForbidden)
	want("linking an owned group", send(s, http.MethodPost, base+"/"+quants+"/external-links", `{"provider":"github","ref":"4242","name":""}`, dave), http.StatusForbidden)
	want("creating a group", send(s, http.MethodPost, base, fmt.Sprintf(`{"name":"New","cost_centre":"CC-700","owners":[%q]}`, daveID), dave), http.StatusForbidden)
	want("the rest of the admin area", call(s, http.MethodGet, "/api/admin/roles", dave), http.StatusForbidden)

	// Someone who owns nothing sees nothing.
	want("no groups owned", call(s, http.MethodGet, base, signIn(t, s, "microsoft", "bob")), http.StatusForbidden)

	// Owning counts in a Microsoft session only, as admin roles do.
	want("an owner signed in with Microsoft", call(s, http.MethodGet, base+"/"+risk, signIn(t, s, "microsoft", "alice")), http.StatusOK)
	hub := signIn(t, s, "github", "alice")
	// Whoever the GitHub session belongs to owns Risk as well.
	if _, err := pool.Exec(ctx, `
		INSERT INTO group_owners (group_id, user_id)
		SELECT $1, user_id FROM identities WHERE provider = 'github' AND login = 'alice-adams' ON CONFLICT DO NOTHING`, risk); err != nil {
		t.Fatal(err)
	}
	want("an owner signed in with GitHub", call(s, http.MethodGet, base+"/"+risk, hub), http.StatusForbidden)
	want("an owner signed in with GitHub, the list", call(s, http.MethodGet, base, hub), http.StatusForbidden)
	want("an owner signed in with GitHub, adding", send(s, http.MethodPost, base+"/"+risk+"/members", add, hub), http.StatusForbidden)

	// Adding still needs a sign-in from the last few minutes.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, base+"/"+quants+"/members", add, dave)
	if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("an owner with an old sign-in = %d %s", rec.Code, rec.Body)
	}
	want("an owner reading with an old sign-in", call(s, http.MethodGet, base+"/"+quants, dave), http.StatusOK)
}

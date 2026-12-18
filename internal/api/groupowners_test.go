package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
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
	want := func(what string, rec *httptest.ResponseRecorder, status int) {
		t.Helper()
		if rec.Code != status {
			t.Errorf("%s = %d, want %d", what, rec.Code, status)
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

	// /api/me tells the screens that Dave owns groups, so they offer Groups.
	ownsGroups := func(session *http.Cookie) bool {
		t.Helper()
		return decode[Me](t, call(s, http.MethodGet, "/api/me", session)).OwnsGroups
	}
	if !ownsGroups(dave) || ownsGroups(signIn(t, s, "microsoft", "bob")) {
		t.Errorf("owns groups = Dave %v, Bob %v; want true, false", ownsGroups(dave), ownsGroups(signIn(t, s, "microsoft", "bob")))
	}

	// The group's page says whether its members can be managed from it.
	manages := func(id string, session *http.Cookie) bool {
		t.Helper()
		return decode[GroupDetail](t, call(s, http.MethodGet, base+"/"+id, session)).CanManageMembers
	}
	if !manages(quants, dave) || manages(rates, dave) {
		t.Errorf("an owner manages members of = owned %v, below %v; want true, false", manages(quants, dave), manages(rates, dave))
	}
	carol := signIn(t, s, "microsoft", "carol") // admin
	if !manages(risk, carol) || manages(everyone, carol) {
		t.Errorf("an admin manages members of = Risk %v, Everyone %v; want true, false", manages(risk, carol), manages(everyone, carol))
	}
	if manages(risk, signIn(t, s, "microsoft", "erin")) { // auditor: reads groups only
		t.Error("an auditor manages members of Risk")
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
	if ownsGroups(hub) {
		t.Error("a GitHub session is told it owns groups")
	}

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

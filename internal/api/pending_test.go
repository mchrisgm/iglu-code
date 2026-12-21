package api

import (
	"fmt"
	"net/http"
	"testing"
)

// Spec §4.2: an admin sets people up by email before their first sign-in.
// Iglu looks each one up in the directory, refuses people who already use
// Iglu or are already invited, and a scoped admin invites only into the
// groups their role reaches.
func TestPeopleAreSetUpBeforeTheirFirstSignIn(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	dave := signIn(t, s, "microsoft", "dave")   // helpdesk for Analysts only, below
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	const path = "/api/admin/pending-users"

	group := func(name string) string {
		rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":%q,"owners":[%q]}`, name, carolID), carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
		}
		return decode[Group](t, rec).Id.String()
	}
	analysts, trading := group("Analysts"), group("Trading")
	scoped := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"user","principal_id":"` + daveID +
		`","scope":{"type":"groups","group_ids":["` + analysts + `"]}}`
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", scoped, carol); rec.Code != http.StatusCreated {
		t.Fatalf("POST assignment = %d %s", rec.Code, rec.Body)
	}

	// Found in the directory: the record keeps who they are there.
	sam := fmt.Sprintf(`{"email":"Sam@Firm.Example","persona":"analyst","welcome_note":"Welcome, Sam.","groups":[{"group_id":%q}]}`, analysts)
	rec := send(s, http.MethodPost, path, sam, carol)
	got := decode[PendingUser](t, rec)
	if rec.Code != http.StatusCreated || got.Email != "sam@firm.example" || got.Lookup != PendingUserLookupFound || got.DisplayName != "Sam Singh" ||
		got.Status != PendingUserStatusPending || len(got.Groups) != 1 || *got.Groups[0].GroupName != "Analysts" || got.InvitedByName != "Carol Clark" {
		t.Fatalf("invite Sam = %d %s", rec.Code, rec.Body)
	}
	// Not in the directory yet: email only, looked up again later.
	rec = send(s, http.MethodPost, path, `{"email":"tess@firm.example","active_from":"2099-01-06"}`, carol)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusCreated || got.Lookup != PendingUserLookupNotFound || got.DisplayName != "" {
		t.Fatalf("invite Tess = %d %s", rec.Code, rec.Body)
	}

	for _, c := range []struct {
		name, body, code string
		status           int
		who              string
	}{
		{"someone already signed in", `{"email":"carol@firm.example"}`, "exists", http.StatusConflict, "carol"},
		{"someone already invited", sam, "taken", http.StatusConflict, "carol"},
		{"no email", `{"email":"sam"}`, "invalid", http.StatusUnprocessableEntity, "carol"},
		{"the built-in group", `{"email":"x@firm.example","groups":[{"group_id":"` + everyoneID(t, s, carol) + `"}]}`, "invalid", http.StatusUnprocessableEntity, "carol"},
		{"a group outside the role", `{"email":"x@firm.example","groups":[{"group_id":"` + trading + `"}]}`, "forbidden", http.StatusForbidden, "dave"},
		{"no group from a scoped role", `{"email":"x@firm.example"}`, "forbidden", http.StatusForbidden, "dave"},
		{"a role from a scoped role", `{"email":"x@firm.example","groups":[{"group_id":"` + analysts + `"}],"roles":[{"role_id":"` +
			roleNamed(t, s, carol, "viewer").Id.String() + `","scope":{"type":"global"}}]}`, "forbidden", http.StatusForbidden, "dave"},
	} {
		who := map[string]*http.Cookie{"carol": carol, "dave": dave}[c.who]
		if rec := send(s, http.MethodPost, path, c.body, who); rec.Code != c.status || decode[Error](t, rec).Error != c.code {
			t.Errorf("%s = %d %s", c.name, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, path, `{"email":"x@firm.example"}`, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor invites: %d", rec.Code)
	}

	// Dave invites into Analysts and sees only invitations there or his own.
	rec = send(s, http.MethodPost, path, fmt.Sprintf(`{"email":"wes@firm.example","groups":[{"group_id":%q}]}`, analysts), dave)
	wes := decode[PendingUser](t, rec)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Dave invites Wes = %d %s", rec.Code, rec.Body)
	}
	var seen []string
	for _, p := range decode[ListPendingUsers200JSONResponse](t, call(s, http.MethodGet, path, dave)).PendingUsers {
		seen = append(seen, p.Email)
	}
	if len(seen) != 2 || seen[0] != "wes@firm.example" || seen[1] != "sam@firm.example" {
		t.Errorf("Dave sees %v", seen)
	}

	// Changing keeps the email and checks the version; revoking ends it.
	change := fmt.Sprintf(`{"email":"other@firm.example","persona":"developer","groups":[{"group_id":%q}],"version":%d}`, analysts, wes.Version)
	rec = send(s, http.MethodPatch, path+"/"+wes.Id.String(), change, dave)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusOK || got.Email != "wes@firm.example" || got.Persona != "developer" {
		t.Errorf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/"+wes.Id.String(), change, dave); rec.Code != http.StatusConflict {
		t.Errorf("a stale change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+wes.Id.String()+"/lookup", "", dave); rec.Code != http.StatusOK || decode[PendingUser](t, rec).Lookup != PendingUserLookupFound {
		t.Errorf("look up again = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path+"/"+wes.Id.String(), "", dave); rec.Code != http.StatusNoContent {
		t.Errorf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path+"/"+wes.Id.String(), "", dave); rec.Code != http.StatusConflict {
		t.Errorf("revoke twice = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, path+"/"+got.Id.String(), signIn(t, s, "microsoft", "nina")); rec.Code != http.StatusForbidden {
		t.Errorf("someone with no role reads = %d", rec.Code)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'pending_user.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "pending_user.invite,pending_user.invite,pending_user.invite,pending_user.change,pending_user.lookup,pending_user.revoke" {
		t.Errorf("audited %q", actions)
	}
}

// everyoneID is the built-in group's id.
func everyoneID(t *testing.T, s *Server, who *http.Cookie) string {
	t.Helper()
	for _, g := range decode[struct{ Groups []Group }](t, call(s, http.MethodGet, "/api/admin/groups", who)).Groups {
		if g.Builtin {
			return g.Id.String()
		}
	}
	t.Fatal("no built-in group")
	return ""
}

// An invitation that gives a role waits for a second admin, like any role
// assignment (spec §4.2, §13.1); one with only groups goes straight in.
func TestAnInvitationGivingARoleWaitsForApproval(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "lucy") // a second approver: four-eyes
	role := `{"email":"adm-sam@firm.example","roles":[{"role_id":"` + roleNamed(t, s, carol, "viewer").Id.String() + `","scope":{"type":"global"}}]}`
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users", role, "Sam joins the platform team", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	if list, _ := s.pending.List(t.Context()); len(list) != 0 {
		t.Fatalf("the proposal stored %d invitations before approval", len(list))
	}
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users", `{"email":"tess@firm.example"}`, "", carol); rec.Code != http.StatusCreated {
		t.Errorf("an invitation with no role = %d %s", rec.Code, rec.Body)
	}
}

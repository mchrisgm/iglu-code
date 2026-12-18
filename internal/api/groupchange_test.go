package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestGroupsAreMadeChangedAndDeletedByThoseWhoManageThem(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes nothing
	signIn(t, s, "microsoft", "nina")
	carolID, ninaID := userID(t, pool, "Carol Clark"), userID(t, pool, "Nina Nash")
	const groupsPath = "/api/admin/groups"

	draft := func(name, more string) string {
		return fmt.Sprintf(`{"name":%q,"owners":[%q]%s}`, name, carolID, more)
	}
	create := func(who *http.Cookie, body string) Group {
		t.Helper()
		rec := send(s, http.MethodPost, groupsPath, body, who)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST %s = %d %s", body, rec.Code, rec.Body)
		}
		return decode[Group](t, rec)
	}
	refusedWith := func(what string, method, path, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, path, body, who)
		if rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, path, rec.Code, rec.Body, status, code)
		}
	}

	// Making a group.
	if rec := send(s, http.MethodPost, groupsPath, draft("Technology", "")); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, POST = %d", rec.Code)
	}
	refusedWith("an auditor", http.MethodPost, groupsPath, draft("Technology", ""), erin, http.StatusForbidden, "forbidden")
	tech := create(carol, draft("Technology", `,"description":"Builders"`))
	if tech.Name != "Technology" || tech.Description != "Builders" || tech.CostCentre != "" || tech.Version != 1 || tech.Builtin ||
		len(tech.Owners) != 1 || tech.Owners[0].Name != "Carol Clark" || len(tech.Parents) != 0 || len(tech.Children) != 0 {
		t.Errorf("created = %+v", tech)
	}
	quants := create(carol, draft("Quant Developers", fmt.Sprintf(`,"cost_centre":"CC-700","parents":[%q]`, tech.Id)))
	if quants.CostCentre != "CC-700" || len(quants.Parents) != 1 || quants.Parents[0].Name != "Technology" {
		t.Errorf("created under a parent = %+v", quants)
	}
	refusedWith("a name in use", http.MethodPost, groupsPath, draft("technology", ""), carol, http.StatusConflict, "name_taken")
	refusedWith("no owner", http.MethodPost, groupsPath, `{"name":"Empty","owners":[]}`, carol, http.StatusUnprocessableEntity, "no_owner")
	refusedWith("no name", http.MethodPost, groupsPath, draft(" ", ""), carol, http.StatusUnprocessableEntity, "invalid")
	refusedWith("an owner nobody knows", http.MethodPost, groupsPath,
		`{"name":"Ghosts","owners":["00000000-0000-4000-8000-000000000000"]}`, carol, http.StatusUnprocessableEntity, "unknown_owner")
	refusedWith("a parent that is not there", http.MethodPost, groupsPath,
		draft("Orphans", `,"parents":["00000000-0000-4000-8000-000000000000"]`), carol, http.StatusUnprocessableEntity, "unknown_parent")

	// Changing a group: what the body leaves out stays.
	one := groupsPath + "/" + quants.Id.String()
	rec := send(s, http.MethodPatch, one, `{"version":1,"description":"Models"}`, carol)
	changed := decode[Group](t, rec)
	if rec.Code != http.StatusOK || changed.Description != "Models" || changed.Name != "Quant Developers" || changed.CostCentre != "CC-700" ||
		changed.Version != 2 || len(changed.Owners) != 1 || len(changed.Parents) != 1 {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPatch, one, fmt.Sprintf(`{"version":2,"name":"Quants","cost_centre":"","owners":[%q,%q],"parents":[]}`, carolID, ninaID), carol)
	changed = decode[Group](t, rec)
	if rec.Code != http.StatusOK || changed.Name != "Quants" || changed.CostCentre != "" || changed.Description != "Models" ||
		len(changed.Owners) != 2 || len(changed.Parents) != 0 || changed.Version != 3 {
		t.Fatalf("PATCH everything = %d %s", rec.Code, rec.Body)
	}
	refusedWith("an old version", http.MethodPatch, one, `{"version":2,"description":"Late"}`, carol, http.StatusConflict, "stale")
	refusedWith("a loop", http.MethodPatch, groupsPath+"/"+tech.Id.String(), fmt.Sprintf(`{"version":1,"parents":[%q]}`, tech.Id), carol, http.StatusUnprocessableEntity, "cycle")
	refusedWith("an auditor", http.MethodPatch, one, `{"version":3,"description":"Mine"}`, erin, http.StatusForbidden, "forbidden")
	refusedWith("no group", http.MethodPatch, groupsPath+"/00000000-0000-4000-8000-000000000000", `{"version":1}`, carol, http.StatusNotFound, "not_found")
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM groups WHERE is_builtin`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	refusedWith("a built-in group", http.MethodPatch, groupsPath+"/"+everyone, `{"version":1,"description":"All of us"}`, carol, http.StatusConflict, "builtin_group")
	refusedWith("a built-in group", http.MethodDelete, groupsPath+"/"+everyone, "", carol, http.StatusConflict, "builtin_group")

	// A role for one cost centre manages that cost centre's groups and
	// cannot move a group into or out of what it does not manage.
	made(t, s, carol, `{"name":"desk_admin","permissions":["groups.read","groups.manage"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $1, '{"type":"cost_centres","values":["CC-700"]}'::jsonb FROM roles r WHERE r.name = 'desk_admin'`, ninaID); err != nil {
		t.Fatal(err)
	}
	nina := signIn(t, s, "microsoft", "nina")
	desk := create(nina, draft("Desk", `,"cost_centre":"CC-700"`))
	deskPath := groupsPath + "/" + desk.Id.String()
	refusedWith("another cost centre", http.MethodPost, groupsPath, draft("Elsewhere", `,"cost_centre":"CC-100"`), nina, http.StatusForbidden, "forbidden")
	refusedWith("no cost centre", http.MethodPost, groupsPath, draft("Nowhere", ""), nina, http.StatusForbidden, "forbidden")
	refusedWith("under a parent outside", http.MethodPost, groupsPath,
		draft("Under", fmt.Sprintf(`,"cost_centre":"CC-700","parents":[%q]`, tech.Id)), nina, http.StatusForbidden, "forbidden")
	refusedWith("under a parent that is not there", http.MethodPost, groupsPath,
		draft("Under", `,"cost_centre":"CC-700","parents":["00000000-0000-4000-8000-000000000000"]`), nina, http.StatusForbidden, "forbidden")
	refusedWith("a group outside", http.MethodPatch, groupsPath+"/"+tech.Id.String(), `{"version":1,"description":"Mine"}`, nina, http.StatusForbidden, "forbidden")
	refusedWith("moving out", http.MethodPatch, deskPath, `{"version":1,"cost_centre":"CC-100"}`, nina, http.StatusForbidden, "forbidden")
	refusedWith("nesting under a parent outside", http.MethodPatch, deskPath, fmt.Sprintf(`{"version":1,"parents":[%q]}`, tech.Id), nina, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodPatch, deskPath, `{"version":1,"description":"Ours","cost_centre":"CC-700","parents":[]}`, nina); rec.Code != http.StatusOK {
		t.Errorf("a change inside = %d %s", rec.Code, rec.Body)
	}
	// Carol nests Desk under Technology; Nina cannot take it out again,
	// which would lift whatever Technology restricts.
	if rec := send(s, http.MethodPatch, deskPath, fmt.Sprintf(`{"version":2,"parents":[%q]}`, tech.Id), carol); rec.Code != http.StatusOK {
		t.Fatalf("nesting = %d %s", rec.Code, rec.Body)
	}
	refusedWith("taking out of a parent outside", http.MethodPatch, deskPath, `{"version":3,"parents":[]}`, nina, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodPatch, deskPath, fmt.Sprintf(`{"version":3,"description":"Still ours","parents":[%q]}`, tech.Id), nina); rec.Code != http.StatusOK {
		t.Errorf("a change that keeps the parent = %d %s", rec.Code, rec.Body)
	}

	// Deleting.
	refusedWith("a group with groups under it", http.MethodDelete, groupsPath+"/"+tech.Id.String(), "", carol, http.StatusConflict, "has_children")
	refusedWith("an auditor", http.MethodDelete, deskPath, "", erin, http.StatusForbidden, "forbidden")
	refusedWith("a group outside", http.MethodDelete, one, "", nina, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodDelete, deskPath, "", nina); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
	}
	refusedWith("a group that is gone", http.MethodDelete, deskPath, "", carol, http.StatusNotFound, "not_found")
	rec = call(s, http.MethodGet, groupsPath, erin)
	if got := groupNames(decode[struct{ Groups []Group }](t, rec).Groups); strings.Join(got, ",") != "Everyone,Quants,Technology" {
		t.Errorf("groups at the end = %v", got)
	}

	// A change needs a sign-in from the last few minutes.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	refusedWith("an old sign-in", http.MethodPost, groupsPath, draft("Late", ""), carol, http.StatusForbidden, "step_up_required")
}

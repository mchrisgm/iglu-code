package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
)

func TestMembersAreAddedImportedAndRemovedByThoseWhoManageThem(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages groups and members
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "nina")
	signIn(t, s, "microsoft", "bob")
	carolID, daveID, ninaID, bobID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz"), userID(t, pool, "Nina Nash"), userID(t, pool, "Bob Brown")
	newGroup := func(name, costCentre string) string {
		t.Helper()
		g, err := s.groups.Create(ctx, groups.Draft{Name: name, CostCentre: costCentre, Owners: []string{carolID}})
		if err != nil {
			t.Fatal(err)
		}
		return "/api/admin/groups/" + g.ID
	}
	desk, other := newGroup("Desk", "CC-700"), newGroup("Other", "CC-100")
	names := func(path string) []string {
		t.Helper()
		out := []string{}
		for _, m := range decode[struct{ Members []GroupMember }](t, call(s, http.MethodGet, path+"/members", erin)).Members {
			out = append(out, m.User.Name)
		}
		return out
	}
	refusedWith := func(what, method, path, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, path, body, who)
		if rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, path, rec.Code, rec.Body, status, code)
		}
	}
	add := fmt.Sprintf(`{"users":[%q,%q]}`, daveID, bobID)

	// Adding by hand.
	if rec := send(s, http.MethodPost, desk+"/members", add); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, POST = %d", rec.Code)
	}
	refusedWith("an auditor", http.MethodPost, desk+"/members", add, erin, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodPost, desk+"/members", add, frank); rec.Code != http.StatusNoContent {
		t.Fatalf("POST members = %d %s", rec.Code, rec.Body)
	}
	if got := names(desk); !slices.Equal(got, []string{"Bob Brown", "Dave Diaz"}) {
		t.Errorf("members = %v", got)
	}
	rec := send(s, http.MethodPost, desk+"/members", fmt.Sprintf(`{"users":[%q],"expires_at":"2099-01-01T00:00:00Z"}`, daveID), frank)
	members := decode[struct{ Members []GroupMember }](t, call(s, http.MethodGet, desk+"/members", erin)).Members
	if rec.Code != http.StatusNoContent || len(members) != 2 || members[1].ExpiresAt == nil || members[1].ExpiresAt.Year() != 2099 || deref(members[1].AddedBy) != "Frank Foster" {
		t.Errorf("a membership with an end = %d %+v", rec.Code, members)
	}
	refusedWith("nobody", http.MethodPost, desk+"/members", `{"users":[]}`, frank, http.StatusUnprocessableEntity, "invalid")
	refusedWith("someone unknown", http.MethodPost, desk+"/members", `{"users":["00000000-0000-4000-8000-000000000000"]}`, frank, http.StatusUnprocessableEntity, "unknown_member")
	refusedWith("no group", http.MethodPost, "/api/admin/groups/00000000-0000-4000-8000-000000000000/members", add, frank, http.StatusNotFound, "not_found")
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM groups WHERE is_builtin`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	refusedWith("a built-in group", http.MethodPost, "/api/admin/groups/"+everyone+"/members", add, frank, http.StatusConflict, "builtin_group")

	// Importing: a preview changes nothing, applying adds who matched.
	list := `{"format":"list","text":"NINA@firm.example, dave@firm.example nobody@firm.example"%s}`
	refusedWith("an auditor", http.MethodPost, desk+"/members/import", fmt.Sprintf(list, ""), erin, http.StatusForbidden, "forbidden")
	rec = send(s, http.MethodPost, desk+"/members/import", fmt.Sprintf(list, ""), frank)
	preview := decode[GroupImport](t, rec)
	if rec.Code != http.StatusOK || preview.Added != 0 || len(preview.Rows) != 3 ||
		preview.Rows[0].Input != "NINA@firm.example" || preview.Rows[0].Status != "ok" || preview.Rows[0].User == nil || preview.Rows[0].User.Name != "Nina Nash" || preview.Rows[0].User.Id.String() != ninaID ||
		preview.Rows[1].Status != "already_member" || preview.Rows[2].Status != "not_found" || preview.Rows[2].User != nil {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body)
	}
	if got := names(desk); len(got) != 2 {
		t.Errorf("after a preview, members = %v", got)
	}
	rec = send(s, http.MethodPost, desk+"/members/import", fmt.Sprintf(list, `,"apply":true,"expires_at":"2098-01-01T00:00:00Z"`), frank)
	if got := decode[GroupImport](t, rec); rec.Code != http.StatusOK || got.Added != 2 || len(got.Rows) != 3 {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	members = decode[struct{ Members []GroupMember }](t, call(s, http.MethodGet, desk+"/members", erin)).Members
	if len(members) != 3 || members[2].User.Name != "Nina Nash" || members[2].ExpiresAt == nil || members[2].ExpiresAt.Year() != 2098 || deref(members[2].AddedBy) != "Frank Foster" {
		t.Errorf("after the import, members = %+v", members)
	}
	rec = send(s, http.MethodPost, desk+"/members/import", `{"format":"csv","text":"upn\nbob@firm.example,Bob\n"}`, frank)
	if got := decode[GroupImport](t, rec); rec.Code != http.StatusOK || len(got.Rows) != 1 || got.Rows[0].Status != "already_member" {
		t.Errorf("csv = %d %s", rec.Code, rec.Body)
	}
	refusedWith("nothing to import", http.MethodPost, desk+"/members/import", `{"format":"list","text":" "}`, frank, http.StatusUnprocessableEntity, "invalid")
	if rec := send(s, http.MethodPost, desk+"/members/import", `{"format":"xml","text":"bob"}`, frank); rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
		t.Errorf("a format Iglu does not read = %d %s", rec.Code, rec.Body)
	}

	// Removing.
	refusedWith("an auditor", http.MethodDelete, desk+"/members/"+bobID, "", erin, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodDelete, desk+"/members/"+bobID, "", frank); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", rec.Code, rec.Body)
	}
	refusedWith("someone not added by hand", http.MethodDelete, desk+"/members/"+bobID, "", frank, http.StatusConflict, "not_direct")
	refusedWith("someone unknown", http.MethodDelete, desk+"/members/00000000-0000-4000-8000-000000000000", "", frank, http.StatusConflict, "not_direct")
	if got := names(desk); !slices.Equal(got, []string{"Dave Diaz", "Nina Nash"}) {
		t.Errorf("after removing, members = %v", got)
	}

	// A role for one cost centre manages the members of that cost centre's groups only.
	made(t, s, carol, `{"name":"desk_members","permissions":["groups.members.manage"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $1, '{"type":"cost_centres","values":["CC-700"]}'::jsonb FROM roles r WHERE r.name = 'desk_members'`, ninaID); err != nil {
		t.Fatal(err)
	}
	nina := signIn(t, s, "microsoft", "nina")
	for _, try := range []struct{ method, path, body string }{
		{http.MethodPost, "/members", add},
		{http.MethodPost, "/members/import", fmt.Sprintf(list, "")},
		{http.MethodDelete, "/members/" + daveID, ""},
	} {
		refusedWith("outside CC-700", try.method, other+try.path, try.body, nina, http.StatusForbidden, "forbidden")
		if rec := send(s, try.method, desk+try.path, try.body, nina); rec.Code >= 300 {
			t.Errorf("inside CC-700, %s %s = %d %s", try.method, try.path, rec.Code, rec.Body)
		}
	}
	// Managing members is not managing the group.
	refusedWith("members only", http.MethodDelete, desk, "", nina, http.StatusForbidden, "forbidden")
	if got := names(other); len(got) != 0 {
		t.Errorf("the other group's members = %v", got)
	}

	// A change needs a sign-in from the last few minutes; so does the preview.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	refusedWith("an old sign-in", http.MethodPost, desk+"/members", add, frank, http.StatusForbidden, "step_up_required")
	refusedWith("an old sign-in", http.MethodPost, desk+"/members/import", fmt.Sprintf(list, ""), frank, http.StatusForbidden, "step_up_required")
	refusedWith("an old sign-in", http.MethodDelete, desk+"/members/"+daveID, "", frank, http.StatusForbidden, "step_up_required")
}

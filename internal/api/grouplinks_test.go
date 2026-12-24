package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
)

func TestOwnersAndLinksAreChangedByThoseWhoManageTheGroup(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages groups
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "nina")
	carolID, ninaID := userID(t, pool, "Carol Clark"), userID(t, pool, "Nina Nash")
	above, err := s.groups.Create(ctx, groups.Draft{Name: "Technology", Owners: []string{carolID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.groups.Create(ctx, groups.Draft{Name: "Desk", Description: "Ours", CostCentre: "CC-700", Owners: []string{carolID}, Parents: []string{above.ID}})
	if err != nil {
		t.Fatal(err)
	}
	desk := "/api/admin/groups/" + g.ID
	refusedWith := func(what, method, path, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, path, body, who)
		if rec.Code != status || decode[Error](t, rec).Error != code {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, path, rec.Code, rec.Body, status, code)
		}
	}

	// Owners are replaced as a whole and nothing else changes.
	owners := fmt.Sprintf(`{"version":1,"owners":[%q,%q]}`, carolID, ninaID)
	if rec := send(s, http.MethodPut, desk+"/owners", owners); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, PUT = %d", rec.Code)
	}
	refusedWith("an auditor", http.MethodPut, desk+"/owners", owners, erin, http.StatusForbidden, "forbidden")
	rec := send(s, http.MethodPut, desk+"/owners", owners, frank)
	got := decode[Group](t, rec)
	if rec.Code != http.StatusOK || len(got.Owners) != 2 || got.Owners[1].Name != "Nina Nash" || got.Version != 2 ||
		got.Name != "Desk" || got.Description != "Ours" || got.CostCentre != "CC-700" || len(got.Parents) != 1 {
		t.Fatalf("PUT owners = %d %s", rec.Code, rec.Body)
	}
	refusedWith("an old version", http.MethodPut, desk+"/owners", owners, frank, http.StatusConflict, "stale")
	refusedWith("no owner", http.MethodPut, desk+"/owners", `{"version":2,"owners":[]}`, frank, http.StatusUnprocessableEntity, "no_owner")
	refusedWith("an owner nobody knows", http.MethodPut, desk+"/owners", `{"version":2,"owners":["00000000-0000-4000-8000-000000000000"]}`, frank, http.StatusUnprocessableEntity, "unknown_owner")
	refusedWith("no group", http.MethodPut, "/api/admin/groups/00000000-0000-4000-8000-000000000000/owners", owners, frank, http.StatusNotFound, "not_found")

	// Links to an Entra group and a GitHub team.
	const entra = "aaaaaaaa-1111-4111-8111-111111111111"
	link := fmt.Sprintf(`{"provider":"microsoft","ref":%q,"name":"Quants (Entra)"}`, strings.ToUpper(entra))
	refusedWith("an auditor", http.MethodPost, desk+"/external-links", link, erin, http.StatusForbidden, "forbidden")
	for _, body := range []string{link, `{"provider":"github","ref":"4242","name":"firm/quants"}`} {
		if rec := send(s, http.MethodPost, desk+"/external-links", body, frank); rec.Code != http.StatusNoContent {
			t.Fatalf("POST link %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	links := func() []GroupLink { return decode[GroupDetail](t, call(s, http.MethodGet, desk, erin)).Links }
	if l := links(); len(l) != 2 || l[0] != (GroupLink{Provider: "github", Ref: "4242", Name: "firm/quants"}) || l[1] != (GroupLink{Provider: "microsoft", Ref: entra, Name: "Quants (Entra)"}) {
		t.Errorf("links = %+v", l)
	}
	refusedWith("a team by its name", http.MethodPost, desk+"/external-links", `{"provider":"github","ref":"firm/quants","name":""}`, frank, http.StatusUnprocessableEntity, "invalid")
	refusedWith("an Entra group by its name", http.MethodPost, desk+"/external-links", `{"provider":"microsoft","ref":"Quants","name":""}`, frank, http.StatusUnprocessableEntity, "invalid")
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM groups WHERE is_builtin`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	refusedWith("a built-in group", http.MethodPost, "/api/admin/groups/"+everyone+"/external-links", link, frank, http.StatusConflict, "builtin_group")

	// Removing a link, the Entra id in any case.
	refusedWith("an auditor", http.MethodDelete, desk+"/external-links/github/4242", "", erin, http.StatusForbidden, "forbidden")
	for _, path := range []string{"/external-links/github/4242", "/external-links/microsoft/" + strings.ToUpper(entra)} {
		if rec := send(s, http.MethodDelete, desk+path, "", frank); rec.Code != http.StatusNoContent {
			t.Errorf("DELETE %s = %d %s", path, rec.Code, rec.Body)
		}
	}
	refusedWith("a link that is gone", http.MethodDelete, desk+"/external-links/github/4242", "", frank, http.StatusNotFound, "not_found")
	if l := links(); len(l) != 0 {
		t.Errorf("links at the end = %+v", l)
	}

	// A group of the OpenID Connect provider goes by what its tokens say: some
	// send a path, and letter case counts.
	const path = "/Firm/Desk leads"
	if rec := send(s, http.MethodPost, desk+"/external-links", `{"provider":"oidc","ref":"`+path+`","name":""}`, frank); rec.Code != http.StatusNoContent {
		t.Fatalf("POST an OIDC link = %d %s", rec.Code, rec.Body)
	}
	if l := links(); len(l) != 1 || l[0] != (GroupLink{Provider: "oidc", Ref: path}) {
		t.Errorf("links = %+v", l)
	}
	refusedWith("in another case", http.MethodDelete, desk+"/external-links/oidc/"+url.PathEscape(strings.ToLower(path)), "", frank, http.StatusNotFound, "not_found")
	if rec := send(s, http.MethodDelete, desk+"/external-links/oidc/"+url.PathEscape(path), "", frank); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE an OIDC link = %d %s", rec.Code, rec.Body)
	}
	refusedWith("no name", http.MethodPost, desk+"/external-links", `{"provider":"oidc","ref":"","name":""}`, frank, http.StatusUnprocessableEntity, "invalid")

	// Managing members is not enough for owners or links; a role for
	// another cost centre is not either.
	made(t, s, carol, `{"name":"desk_members","permissions":["groups.members.manage"]}`)
	made(t, s, carol, `{"name":"elsewhere","permissions":["groups.manage"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $1, jsonb_build_object('type', 'cost_centres', 'values', jsonb_build_array(CASE r.name WHEN 'elsewhere' THEN 'CC-100' ELSE 'CC-700' END))
		FROM roles r WHERE r.name IN ('desk_members', 'elsewhere')`, ninaID); err != nil {
		t.Fatal(err)
	}
	nina := signIn(t, s, "microsoft", "nina")
	refusedWith("members only", http.MethodPut, desk+"/owners", `{"version":2,"owners":["`+ninaID+`"]}`, nina, http.StatusForbidden, "forbidden")
	refusedWith("members only", http.MethodPost, desk+"/external-links", link, nina, http.StatusForbidden, "forbidden")
	refusedWith("members only", http.MethodDelete, desk+"/external-links/github/4242", "", nina, http.StatusForbidden, "forbidden")

	// A change needs a sign-in from the last few minutes.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	refusedWith("an old sign-in", http.MethodPut, desk+"/owners", owners, frank, http.StatusForbidden, "step_up_required")
	refusedWith("an old sign-in", http.MethodPost, desk+"/external-links", link, frank, http.StatusForbidden, "step_up_required")
	refusedWith("an old sign-in", http.MethodDelete, desk+"/external-links/github/4242", "", frank, http.StatusForbidden, "step_up_required")
}

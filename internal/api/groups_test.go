package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
)

func groupNames(list []Group) []string {
	out := []string{}
	for _, g := range list {
		out = append(out, g.Name)
	}
	return out
}

func TestGroupsAreReadByThoseWhoMayReadThem(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads groups everywhere
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "nina")
	signIn(t, s, "microsoft", "bob")
	owner := []string{userID(t, pool, "Carol Clark")}
	create := func(d groups.Draft) groups.Group {
		t.Helper()
		d.Owners = owner
		g, err := s.groups.Create(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	tech := create(groups.Draft{Name: "Technology", Description: "Builders"})
	quants := create(groups.Draft{Name: "Quant Developers", CostCentre: "CC-700", Parents: []string{tech.ID}})
	if err := s.groups.AddMembers(ctx, quants.ID, owner[0], []string{userID(t, pool, "Dave Diaz")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.groups.AddLink(ctx, quants.ID, groups.Link{Provider: "github", Ref: "4242", Name: "firm/quants"}); err != nil {
		t.Fatal(err)
	}

	// Dave is also in the linked GitHub team.
	if _, err := pool.Exec(ctx, `
		WITH account AS (
			INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', 'gh-dave', $1, 'dave') RETURNING provider, subject)
		INSERT INTO external_groups (provider, subject, group_id, name) SELECT provider, subject, '4242', '' FROM account`,
		userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}

	// Reading groups in one cost centre reaches the groups of that cost centre only.
	made(t, s, carol, `{"name":"desk_groups","permissions":["groups.read"]}`)
	made(t, s, carol, `{"name":"role_reader","permissions":["roles.read"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', u.id::text,
			CASE u.display_name
				WHEN 'Nina Nash' THEN '{"type":"cost_centres","values":["CC-700"]}'::jsonb
				WHEN 'Bob Brown' THEN jsonb_build_object('type', 'groups', 'group_ids', jsonb_build_array($1::text))
				ELSE '{"type":"global"}'::jsonb END
		FROM roles r JOIN users u ON (r.name, u.display_name) IN (('role_reader', 'Dave Diaz'), ('desk_groups', 'Nina Nash'), ('desk_groups', 'Bob Brown'))`, tech.ID); err != nil {
		t.Fatal(err)
	}
	dave, nina, bob := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "nina"), signIn(t, s, "microsoft", "bob")

	paths := []string{"/api/admin/groups", "/api/admin/groups/" + tech.ID, "/api/admin/groups/" + tech.ID + "/members"}
	for _, path := range paths {
		if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
			t.Errorf("signed out, GET %s = %d", path, rec.Code)
		}
		if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
			t.Errorf("reading roles only, GET %s = %d", path, rec.Code)
		}
	}

	rec := call(s, http.MethodGet, "/api/admin/groups", erin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	list := decode[struct{ Groups []Group }](t, rec).Groups
	if got := groupNames(list); !slices.Equal(got, []string{"Everyone", "Quant Developers", "Technology"}) {
		t.Fatalf("groups = %v", got)
	}
	if e := list[0]; !e.Builtin || len(e.Owners) != 0 || e.Description == "" {
		t.Errorf("Everyone = %+v", e)
	}
	q := list[1]
	if q.Id.String() != quants.ID || q.Builtin || q.CostCentre != "CC-700" || q.Version != 1 ||
		len(q.Owners) != 1 || q.Owners[0].Name != "Carol Clark" || q.Owners[0].Id.String() != owner[0] ||
		len(q.Parents) != 1 || q.Parents[0].Name != "Technology" || q.Parents[0].Id.String() != tech.ID || len(q.Children) != 0 {
		t.Errorf("Quant Developers = %+v", q)
	}
	if tg := list[2]; tg.Description != "Builders" || len(tg.Children) != 1 || tg.Children[0].Name != "Quant Developers" || tg.CostCentre != "" {
		t.Errorf("Technology = %+v", tg)
	}
	if strings.Contains(rec.Body.String(), "null") {
		t.Errorf("a list is null: %s", rec.Body)
	}

	// One group comes with its links.
	rec = call(s, http.MethodGet, "/api/admin/groups/"+quants.ID, erin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET one = %d %s", rec.Code, rec.Body)
	}
	one := decode[GroupDetail](t, rec)
	if one.Name != "Quant Developers" || len(one.Parents) != 1 || len(one.Links) != 1 ||
		one.Links[0] != (GroupLink{Provider: "github", Ref: "4242", Name: "firm/quants"}) {
		t.Errorf("one group = %+v", one)
	}
	if got := decode[GroupDetail](t, call(s, http.MethodGet, "/api/admin/groups/"+tech.ID, erin)); got.Links == nil || len(got.Links) != 0 {
		t.Errorf("links of a group without any = %v", got.Links)
	}

	// Members say how each one belongs.
	rec = call(s, http.MethodGet, "/api/admin/groups/"+quants.ID+"/members", erin)
	members := decode[struct{ Members []GroupMember }](t, rec).Members
	if rec.Code != http.StatusOK || len(members) != 1 {
		t.Fatalf("members = %d %s", rec.Code, rec.Body)
	}
	if m := members[0]; m.User.Name != "Dave Diaz" || !m.Direct || deref(m.AddedBy) != "Carol Clark" || m.ExpiresAt != nil ||
		!slices.Equal(m.Via, []GroupLink{{Provider: "github", Ref: "4242", Name: "firm/quants"}}) || len(m.Inherited) != 0 {
		t.Errorf("member = %+v", m)
	}
	rec = call(s, http.MethodGet, "/api/admin/groups/"+tech.ID+"/members", erin)
	members = decode[struct{ Members []GroupMember }](t, rec).Members
	if len(members) != 1 || members[0].Direct || members[0].AddedBy != nil || len(members[0].Inherited) != 1 || members[0].Inherited[0].Name != "Quant Developers" {
		t.Errorf("members of the parent = %s", rec.Body)
	}

	// The members as CSV (spec §13.4).
	rec = call(s, http.MethodGet, "/api/admin/groups/"+quants.ID+"/members?format=csv", erin)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.HasPrefix(rec.Body.String(), "name,upn,membership,expires_at\nDave Diaz,dave@") || !strings.Contains(rec.Body.String(), ",direct,\n") {
		t.Errorf("members CSV = %d %v %q", rec.Code, rec.Header(), rec.Body)
	}

	// A role for one cost centre: its groups are listed and open, the others are not.
	rec = call(s, http.MethodGet, "/api/admin/groups", nina)
	if got := groupNames(decode[struct{ Groups []Group }](t, rec).Groups); rec.Code != http.StatusOK || !slices.Equal(got, []string{"Quant Developers"}) {
		t.Errorf("for CC-700, groups = %d %v", rec.Code, got)
	}
	for path, want := range map[string]int{
		"/api/admin/groups/" + quants.ID:              http.StatusOK,
		"/api/admin/groups/" + quants.ID + "/members": http.StatusOK,
		"/api/admin/groups/" + tech.ID:                http.StatusForbidden,
		"/api/admin/groups/" + tech.ID + "/members":   http.StatusForbidden,
		"/api/admin/groups/" + list[0].Id.String():    http.StatusForbidden,
	} {
		if rec := call(s, http.MethodGet, path, nina); rec.Code != want {
			t.Errorf("for CC-700, GET %s = %d, want %d", path, rec.Code, want)
		}
	}

	// A role for one group opens that group and no other.
	for path, want := range map[string]int{
		"/api/admin/groups/" + tech.ID:              http.StatusOK,
		"/api/admin/groups/" + tech.ID + "/members": http.StatusOK,
		"/api/admin/groups/" + list[0].Id.String():  http.StatusForbidden,
	} {
		if rec := call(s, http.MethodGet, path, bob); rec.Code != want {
			t.Errorf("for one group, GET %s = %d, want %d", path, rec.Code, want)
		}
	}

	// A group that does not exist.
	const nobody = "/api/admin/groups/00000000-0000-4000-8000-000000000000"
	for _, path := range []string{nobody, nobody + "/members"} {
		rec := call(s, http.MethodGet, path, erin)
		if rec.Code != http.StatusNotFound || decode[Error](t, rec).Error != "not_found" {
			t.Errorf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		// Someone whose role covers only a part learns nothing about it.
		if rec := call(s, http.MethodGet, path, nina); rec.Code != http.StatusForbidden {
			t.Errorf("for CC-700, GET %s = %d", path, rec.Code)
		}
	}
	if rec := call(s, http.MethodGet, "/api/admin/groups/quants", erin); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
		t.Errorf("an id that is none = %d", rec.Code)
	}
}

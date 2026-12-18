package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

func TestPoliciesAreReadAndChangedByThoseWhoMay(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes nothing
	dave := signIn(t, s, "microsoft", "dave")   // no role
	signIn(t, s, "microsoft", "nina")
	carolID, ninaID := userID(t, pool, "Carol Clark"), userID(t, pool, "Nina Nash")
	const policiesPath = "/api/admin/policies"

	refusedWith := func(what, method, path, body string, who *http.Cookie, status int, code string) Error {
		t.Helper()
		rec := send(s, method, path, body, who)
		e := decode[Error](t, rec)
		if rec.Code != status || e.Error != code {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, path, rec.Code, rec.Body, status, code)
		}
		return e
	}
	ok := func(method, path, body string, who *http.Cookie, status int) []byte {
		t.Helper()
		rec := send(s, method, path, body, who)
		if rec.Code != status {
			t.Fatalf("%s %s %s = %d %s, want %d", method, path, body, rec.Code, rec.Body, status)
		}
		return rec.Body.Bytes()
	}

	// Reading: the built-in no-access policy is there from the start.
	if rec := send(s, http.MethodGet, policiesPath, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	refusedWith("no role", http.MethodGet, policiesPath, "", dave, http.StatusForbidden, "forbidden")
	rec := send(s, http.MethodGet, policiesPath, "", erin)
	list := decode[ListPolicies200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(list.Policies) != 1 || list.Policies[0].Name != "no-access" || !list.Policies[0].Builtin ||
		list.Policies[0].Attached != 1 || list.Policies[0].Kind != PolicyKindGrant || len(list.Policies[0].Fields) != 0 {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	noAccess := policiesPath + "/" + list.Policies[0].Id.String()

	// Creating needs policies.propose.
	draft := `{"name":"Developers","description":"Bigger igloos","kind":"grant","fields":{"igloos.cores":8}}`
	refusedWith("an auditor", http.MethodPost, policiesPath, draft, erin, http.StatusForbidden, "forbidden")
	rec = send(s, http.MethodPost, policiesPath, draft, frank)
	devs := decode[Policy](t, rec)
	if rec.Code != http.StatusCreated || devs.Name != "Developers" || devs.Description != "Bigger igloos" || devs.Kind != PolicyKindGrant ||
		devs.Version != 1 || devs.Builtin || devs.Attached != 0 || fmt.Sprint(devs.Fields) != "map[igloos.cores:8]" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	one := policiesPath + "/" + devs.Id.String()
	if e := refusedWith("a name in use", http.MethodPost, policiesPath, `{"name":"developers","kind":"restrict"}`, frank, http.StatusConflict, "name_taken"); e.Details == nil || (*e.Details)["field"] != "name" {
		t.Errorf("a name in use names the field: %+v", e.Details)
	}
	refusedWith("no name", http.MethodPost, policiesPath, `{"name":" ","kind":"grant"}`, frank, http.StatusUnprocessableEntity, "invalid")
	e := refusedWith("a field nobody knows", http.MethodPost, policiesPath, `{"name":"X","kind":"grant","fields":{"igloos.nope":1}}`, frank,
		http.StatusUnprocessableEntity, "invalid_field")
	if e.Details == nil || (*e.Details)["field"] != "igloos.nope" {
		t.Errorf("invalid field details = %+v", e.Details)
	}
	refusedWith("a bad value", http.MethodPost, policiesPath, `{"name":"X","kind":"grant","fields":{"igloos.cores":-1}}`, frank,
		http.StatusUnprocessableEntity, "invalid_field")
	e = refusedWith("a suggestion in a restrict policy", http.MethodPost, policiesPath,
		`{"name":"X","kind":"restrict","fields":{"workspace.default_app":"vscode"}}`, frank, http.StatusUnprocessableEntity, "wrong_kind")
	if e.Details == nil || (*e.Details)["field"] != "workspace.default_app" {
		t.Errorf("wrong kind details = %+v", e.Details)
	}

	// Reading one.
	if got := decode[Policy](t, send(s, http.MethodGet, one, "", erin)); got.Name != "Developers" {
		t.Errorf("GET one = %+v", got)
	}
	refusedWith("no policy", http.MethodGet, policiesPath+"/00000000-0000-4000-8000-000000000000", "", erin, http.StatusNotFound, "not_found")

	// Changing replaces the whole policy.
	rec = send(s, http.MethodPut, one, `{"version":1,"name":"Developers","kind":"grant","fields":{"igloos.cores":16}}`, frank)
	changed := decode[Policy](t, rec)
	if rec.Code != http.StatusOK || changed.Version != 2 || changed.Description != "" || fmt.Sprint(changed.Fields) != "map[igloos.cores:16]" {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	refusedWith("an old version", http.MethodPut, one, `{"version":1,"name":"Developers","kind":"grant"}`, frank, http.StatusConflict, "stale")
	refusedWith("an auditor", http.MethodPut, one, `{"version":2,"name":"Mine","kind":"grant"}`, erin, http.StatusForbidden, "forbidden")
	refusedWith("built-in", http.MethodPut, noAccess, `{"version":1,"name":"no-access","kind":"grant"}`, frank, http.StatusConflict, "builtin_policy")
	refusedWith("built-in", http.MethodDelete, noAccess, "", frank, http.StatusConflict, "builtin_policy")
	refusedWith("no policy", http.MethodPut, policiesPath+"/00000000-0000-4000-8000-000000000000", `{"version":1,"name":"X","kind":"grant"}`, frank,
		http.StatusNotFound, "not_found")

	// Attaching to a group, and what that does to deleting.
	rec = send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Technology","owners":[%q]}`, carolID), carol)
	tech := decode[Group](t, rec)
	techPolicies := "/api/admin/groups/" + tech.Id.String() + "/policies"
	attach := fmt.Sprintf(`{"policy":%q}`, devs.Id)
	refusedWith("an auditor", http.MethodPost, techPolicies, attach, erin, http.StatusForbidden, "forbidden")
	ok(http.MethodPost, techPolicies, attach, frank, http.StatusNoContent)
	ok(http.MethodPost, techPolicies, attach, frank, http.StatusNoContent) // again: nothing changes
	refusedWith("no policy", http.MethodPost, techPolicies, `{"policy":"00000000-0000-4000-8000-000000000000"}`, frank, http.StatusNotFound, "not_found")
	refusedWith("no group", http.MethodPost, "/api/admin/groups/00000000-0000-4000-8000-000000000000/policies", attach, frank,
		http.StatusNotFound, "not_found")
	rec = send(s, http.MethodGet, techPolicies, "", erin)
	onTech := decode[ListGroupPolicies200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(onTech.Policies) != 1 || onTech.Policies[0].Name != "Developers" || onTech.Policies[0].Attached != 1 {
		t.Fatalf("GET group policies = %d %s", rec.Code, rec.Body)
	}
	refusedWith("attached", http.MethodDelete, one, "", frank, http.StatusConflict, "attached")
	refusedWith("an auditor", http.MethodDelete, techPolicies+"/"+devs.Id.String(), "", erin, http.StatusForbidden, "forbidden")
	ok(http.MethodDelete, techPolicies+"/"+devs.Id.String(), "", frank, http.StatusNoContent)
	refusedWith("not attached", http.MethodDelete, techPolicies+"/"+devs.Id.String(), "", frank, http.StatusNotFound, "not_attached")
	refusedWith("an auditor", http.MethodDelete, one, "", erin, http.StatusForbidden, "forbidden")
	ok(http.MethodDelete, one, "", frank, http.StatusNoContent)
	refusedWith("deleted", http.MethodGet, one, "", erin, http.StatusNotFound, "not_found")

	// A role for one cost centre reads every policy and attaches them to
	// that cost centre's groups, but cannot write a policy, which could be
	// attached anywhere.
	made(t, s, carol, `{"name":"desk_policies","permissions":["policies.read","policies.propose"]}`)
	if _, err := pool.Exec(ctx, `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', $1, '{"type":"cost_centres","values":["CC-700"]}'::jsonb FROM roles r WHERE r.name = 'desk_policies'`, ninaID); err != nil {
		t.Fatal(err)
	}
	nina := signIn(t, s, "microsoft", "nina")
	if rec := send(s, http.MethodGet, policiesPath, "", nina); rec.Code != http.StatusOK {
		t.Errorf("scoped GET = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodGet, noAccess, "", nina); rec.Code != http.StatusOK {
		t.Errorf("scoped GET one = %d %s", rec.Code, rec.Body)
	}
	refusedWith("scoped create", http.MethodPost, policiesPath, `{"name":"Desk","kind":"grant"}`, nina, http.StatusForbidden, "forbidden")
	desk := decode[Group](t, send(s, http.MethodPost, "/api/admin/groups",
		fmt.Sprintf(`{"name":"Desk","cost_centre":"CC-700","owners":[%q]}`, carolID), carol))
	deskPolicies := "/api/admin/groups/" + desk.Id.String() + "/policies"
	attachNoAccess := fmt.Sprintf(`{"policy":%q}`, list.Policies[0].Id)
	ok(http.MethodPost, deskPolicies, attachNoAccess, nina, http.StatusNoContent)
	refusedWith("a group outside", http.MethodPost, techPolicies, attachNoAccess, nina, http.StatusForbidden, "forbidden")
	refusedWith("a group outside", http.MethodGet, techPolicies, "", nina, http.StatusForbidden, "forbidden")
	ok(http.MethodDelete, deskPolicies+"/"+list.Policies[0].Id.String(), "", nina, http.StatusNoContent)
}

func TestThePolicyEditorReadsThePolicyFields(t *testing.T) {
	s, _ := authServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/admin/policies/fields"
	if rec := send(s, http.MethodGet, path, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("no role = %d, want 403", rec.Code)
	}
	rec := send(s, http.MethodGet, path, "", frank)
	got := decode[SettingsRegistry](t, rec)
	if rec.Code != http.StatusOK || len(got.Categories) == 0 || len(got.Settings) == 0 {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	keys := map[string]bool{}
	for _, d := range got.Settings {
		keys[d.Key] = true
		if !slices.Contains(d.Scopes, SettingDefinitionScopesPolicy) {
			t.Errorf("%s has no policy scope", d.Key)
		}
	}
	if !keys["igloos.cores"] || !keys["defaults.dialog"] || keys["system.auto_migrate"] {
		t.Errorf("fields = %v, want policy fields only", keys)
	}
}

func TestPerGroupValuesAreReadAndAddedOnASetting(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin")   // auditor: policies.read
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	dave := signIn(t, s, "microsoft", "dave")
	var group string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	const usage = "/api/admin/settings/igloos.max_running_igloos/usage"
	const add = "/api/admin/settings/igloos.max_running_igloos/group-values"
	if rec := send(s, http.MethodGet, usage, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("usage without a role = %d, want 403", rec.Code)
	}
	if rec := send(s, http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":3}`, group), erin); rec.Code != http.StatusForbidden {
		t.Errorf("adding with policies.read only = %d, want 403", rec.Code)
	}
	rec := send(s, http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":3}`, group), frank)
	made := decode[Policy](t, rec)
	if rec.Code != http.StatusOK || made.Name != "Quants · Running igloos per person" || made.Fields["igloos.max_running_igloos"] != 3.0 {
		t.Fatalf("add = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":5,"policy":%q,"version":1}`, group, made.Id), frank)
	if got := decode[Policy](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Fields["igloos.max_running_igloos"] != 5.0 {
		t.Errorf("edit = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodGet, usage, "", erin)
	got := decode[struct{ Values []SettingGroupValue }](t, rec)
	if rec.Code != http.StatusOK || len(got.Values) != 1 || got.Values[0].Group != "Quants" || got.Values[0].Value != 5.0 ||
		got.Values[0].Users != 0 || got.Values[0].Policy != made.Name {
		t.Errorf("usage = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"unknown setting", http.MethodGet, "/api/admin/settings/igloos.nope/usage", "", http.StatusNotFound, "unknown_setting"},
		{"name taken", http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":3}`, group), http.StatusConflict, "name_taken"},
		{"bad value", http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":"x","policy":%q,"version":2}`, group, made.Id), http.StatusUnprocessableEntity, "invalid_field"},
		{"no group", http.MethodPost, add, `{"group":"00000000-0000-4000-8000-000000000000","value":3}`, http.StatusNotFound, "not_found"},
		{"stale", http.MethodPost, add, fmt.Sprintf(`{"group":%q,"value":6,"policy":%q,"version":1}`, group, made.Id), http.StatusConflict, "stale"},
	} {
		rec := send(s, c.method, c.path, c.body, frank)
		if e := decode[Error](t, rec); rec.Code != c.status || e.Error != c.code {
			t.Errorf("%s = %d %s, want %d %s", c.name, rec.Code, rec.Body, c.status, c.code)
		}
	}
}

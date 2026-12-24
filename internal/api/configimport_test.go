package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/status"
)

func upload(s *Server, target string, body []byte, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/zip")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestAnAdminValidatesABundleBeforeImporting(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin: config.import
	erin := signIn(t, s, "microsoft", "erin")   // auditor: config.export only
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"settings":["all"],"kinds":["policies","groups","roles"]}`, erin).Body.Bytes()
	const path = "/api/admin/import/validate"

	if rec := upload(s, path, bundle, erin); rec.Code != http.StatusForbidden {
		t.Fatalf("someone without config.import = %d", rec.Code)
	}
	rec := upload(s, path, bundle, carol)
	var v ImportValidation
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
		t.Fatalf("validate = %d %s", rec.Code, rec.Body)
	}
	if v.Id == nil || v.Signature.Status != "trusted" || len(v.Problems) != 0 || len(v.Objects) == 0 || v.Manifest.Counts == nil {
		t.Fatalf("validation = %s", rec.Body)
	}
	for _, o := range v.Objects {
		if o.Action != "unchanged" {
			t.Errorf("%s: %s", o.Path, o.Action)
		}
	}
	if rec := upload(s, path, []byte("not a bundle"), carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "not a zip") {
		t.Fatalf("not a bundle = %d %s", rec.Code, rec.Body)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'config.import_validate'`).Scan(&audited); err != nil || audited != 2 {
		t.Fatalf("audited %d, %v", audited, err)
	}
	if rec := upload(s, path, bytes.Repeat([]byte{0}, maxBundleBytes+1), carol); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a bundle over the limit = %d", rec.Code)
	}
}

func TestAnImportIsOneChangeRequestThatPutsTheBundleBack(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	lucy := signIn(t, s, "microsoft", "lucy") // a second approver: four-eyes
	ctx := t.Context()
	var carolID string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE display_name = 'Carol Clark'`).Scan(&carolID); err != nil {
		t.Fatal(err)
	}
	trading, err := s.policies.Create(ctx, policies.Draft{Name: "Trading", Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`3`)}})
	if err != nil {
		t.Fatal(err)
	}
	desk, err := s.groups.Create(ctx, groups.Draft{Name: "Desk", Owners: []string{carolID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.policies.Attach(ctx, desk.ID, trading.ID); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["policies","groups"]}`, carol).Body.Bytes()

	// Since the export: the group went, the policy changed.
	if err := s.groups.Delete(ctx, desk.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.policies.Change(ctx, trading.ID, trading.Version, policies.Draft{Name: "Trading", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`9`)}}); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if got["groups/desk"] != "create" || got["policies/trading"] != "update" {
		t.Fatalf("diff = %v", got)
	}

	body := `{"import_id":"` + v.Id.String() + `","strategy":"overwrite"}`
	// An import is always four-eyes: an admin cannot push it through alone.
	if rec := propose(s, http.MethodPost, "/api/admin/import", body, "", carol); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"emergency":false`) {
		t.Errorf("without a reason = %d %s", rec.Code, rec.Body)
	}
	if rec := emergency(s, http.MethodPost, "/api/admin/import", body, "Outage", carol); rec.Code != http.StatusForbidden {
		t.Fatalf("an emergency import = %d %s", rec.Code, rec.Body)
	}
	rec := propose(s, http.MethodPost, "/api/admin/import", body, "Restore the desk", carol)
	cr := decode[proposed](t, rec).ChangeRequest
	if rec.Code != http.StatusAccepted || cr.Kind != "config_import" {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM config_imports WHERE id = $1 AND change_request_id = $2`, v.Id, cr.Id).Scan(&status); err != nil || status != "proposed" {
		t.Fatalf("status = %q, %v", status, err)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/import", body, "Again", carol); rec.Code != http.StatusConflict {
		t.Fatalf("proposing it twice = %d %s", rec.Code, rec.Body)
	}
	// Turned down, it waits for nobody and can be proposed again.
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/reject", `{"comment":"Not today"}`, lucy); rec.Code != http.StatusOK {
		t.Fatalf("reject = %d %s", rec.Code, rec.Body)
	}
	rec = propose(s, http.MethodPost, "/api/admin/import", body, "Restore the desk", carol)
	if cr = decode[proposed](t, rec).ChangeRequest; rec.Code != http.StatusAccepted {
		t.Fatalf("proposing it after a rejection = %d %s", rec.Code, rec.Body)
	}
	if gs, _ := s.groups.List(ctx); slices.ContainsFunc(gs, func(g groups.Group) bool { return g.Name == "Desk" }) {
		t.Fatal("the group came back before approval")
	}
	// The approver sees each object by name, with the values that change.
	seen := decode[ChangeRequest](t, send(s, http.MethodGet, "/api/admin/change-requests/"+cr.Id.String(), "", lucy))
	after, _ := json.Marshal(seen.After)
	for _, want := range []string{
		`{"action":"update","changes":[{"field":"fields.igloos.max_igloos","from":9,"to":3}],"name":"Trading","path":"policies/trading"}`,
		`"name":"Desk","path":"groups/desk"`, `{"field":"policies","to":["trading"]}`,
	} {
		if !strings.Contains(string(after), want) {
			t.Errorf("what the approver sees lacks %s:\n%s", want, after)
		}
	}

	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	gs, err := s.groups.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(gs, func(g groups.Group) bool { return g.Name == "Desk" })
	if i < 0 {
		t.Fatal("the group did not come back")
	}
	if attached, err := s.policies.OfGroup(ctx, gs[i].ID); err != nil || len(attached) != 1 || attached[0].ID != trading.ID {
		t.Fatalf("its policies = %+v, %v", attached, err)
	}
	if p, err := s.policies.Get(ctx, trading.ID); err != nil || string(p.Fields["igloos.max_igloos"]) != "3" {
		t.Fatalf("the policy = %+v, %v", p.Fields, err)
	}
	if err := pool.QueryRow(ctx, `SELECT status FROM config_imports WHERE id = $1`, v.Id).Scan(&status); err != nil || status != "applied" {
		t.Fatalf("status after approval = %q, %v", status, err)
	}
	var versions int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM object_versions WHERE object_type = 'policy' AND object_id = $1`, trading.ID).Scan(&versions); err != nil || versions == 0 {
		t.Fatalf("policy versions = %d, %v", versions, err)
	}
	// Each version the import kept points at its change request (spec §13.2).
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM object_versions WHERE change_request_id IS DISTINCT FROM $1`, cr.Id).Scan(&versions); err != nil || versions != 0 {
		t.Fatalf("versions without the import's change request = %d, %v", versions, err)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/import", body, "Once more", carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "applied" {
		t.Fatalf("an applied import again = %d %s", rec.Code, rec.Body)
	}

	// Keeping both imports the bundle's policy beside Iglu's under a new
	// name; Iglu's keeps its own value.
	now, err := s.policies.Get(ctx, trading.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.policies.Change(ctx, trading.ID, now.Version, policies.Draft{Name: "Trading", Kind: policies.Grant,
		Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`5`)}}); err != nil {
		t.Fatal(err)
	}
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec = propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"keep_both"}`, "Side by side", carol)
	cr = decode[proposed](t, rec).ChangeRequest
	if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusOK {
		t.Fatalf("approve keep both = %d %s", rec.Code, rec.Body)
	}
	if names := policyNames(t, s, carol); !slices.Contains(names, "Trading") || !slices.Contains(names, "Trading (imported)") {
		t.Fatalf("policies = %q", names)
	}
	if p, err := s.policies.Get(ctx, trading.ID); err != nil || string(p.Fields["igloos.max_igloos"]) != "5" {
		t.Fatalf("Iglu's own policy = %+v, %v", p.Fields, err)
	}
}

func TestAChangeRequestNeverShowsAnImportsFilledInValues(t *testing.T) {
	got := string(maskSensitive([]byte(`{"import_id":"x","strategy":"overwrite","values":{"alerts.webhook_url":"https://hooks.example/token"}}`)))
	if want := `{"import_id":"x","strategy":"overwrite","values":{"alerts.webhook_url":"masked"}}`; got != want {
		t.Errorf("body = %s, want %s", got, want)
	}
}

func TestAnImportThatWouldDoSomethingElseByNowIsStale(t *testing.T) {
	s, _ := changeServer(t)
	carol, lucy := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "lucy")
	ctx := t.Context()
	limit := func(n string) policies.Draft {
		return policies.Draft{Name: "Trading", Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(n)}}
	}
	trading, err := s.policies.Create(ctx, limit("3"))
	if err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["policies"]}`, carol).Body.Bytes()
	change := func(n string) {
		t.Helper()
		if trading, err = s.policies.Change(ctx, trading.ID, trading.Version, limit(n)); err != nil {
			t.Fatal(err)
		}
	}
	change("9")
	for name, meanwhile := range map[string]func(){
		"a value it changes moved": func() { change("7") },
		"one more object to delete": func() {
			if _, err := s.policies.Create(ctx, policies.Draft{Name: "Made since", Kind: policies.Grant}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
		cr := decode[proposed](t, propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, "Put it back", carol)).ChangeRequest
		meanwhile()
		if rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, lucy); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
			t.Errorf("%s: approve = %d %s, want 409 stale", name, rec.Code, rec.Body)
		}
		if p, err := s.policies.Get(ctx, trading.ID); err != nil || string(p.Fields["igloos.max_igloos"]) == "3" {
			t.Errorf("%s: the import applied all the same: %s, %v", name, p.Fields, err)
		}
	}
}

// "C#" and "C++" both give the slug "c".
func TestAnImportTellsApartNamesThatShareASlug(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	signIn(t, s, "microsoft", "pete")
	ctx := t.Context()
	ids := map[string]string{}
	policy := func(name, value string) {
		t.Helper()
		p, err := s.policies.Create(ctx, policies.Draft{Name: name, Kind: policies.Grant, Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(value)}})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = p.ID
	}
	policy("Desk (EU)", "2")
	policy("Desk EU", "50")
	for name, policy := range map[string]string{"C#": "Desk (EU)", "C++": "Desk EU"} {
		g, err := s.groups.Create(ctx, groups.Draft{Name: name, Owners: []string{userID(t, pool, "Carol Clark")}})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.policies.Attach(ctx, g.ID, ids[policy]); err != nil {
			t.Fatal(err)
		}
		ids[name] = g.ID
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, ids["C++"], userID(t, pool, "Pete Park")); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["policies","groups"]}`, carol).Body.Bytes()
	restore := func(want map[string]ImportValidationObjectsAction) {
		t.Helper()
		v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
		for _, o := range v.Objects {
			if w, ok := want[o.Name]; ok && o.Action != w {
				t.Errorf("%s %q = %s, want %s", o.Path, o.Name, o.Action, w)
			}
		}
		if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, carol); rec.Code != http.StatusOK {
			t.Fatalf("import = %d %s", rec.Code, rec.Body)
		}
	}
	grants := func() map[string]string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT g.name, p.name || ', ' || (SELECT count(*) FROM group_members m WHERE m.group_id = g.id) || ' members'
			FROM groups g JOIN group_policies gp ON gp.group_id = g.id JOIN policies p ON p.id = gp.policy_id WHERE g.name LIKE 'C%'`)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		var name, what string
		if _, err := pgx.ForEachRow(rows, []any{&name, &what}, func() error { got[name] = what; return nil }); err != nil {
			t.Fatal(err)
		}
		return got
	}

	// The first of each two went; the other one now has the slug it had.
	if err := s.groups.Delete(ctx, ids["C#"]); err != nil {
		t.Fatal(err)
	}
	if err := s.policies.Delete(ctx, ids["Desk (EU)"]); err != nil {
		t.Fatal(err)
	}
	restore(map[string]ImportValidationObjectsAction{"C#": "create", "Desk (EU)": "create", "C++": "unchanged", "Desk EU": "unchanged"})
	if got, want := grants(), map[string]string{"C#": "Desk (EU), 0 members", "C++": "Desk EU, 1 members"}; !maps.Equal(got, want) {
		t.Errorf("with one of each left: %v, want %v", got, want)
	}

	// None of the four is left.
	if _, err := pool.Exec(ctx, `DELETE FROM groups WHERE name LIKE 'C%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM policies WHERE name LIKE 'Desk%'`); err != nil {
		t.Fatal(err)
	}
	restore(map[string]ImportValidationObjectsAction{"C#": "create", "Desk (EU)": "create", "C++": "create", "Desk EU": "create"})
	if got, want := grants(), map[string]string{"C#": "Desk (EU), 0 members", "C++": "Desk EU, 0 members"}; !maps.Equal(got, want) {
		t.Errorf("with none left: %v, want %v", got, want)
	}
}

func TestAnImportMapsPeopleAndMirrorsTheBundle(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	signIn(t, s, "microsoft", "nina")
	signIn(t, s, "microsoft", "pete")
	ctx := t.Context()
	idOf := func(name string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE display_name = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	viewer := roleNamed(t, s, carol, "viewer")
	rec := send(s, http.MethodPost, "/api/admin/roles", `{"name":"desk_lead","permissions":["groups.read"],"parents":["`+viewer.Id.String()+`"]}`, carol)
	role := decode[Role](t, rec)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("role = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+role.Id.String()+`","principal_type":"user","principal_id":"`+idOf("Nina Nash")+`","scope":{"type":"global"}}`, carol); rec.Code/100 != 2 {
		t.Fatalf("assignment = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+role.Id.String()+`","principal_type":"oidc_group","principal_id":"desk-leads","scope":{"type":"global"}}`, carol); rec.Code/100 != 2 {
		t.Fatalf("assignment to an OIDC group = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/groups", `{"name":"Ops","owners":["`+idOf("Carol Clark")+`"]}`, carol); rec.Code/100 != 2 {
		t.Fatalf("group = %d %s", rec.Code, rec.Body)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["roles","role_assignments","groups"]}`, carol).Body.Bytes()

	// Since the export: the role and the group went, another group came,
	// and Nina signs in under another name, so the bundle's UPN is unknown.
	if _, err := pool.Exec(ctx, `DELETE FROM role_assignments WHERE role_id = $1`, role.Id); err != nil {
		t.Fatal(err)
	}
	if err := s.roles.Delete(ctx, role.Id.String()); err != nil {
		t.Fatal(err)
	}
	gs, _ := s.groups.List(ctx)
	for _, g := range gs {
		if g.Name == "Ops" {
			if err := s.groups.Delete(ctx, g.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := s.groups.Create(ctx, groups.Draft{Name: "Stray", Owners: []string{idOf("Carol Clark")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE identities SET login = 'nina.nash@firm.example' WHERE login = 'nina@firm.example'`); err != nil {
		t.Fatal(err)
	}

	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if got["roles/desk-lead"] != "create" || got["role-assignments/desk-lead"] != "create" || got["groups/ops"] != "create" || got["groups/stray"] != "delete" {
		t.Fatalf("diff = %v", got)
	}
	unknown := map[string]string{}
	for _, m := range v.Mappings {
		unknown[string(m.Type)] = m.Ref
	}
	if len(v.Mappings) != 2 || unknown["user"] != "nina@firm.example" || unknown["oidc"] != "desk-leads" {
		t.Fatalf("mappings = %+v", v.Mappings)
	}
	id := v.Id.String()
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip","mappings":[{"type":"oidc","ref":"desk-leads","replacement":"Desk leads"}]}`, carol); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "nina@firm.example") {
		t.Fatalf("no mapping = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip","mappings":[{"type":"user","ref":"nina@firm.example","replacement":"nobody@firm.example"}]}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a replacement nobody is = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip","mirror":true,"mappings":[{"type":"user","ref":"nina@firm.example","replacement":"pete@firm.example"},{"type":"oidc","ref":"desk-leads","replacement":"Desk leads"}]}`, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	lead := roleNamed(t, s, carol, "desk_lead")
	if len(lead.Parents) != 1 || lead.Parents[0].Id != viewer.Id {
		t.Fatalf("the role's parents = %+v", lead.Parents)
	}
	all, err := s.roles.Assignments(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(all, func(a roles.Assignment) bool {
		return a.RoleID == lead.Id.String() && a.PrincipalID == idOf("Pete Park")
	}) {
		t.Fatalf("Pete holds the role in Nina's place: %+v", all)
	}
	if !slices.ContainsFunc(all, func(a roles.Assignment) bool {
		return a.RoleID == lead.Id.String() && a.PrincipalType == roles.PrincipalOIDCGroup && a.PrincipalID == "Desk leads"
	}) {
		t.Fatalf("the OIDC group under its other name holds the role: %+v", all)
	}
	names := map[string]bool{}
	gs, _ = s.groups.List(ctx)
	for _, g := range gs {
		names[g.Name] = true
	}
	if !names["Ops"] || names["Stray"] {
		t.Fatalf("groups = %v", names)
	}
}

func TestAnImportPutsBackCataloguesTemplatesAndReviews(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES
		('base', '1', 'Base', 'base', 'deprecated', 9000), ('base', '2', 'Base', 'base', 'current', 9001)`); err != nil {
		t.Fatal(err)
	}
	carolID := userID(t, pool, "Carol Clark")
	pemText, _ := json.Marshal(testCAPEM(t))
	var desk string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&desk); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ path, body string }{
		{"/api/admin/ca-bundles", `{"id":"firm-root","name":"Firm root","pem":` + string(pemText) + `}`},
		{"/api/admin/package-registries", `{"id":"nexus-pypi","name":"Nexus PyPI","ecosystem":"pip","url":"https://nexus.firm.example/simple/","ca_bundle":"firm-root"}`},
		{"/api/admin/package-profiles", `{"id":"data-science","name":"Data science","entries":{"pip":["nexus-pypi"]}}`},
		{"/api/admin/egress-sets", `{"id":"github","name":"GitHub","domains":["github.com"],"owner":"` + carolID + `","review_due":"2027-06-01"}`},
		{"/api/admin/code-quality-profiles", `{"id":"analysts","name":"Analysts","hooks":["nbstripout"],"max_file_kb":2048}`},
		{"/api/admin/dlp-patterns", `{"id":"client-id","name":"Client id","regex":"CL-[0-9]{6}"}`},
		{"/api/admin/anomaly-rules", `{"id":"desk-jobs","name":"Desk jobs","signal":"job_runtime","window_minutes":60,"threshold":12.5,"severity":"low","scope_groups":["` + desk + `"],
			"actions":["alert","notify_owner"],"cooldown_minutes":1440,"enabled":true}`},
		{"/api/admin/secrets", `{"id":"db-pass","name":"Database password","keyvault_secret_name":"db-pass","env_var":"DB_PASS"}`},
		{"/api/admin/access-reviews", `{"name":"Desk Q1","reviewer_rule":"named_users","reviewer_ids":["` + carolID + `"],"cadence":"one_off",
			"start_at":"2027-01-01T00:00:00Z","due_at":"2027-01-15T00:00:00Z","auto_action_on_no_response":"keep"}`},
	} {
		if rec := send(s, http.MethodPost, c.path, c.body, carol); rec.Code/100 != 2 {
			t.Fatalf("%s = %d %s", c.path, rec.Code, rec.Body)
		}
	}
	// An open removing review close to its due date cannot be started again.
	if _, err := pool.Exec(ctx, `INSERT INTO access_review_campaigns (name, reviewer_rule, cadence, start_at, due_at, auto_action_on_no_response, status)
		VALUES ('Sweep', 'managers', 'one_off', now() - interval '20 days', now() + interval '1 day', 'remove', 'open')`); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export",
		`{"kinds":["ca_bundles","package_registries","package_profiles","egress_sets","secrets","code_quality_profiles","dlp_patterns","anomaly_rules","templates","access_reviews"]}`, carol).Body.Bytes()

	// Since the export: the profile, registry and bundle went, the egress set
	// changed and another came, version 2 was blocked and the review dropped.
	if err := s.profiles.Delete(ctx, "data-science"); err != nil {
		t.Fatal(err)
	}
	if err := s.registries.Delete(ctx, "nexus-pypi"); err != nil {
		t.Fatal(err)
	}
	if err := s.caBundles.Delete(ctx, "firm-root"); err != nil {
		t.Fatal(err)
	}
	changeGitHub := func(domain string) {
		t.Helper()
		set, err := s.egressSets.Get(ctx, "github")
		if err != nil {
			t.Fatal(err)
		}
		if rec := send(s, http.MethodPut, "/api/admin/egress-sets/github", `{"name":"GitHub","domains":["`+domain+`"],"owner":"`+carolID+`","review_due":"2027-06-01","version":`+strconv.Itoa(set.Version)+`}`, carol); rec.Code != http.StatusOK {
			t.Fatalf("change the set = %d %s", rec.Code, rec.Body)
		}
	}
	changeGitHub("gitlab.com")
	if rec := send(s, http.MethodPatch, "/api/admin/code-quality-profiles/analysts", `{"name":"Analysts","hooks":["ruff-check"],"version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the code-quality profile = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/dlp-patterns/client-id", `{"name":"Client id","regex":"CL-[0-9]{7}","version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the DLP pattern = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, "/api/admin/anomaly-rules/desk-jobs", `{"name":"Desk jobs","window_minutes":60,"threshold":1,"severity":"low","actions":["alert"],"cooldown_minutes":60,"enabled":false,"version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the anomaly rule = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/anomaly-rules", `{"id":"stray","name":"Stray","signal":"job_runtime","window_minutes":60,"threshold":1,"severity":"low","actions":["alert"],"cooldown_minutes":60,"enabled":true}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("stray rule = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/egress-sets", `{"id":"stray","name":"Stray","domains":["stray.example"],"owner":"`+carolID+`","review_due":"2027-06-01"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("stray = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE templates SET status = 'blocked' WHERE version = '2'; DELETE FROM access_review_items; DELETE FROM access_review_campaigns`); err != nil {
		t.Fatal(err)
	}

	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	want := map[string]ImportValidationObjectsAction{"ca-bundles/firm-root": "create", "package-registries/nexus-pypi": "create",
		"package-profiles/data-science": "create", "egress-sets/github": "update", "egress-sets/stray": "delete", "secrets/db-pass": "unchanged",
		"code-quality-profiles/analysts": "update", "code-quality-profiles/firm": "unchanged", "dlp-patterns/client-id": "update", "dlp-patterns/isin": "unchanged", "anomaly-rules/desk-jobs": "update", "anomaly-rules/stray": "delete", "anomaly-rules/crypto-mining": "unchanged", "templates/base": "update", "access-reviews/desk-q1": "create", "access-reviews/sweep": "create"}
	for path, action := range want {
		if got[path] != action {
			t.Fatalf("diff = %v, want %v", got, want)
		}
	}
	if len(v.Problems) != 0 {
		t.Fatalf("problems = %v", v.Problems)
	}
	rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if r, err := s.registries.Get(ctx, "nexus-pypi"); err != nil || r.CABundle != "firm-root" {
		t.Fatalf("the registry = %+v %v", r, err)
	}
	if p, err := s.profiles.Get(ctx, "data-science"); err != nil || p.Entries["pip"][0] != "nexus-pypi" {
		t.Fatalf("the profile = %+v %v", p, err)
	}
	if p, err := s.codeQuality.Get(ctx, "analysts"); err != nil || !slices.Equal(p.Hooks, []string{"nbstripout"}) || p.MaxFileKB != 2048 {
		t.Fatalf("the code-quality profile = %+v %v", p, err)
	}
	if p, err := s.dlpPatterns.Get(ctx, "client-id"); err != nil || p.Regex != "CL-[0-9]{6}" {
		t.Fatalf("the DLP pattern = %+v %v", p, err)
	}
	if r, err := s.alerts.Rule(ctx, "desk-jobs"); err != nil || r.Threshold != 12.5 || !slices.Equal(r.Scope, []string{desk}) || !r.Enabled {
		t.Fatalf("the anomaly rule = %+v %v", r, err)
	}
	if _, err := s.alerts.Rule(ctx, "stray"); err == nil {
		t.Fatal("mirror mode keeps a rule the bundle lacks")
	}
	if set, err := s.egressSets.Get(ctx, "github"); err != nil || !slices.Equal(set.Domains, []string{"github.com"}) {
		t.Fatalf("the set = %+v %v", set, err)
	}
	if _, err := s.egressSets.Get(ctx, "stray"); err == nil {
		t.Fatal("mirror mode keeps a set the bundle lacks")
	}
	var status string
	var reviews int
	if err := pool.QueryRow(ctx, `SELECT (SELECT status FROM templates WHERE version = '2'), (SELECT count(*) FROM access_review_campaigns WHERE name = 'Desk Q1')`).Scan(&status, &reviews); err != nil {
		t.Fatal(err)
	}
	var sweeps int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM access_review_campaigns WHERE name = 'Sweep'`).Scan(&sweeps); err != nil || sweeps != 0 {
		t.Fatalf("the removing review came back: %d %v", sweeps, err)
	}
	if status != "current" || reviews != 1 {
		t.Fatalf("template status %s, reviews %d", status, reviews)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM object_versions WHERE object_type IN ('ca_bundle', 'package_registry', 'package_profile', 'egress_set', 'template_version')
		AND change_request_id IS NOT NULL`).Scan(&kept); err != nil || kept < 5 {
		t.Fatalf("versions kept by the import = %d %v", kept, err)
	}

	// Keep both: the bundle's set comes in beside the one Iglu has now.
	changeGitHub("gitlab.com")
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"keep_both","objects":["egress-sets/github"]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("keep both = %d %s", rec.Code, rec.Body)
	}
	copied, err := s.egressSets.Get(ctx, "github-imported")
	if err != nil || copied.Name != "GitHub (imported)" || !slices.Equal(copied.Domains, []string{"github.com"}) {
		t.Fatalf("the copy = %+v %v", copied, err)
	}
	if set, _ := s.egressSets.Get(ctx, "github"); !slices.Equal(set.Domains, []string{"gitlab.com"}) {
		t.Fatalf("Iglu's own set = %+v", set)
	}
}

func TestAnImportSavesIglooDefinitionsAndPresets(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	dave := signIn(t, s, "microsoft", "dave")
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	daveID := userID(t, pool, "Dave Diaz")
	if _, err := pool.Exec(ctx, `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)`); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES ($1, 'daves-lab', 'base', '{"igloos.cores": 2}')`,
		`INSERT INTO igloo_presets (user_id, name, template_id, settings) VALUES ($1, 'Small', 'base', '{"igloos.cores": 1}')`} {
		if _, err := pool.Exec(ctx, q, daveID); err != nil {
			t.Fatal(err)
		}
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["igloos"]}`, carol).Body.Bytes()
	if _, err := pool.Exec(ctx, `DELETE FROM igloo_presets; DELETE FROM igloos`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if got["igloos/dave-firm-example/daves-lab"] != "create" || got["presets/dave-firm-example/small"] != "create" {
		t.Fatalf("diff = %v", got)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"skip"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var igloosNow int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM igloos`).Scan(&igloosNow); err != nil || igloosNow != 0 {
		t.Fatalf("an import built %d igloos (%v)", igloosNow, err)
	}
	list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", dave))
	if len(list.Definitions) != 1 || list.Definitions[0].Name != "daves-lab" || list.Definitions[0].Settings["igloos.cores"] != float64(2) {
		t.Fatalf("Dave's definitions = %+v", list)
	}
	presets := decode[ListIglooPresets200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-presets", dave))
	if len(presets.Presets) != 1 || presets.Presets[0].Name != "Small" {
		t.Fatalf("Dave's presets = %+v", presets)
	}
}

func TestAnImportPutsBackDataSourcesAndWhatIgloosAttach(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	dave := signIn(t, s, "microsoft", "dave")
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id FROM groups WHERE name = 'Everyone'`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	source := func(description string) string {
		side := "" // only the first description sits behind a barrier side
		if description == "Trade history" {
			side = `"barrier_side":"` + everyone + `",`
		}
		return `{"name":"Trades UAT","description":"` + description + `","type":"postgres","environment":"uat","classification":"confidential",
			"owners":["` + carolID + `"],"steward":"` + everyone + `",` + side + `"config":{"host":"trades-uat.db.firm.example","database":"trades"},
			"auth_modes":["service"],"secrets":{"read":"trades-uat-ro"},"tags":["trades"],"review_due":"2027-06-01T00:00:00Z"`
	}
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", source("Trade history")+`,"slug":"trades-uat"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES ('`+daveID+`', 'daves-lab', 'base', '{}');
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d`); err != nil {
		t.Fatal(err)
	}

	one := send(s, http.MethodGet, "/api/admin/data-sources/trades-uat/export", "", carol)
	for _, want := range []string{"slug: trades-uat", "- carol@", "steward: everyone", "barrier_side: everyone", "host: trades-uat.db.firm.example", "read: trades-uat-ro", "review_due: \"2027-06-01\""} {
		if one.Code != http.StatusOK || !strings.Contains(one.Body.String(), want) {
			t.Fatalf("Export as YAML = %d, lacks %q:\n%s", one.Code, want, one.Body)
		}
	}
	if rec := send(s, http.MethodGet, "/api/admin/data-sources/trades-uat/export", "", dave); rec.Code != http.StatusForbidden {
		t.Fatalf("Export as YAML without config.export = %d", rec.Code)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["data_sources","igloos"]}`, carol).Body.Bytes()

	// Since the export: the source was described again and the igloo went.
	src, err := s.dataSources.Get(ctx, "trades-uat")
	if err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPut, "/api/admin/data-sources/trades-uat", source("Old")+`,"version":`+strconv.Itoa(src.Version)+`}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the source = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM igloos`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if got["data-sources/trades-uat"] != "update" || got["igloos/dave-firm-example/daves-lab"] != "create" || len(v.Problems) != 0 {
		t.Fatalf("diff = %v, problems %v", got, v.Problems)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if src, err = s.dataSources.Get(ctx, "trades-uat"); err != nil || src.Description != "Trade history" || src.Steward != everyone || src.BarrierSide != everyone || src.Config.Host != "trades-uat.db.firm.example" {
		t.Fatalf("the source = %+v %v", src, err)
	}
	list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", dave))
	if len(list.Definitions) != 1 || len(list.Definitions[0].Data) != 1 || list.Definitions[0].Data[0] != (IglooDataChoice{Source: "trades-uat", Mode: "read"}) {
		t.Fatalf("Dave's definitions = %+v", list)
	}

	// Keep both: the bundle's source comes in beside Iglu's under a new slug.
	if rec := send(s, http.MethodPut, "/api/admin/data-sources/trades-uat", source("Old")+`,"version":`+strconv.Itoa(src.Version)+`}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change the source = %d %s", rec.Code, rec.Body)
	}
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"keep_both","objects":["data-sources/trades-uat"]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("keep both = %d %s", rec.Code, rec.Body)
	}
	if copied, err := s.dataSources.Get(ctx, "trades-uat-imported"); err != nil || copied.Name != "Trades UAT (imported)" {
		t.Fatalf("the copy = %+v %v", copied, err)
	}
}

// Spec §4.2, §13.4: invitations, their groups and the groups' first-day
// settings travel in a bundle and come back through the invitation routes.
func TestAnImportPutsBackInvitationsAndFirstDays(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	ctx := t.Context()
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Analysts","owners":[%q],"onboarding":{"default_persona":"analyst","welcome_message":"Hello.","tutorials":["first-igloo"],"tour_mandatory":true}}`,
		userID(t, pool, "Carol Clark")), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("group = %d %s", rec.Code, rec.Body)
	}
	g := decode[Group](t, rec)
	rec = send(s, http.MethodPost, "/api/admin/pending-users", fmt.Sprintf(`{"email":"sam@firm.example","persona":"developer","welcome_note":"Hi Sam.","active_from":"2099-01-06","groups":[{"group_id":%q}]}`, g.Id), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	sam := decode[PendingUser](t, rec)
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["groups","pending_users"]}`, carol).Body.Bytes()

	// Since the export: the invitation was revoked and the group's first day cleared.
	if err := s.pending.Revoke(ctx, sam.Id.String()); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/groups/"+g.Id.String(), `{"version":1,"onboarding":{"default_persona":"","welcome_message":"","tutorials":[],"tour_mandatory":false}}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	got := map[string]ImportValidationObjectsAction{}
	for _, o := range v.Objects {
		got[o.Path] = o.Action
	}
	if got["pending-users/sam-firm-example"] != "create" || got["groups/analysts"] != "update" || len(v.Problems) != 0 {
		t.Fatalf("diff = %v, problems %v", got, v.Problems)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	back, ok, err := s.pending.OpenFor(ctx, "sam@firm.example")
	if err != nil || !ok || back.Persona != "developer" || back.WelcomeNote != "Hi Sam." || len(back.Groups) != 1 || back.Groups[0].GroupID != g.Id.String() ||
		back.ActiveFrom == nil || back.ActiveFrom.Format(time.DateOnly) != "2099-01-06" {
		t.Fatalf("the invitation = %+v %v %v", back, ok, err)
	}
	if after, _ := s.groups.Get(ctx, g.Id.String()); after.Onboarding.DefaultPersona != "analyst" || !after.Onboarding.TourMandatory || len(after.Onboarding.Tutorials) != 1 {
		t.Fatalf("the group's first day = %+v", after.Onboarding)
	}
}

// Global ceilings travel with their settings (spec §5.2, §13.4).
func TestAnImportPutsBackCeilings(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	set := func(body string) {
		t.Helper()
		if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[`+body+`]}`, carol); rec.Code != http.StatusOK {
			t.Fatalf("change = %d %s", rec.Code, rec.Body)
		}
	}
	set(`{"key":"igloos.cores","value":16,"ceiling":true}`)
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"settings":["all"]}`, carol).Body.Bytes()

	// Since the export: that ceiling went and another came.
	set(`{"key":"igloos.cores","ceiling":true,"reset":true},{"key":"network.network_mode","value":"allowlist","ceiling":true}`)
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, "Put the ceilings back", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	ceilings, err := s.settings.Ceilings(t.Context())
	if err != nil || len(ceilings) != 1 || string(ceilings["igloos.cores"]) != "16" {
		t.Fatalf("ceilings = %s, %v", ceilings, err)
	}
}

// Key Vault and storage names nothing here uses are listed for mapping, and
// kept as written unless replaced (spec §13.4).
func TestAnImportMapsKeyVaultAndStorageNames(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	for _, id := range []string{"db-pass", "api-key"} {
		if rec := send(s, http.MethodPost, "/api/admin/secrets", fmt.Sprintf(`{"id":%q,"name":%[1]q,"keyvault_secret_name":"test-%[1]s","env_var":%[2]q}`,
			id, strings.ToUpper(strings.ReplaceAll(id, "-", "_"))), carol); rec.Code/100 != 2 {
			t.Fatalf("secret = %d %s", rec.Code, rec.Body)
		}
	}
	set := func(value string) {
		t.Helper()
		if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"backup.storage","value":"`+value+`"}]}`, carol); rec.Code != http.StatusOK {
			t.Fatalf("setting = %d %s", rec.Code, rec.Body)
		}
	}
	set("pbs-test")
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"settings":["cluster_backup_dr"],"kinds":["secrets"]}`, carol).Body.Bytes()
	if v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol)); len(v.Mappings) != 0 {
		t.Fatalf("names in use here are listed: %+v", v.Mappings)
	}

	// As if this were another Iglu: nothing uses those names.
	set("pbs-prod")
	if _, err := pool.Exec(t.Context(), `DELETE FROM secrets_catalog`); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	var listed []string
	for _, m := range v.Mappings {
		listed = append(listed, string(m.Type)+" "+m.Ref)
	}
	slices.Sort(listed)
	if fmt.Sprint(listed) != "[key_vault test-api-key key_vault test-db-pass storage pbs-test]" {
		t.Fatalf("mappings = %v", listed)
	}
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mappings":[
		{"type":"key_vault","ref":"test-db-pass","replacement":"prod-db-pass"},{"type":"storage","ref":"pbs-test","replacement":"pbs-prod"},
		{"type":"key_vault","ref":"test-api-key","replacement":""}]}`, "From test", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var names, storage string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(keyvault_secret_name, ',' ORDER BY id) FROM secrets_catalog`).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Decode("backup.storage", &storage); err != nil || names != "test-api-key,prod-db-pass" || storage != "pbs-prod" {
		t.Fatalf("after the import: secrets %s, storage %s, %v", names, storage, err)
	}
}

func TestAnImportPutsBackProjects(t *testing.T) {
	s, pool := changeServer(t)
	s.projects = projects.New(pool)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	signIn(t, s, "microsoft", "nina")
	ctx := t.Context()
	idOf := func(name string) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE display_name = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	nina := idOf("Nina Nash")
	p, err := s.projects.Create(ctx, nina, projects.Draft{Name: "Pricing", Description: "Curves"}, 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.projects.SetMembers(ctx, p, []string{idOf("Carol Clark")}, nina); err != nil {
		t.Fatal(err)
	}
	if _, err := s.projects.AddRepo(ctx, p.ID, projects.Repo{Provider: "github", FullName: "desk/pricing",
		WebURL: "https://github.test/desk/pricing", CloneURL: "https://github.test/desk/pricing.git"}, nina); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["projects"]}`, carol).Body.Bytes()

	if err := s.projects.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if len(v.Objects) != 1 || v.Objects[0].Path != "projects/pricing" || v.Objects[0].Action != "create" {
		t.Fatalf("diff = %+v, problems %v", v.Objects, v.Problems)
	}
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, "Bring the project back", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	got, err := s.projects.List(ctx, nina, false)
	if err != nil || len(got) != 1 || got[0].Slug != "pricing" || got[0].OwnerID != nina || got[0].Description != "Curves" {
		t.Fatalf("projects = %+v, %v", got, err)
	}
	members, _ := s.projects.Members(ctx, got[0].ID)
	repos, _ := s.projects.Repos(ctx, got[0].ID)
	if len(members) != 1 || members[0].UserID != idOf("Carol Clark") || len(repos) != 1 || repos[0].FullName != "desk/pricing" {
		t.Fatalf("members %+v, repos %+v", members, repos)
	}
	// A second validation of the same bundle finds nothing to do.
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	if len(v.Objects) != 1 || v.Objects[0].Action != "unchanged" {
		t.Fatalf("diff after = %+v", v.Objects)
	}
}

func TestAnImportSetsAndClearsStatusOverrides(t *testing.T) {
	s, pool := changeServer(t)
	s.statusStore = status.NewStore(pool)
	s.status = status.New(status.Sources{Overrides: s.statusStore.Overrides})
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	ctx := t.Context()
	set := func(component, state string) {
		t.Helper()
		if err := s.statusStore.Set(ctx, status.Override{Component: component, State: status.State(state), Message: "Planned"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	set("egress", "degraded")
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["status_components"]}`, carol).Body.Bytes()

	// Since the export: that override went and another came.
	if err := s.statusStore.Clear(ctx, "egress"); err != nil {
		t.Fatal(err)
	}
	set("backups", "outage")
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, "Put the status page back", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	got, err := s.statusStore.Overrides(ctx)
	if err != nil || len(got) != 1 || got[0].Component != "egress" || got[0].State != status.Degraded || got[0].Message != "Planned" {
		t.Fatalf("overrides = %+v, %v (%s)", got, err, rec.Body)
	}
}

// A bundle as Iglu wrote it before there was a company sign-in setting still
// imports, and changes nothing it does not name (extension §41.3, 14).
func TestABundleFromBeforeTheCompanySignInSettingStillImports(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	signIn(t, s, "microsoft", "erin")
	if _, err := pool.Exec(t.Context(), `INSERT INTO external_groups (provider, subject, group_id, name)
		SELECT provider, subject, '00000000-0000-4000-8000-000000000202', 'Analysts' FROM identities JOIN users u ON u.id = user_id WHERE u.display_name LIKE 'Erin %'`); err != nil {
		t.Fatal(err)
	}
	bundle := &bytes.Buffer{}
	w := zip.NewWriter(bundle)
	sums := ""
	for name, body := range map[string]string{ //nolint:gosec // G101: names of secrets, no values
		"settings/02-identity-and-sessions.yaml": `category: identity_sessions
name: Identity & sessions
settings:
  identity.allowed_email_domains: []
  identity.directory_app_lookup: false
  identity.entra_client_id: ""
  identity.entra_push_client_id: ""
  identity.entra_tenant_id: ""
  identity.github_client_id: ""
  identity.github_orgs: []
  identity.login_providers:
    - microsoft
    - github
  identity.match_github_by_email: false
  identity.pending_expiry_days: 90
  identity.session_idle_timeout: 30m
  identity.session_lifetime: 6h
  identity.step_up_window: 10m
  identity.suspended_delete_days: 14
ceilings: {}
`,
		"groups/analysts.yaml": `slug: analysts
name: Analysts
owners:
  - carol@firm.example
parents: []
external_links:
  - provider: microsoft
    ref: 00000000-0000-4000-8000-000000000202
    name: Analysts
policies: []
quotas: {}
`,
		"role-assignments/viewer.yaml": `role: viewer
assignments:
  - entra_group: 00000000-0000-4000-8000-000000000202
    scope:
      type: global
    reason: Imported from ROLE_MAP at first start
`,
		"secrets/market-data.yaml": `id: market-data
name: Market data API key
keyvault_secret_name: market-data-api-key
env_var: MARKET_DATA_KEY
classification: restricted
`,
		"data-sources/risk-azure-sql.yaml": `slug: risk-azure-sql
name: Risk (Azure SQL)
type: mssql
environment: prod
classification: confidential
owners:
  - carol@firm.example
config:
  azure_sql: true
  database: Risk
  encrypt: Strict
  host: risk.database.windows.net
  port: 1433
auth_modes:
  - entra_token
discoverable: true
enabled: true
`,
	} {
		sums += fmt.Sprintf("  - path: %s\n    sha256: %x\n", name, sha256.Sum256([]byte(body)))
		if f, err := w.Create(name); err != nil {
			t.Fatal(err)
		} else if _, err := f.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	f, err := w.Create("manifest.yaml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(f, `iglu_version: v0.0.0-20261224162013-e363758f4c16
schema_version: 1
exported_at: 2026-12-24T21:14:15Z
exporter:
  name: Carol Clark
  upn: carol@firm.example
selection:
  settings:
    - identity_sessions
  kinds:
    - groups
    - role_assignments
    - secrets
    - data_sources
format: yaml
counts:
  settings: 1
files:
%s`, sums)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle.Bytes(), carol))
	if len(v.Problems) != 0 || v.Id == nil {
		t.Fatalf("validation = %+v", v)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","accept_untrusted":true}`, "From last week", carol); rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	var company, life string
	if err := errors.Join(s.settings.Decode("identity.company_provider", &company), s.settings.Decode("identity.session_lifetime", &life)); err != nil || company != "microsoft" || life != "6h" {
		t.Errorf("company sign-in %q, session lifetime %q, %v", company, life, err)
	}
	var got string
	if err := pool.QueryRow(t.Context(), `SELECT concat_ws(' ',
		(SELECT provider || ':' || group_ref FROM group_external_links l JOIN groups g ON g.id = l.group_id WHERE g.name = 'Analysts'),
		(SELECT principal_type FROM role_assignments a JOIN roles r ON r.id = a.role_id WHERE lower(r.name) = 'viewer' AND principal_id LIKE '%0202'),
		(SELECT keyvault_secret_name FROM secrets_catalog WHERE id = 'market-data'),
		(SELECT auth_modes_allowed[1] FROM data_sources WHERE name = 'Risk (Azure SQL)'))`).Scan(&got); err != nil ||
		got != "microsoft:00000000-0000-4000-8000-000000000202 entra_group market-data-api-key entra_token" {
		t.Errorf("imported %q, %v", got, err)
	}
}

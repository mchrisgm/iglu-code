package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/roles"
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
	if gs, _ := s.groups.List(ctx); slices.ContainsFunc(gs, func(g groups.Group) bool { return g.Name == "Desk" }) {
		t.Fatal("the group came back before approval")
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
	if len(v.Mappings) != 1 || v.Mappings[0].Ref != "nina@firm.example" {
		t.Fatalf("mappings = %+v", v.Mappings)
	}
	id := v.Id.String()
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip"}`, carol); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "nina@firm.example") {
		t.Fatalf("no mapping = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip","mappings":[{"type":"user","ref":"nina@firm.example","replacement":"nobody@firm.example"}]}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a replacement nobody is = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+id+`","strategy":"skip","mirror":true,"mappings":[{"type":"user","ref":"nina@firm.example","replacement":"pete@firm.example"}]}`, carol)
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
	names := map[string]bool{}
	gs, _ = s.groups.List(ctx)
	for _, g := range gs {
		names[g.Name] = true
	}
	if !names["Ops"] || names["Stray"] {
		t.Fatalf("groups = %v", names)
	}
}

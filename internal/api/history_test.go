package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/status"
)

func history(t *testing.T, s *Server, path string, who *http.Cookie) []ObjectVersion {
	t.Helper()
	rec := call(s, http.MethodGet, path, who)
	if rec.Code != http.StatusOK {
		t.Fatalf("history %s = %d %s", path, rec.Code, rec.Body)
	}
	return decode[ObjectHistory](t, rec).Versions
}

func approve(t *testing.T, s *Server, cr ChangeRequest, who *http.Cookie) ChangeRequest {
	t.Helper()
	rec := send(s, http.MethodPost, "/api/admin/change-requests/"+cr.Id.String()+"/approve", `{}`, who)
	if rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	return decode[ChangeRequest](t, rec)
}

func TestEveryAppliedChangeKeepsAVersionToRollBackTo(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	carol := signIn(t, s, "microsoft", "carol") // approves
	signIn(t, s, "microsoft", "fiona")          // a second approver ends bootstrap mode
	dave := signIn(t, s, "microsoft", "dave")   // no role

	rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Developers","kind":"grant","fields":{"igloos.cores":8}}`, "For the developers", frank)
	made := approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	id := made.TargetId
	rec = propose(s, http.MethodPut, "/api/admin/policies/"+id, `{"name":"Developers","kind":"grant","fields":{"igloos.cores":16},"version":1}`, "More cores", frank)
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)

	base := "/api/admin/history/policy/" + id
	list := history(t, s, base, frank)
	if len(list) != 2 || list[0].Version != 2 || list[1].Version != 1 || list[1].ChangeRequest == nil || list[1].ChangeRequest.String() != made.Id.String() ||
		list[0].AppliedBy != "Frank Foster" || list[0].Content != nil || list[0].Deleted {
		t.Fatalf("history = %+v", list)
	}
	v1 := decode[ObjectVersion](t, call(s, http.MethodGet, base+"/1", frank))
	if v1.Content == nil || fmt.Sprint((*v1.Content)["fields"]) != "map[igloos.cores:8]" {
		t.Fatalf("version 1 = %+v", v1)
	}
	if rec := call(s, http.MethodGet, base+"/9", frank); rec.Code != http.StatusNotFound {
		t.Errorf("a missing version = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, base, dave); rec.Code != http.StatusForbidden {
		t.Errorf("history for someone without a role = %d", rec.Code)
	}

	// Rolling back is a change like any other: it needs a reason and a second person.
	if rec := send(s, http.MethodPost, base+"/1/rollback", ``, frank); rec.Code != http.StatusUnprocessableEntity || decode[Error](t, rec).Error != "reason_required" {
		t.Fatalf("roll back without a reason = %d %s", rec.Code, rec.Body)
	}
	rec = propose(s, http.MethodPost, base+"/1/rollback", ``, "16 was too many", frank)
	back := decode[proposed](t, rec).ChangeRequest
	if rec.Code != http.StatusAccepted || back.Operation != "changePolicy" || back.Reason != "16 was too many" {
		t.Fatalf("roll back = %d %s", rec.Code, rec.Body)
	}
	approve(t, s, back, carol)
	p := decode[Policy](t, call(s, http.MethodGet, "/api/admin/policies/"+id, frank))
	if fmt.Sprint(p.Fields) != "map[igloos.cores:8]" || p.Version != 3 {
		t.Fatalf("after the roll back = %+v", p)
	}
	if list := history(t, s, base, frank); len(list) != 3 || list[0].Version != 3 {
		t.Fatalf("history after the roll back = %+v", list)
	}

	// Deleting keeps a version too; it cannot be rolled back to, nor can a deleted object.
	rec = propose(s, http.MethodDelete, "/api/admin/policies/"+id, ``, "Not needed", frank)
	approve(t, s, decode[proposed](t, rec).ChangeRequest, carol)
	list = history(t, s, base, frank)
	if len(list) != 4 || !list[0].Deleted || list[0].Version != 4 {
		t.Fatalf("history after the delete = %+v", list)
	}
	if rec := propose(s, http.MethodPost, base+"/2/rollback", ``, "Back", frank); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "deleted" {
		t.Errorf("roll back of a deleted policy = %d %s", rec.Code, rec.Body)
	}

	if _, err := pool.Exec(t.Context(), "UPDATE object_versions SET version = 9"); err == nil {
		t.Error("a version was changed: versions must be immutable")
	}
	if _, err := pool.Exec(t.Context(), "DELETE FROM object_versions"); err == nil {
		t.Error("a version was deleted: versions must be immutable")
	}
	if rec := call(s, http.MethodGet, "/api/admin/history/igloo/x", frank); rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
		t.Errorf("history of an unversioned kind = %d", rec.Code)
	}
}

func TestAChangeThatNeedsNoApprovalStillKeepsAVersion(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")

	// A group made under no parent, and renamed, needs no second person.
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Quant Research","owners":[%q]}`, userID(t, pool, "Carol Clark")), carol)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("create group = %d %s", rec.Code, rec.Body)
	}
	g := decode[Group](t, rec)
	rec = send(s, http.MethodPatch, "/api/admin/groups/"+g.Id.String(), fmt.Sprintf(`{"name":"Quant Research EU","version":%d}`, g.Version), carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rec.Code, rec.Body)
	}
	list := history(t, s, "/api/admin/history/group/"+g.Id.String(), carol)
	if len(list) != 2 || list[0].ChangeRequest != nil || list[0].AppliedBy != "Carol Clark" {
		t.Fatalf("history = %+v", list)
	}

	// Rolling back the name needs no second person either.
	rec = send(s, http.MethodPost, fmt.Sprintf("/api/admin/history/group/%s/%d/rollback", g.Id, list[1].Version), ``, carol)
	if rec.Code != http.StatusOK || decode[Group](t, rec).Name != "Quant Research" {
		t.Fatalf("roll back = %d %s", rec.Code, rec.Body)
	}
}

func TestARollBackSendsTheChangeRouteItsOwnFields(t *testing.T) {
	for kind, c := range map[string]struct{ old, want string }{
		"egress_set": {`{"id":"docs","name":"Docs","description":"d","domains":["a.example"],"owner":{"id":"00000000-0000-0000-0000-000000000001","name":"Carol"},"review_due":"2027-01-01","updated_at":"2026-01-01T00:00:00Z","version":2}`,
			`{"description":"d","domains":["a.example"],"name":"Docs","owner":"00000000-0000-0000-0000-000000000001","review_due":"2027-01-01","version":5}`},
		"role": {`{"id":"00000000-0000-0000-0000-000000000002","name":"Ops","description":"","builtin":false,"permissions":["audit.read"],"parents":[{"id":"00000000-0000-0000-0000-000000000003","name":"Base"}],"effective":[],"version":1}`,
			`{"description":"","name":"Ops","parents":["00000000-0000-0000-0000-000000000003"],"permissions":["audit.read"],"version":5}`},
	} {
		got, err := versionedKinds[kind].body([]byte(c.old), []byte(`{"version":5}`), "")
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s (%v)\nwant %s", kind, got, err, c.want)
		}
	}
}

func TestASettingRollBackSetsItsValueAndCeiling(t *testing.T) {
	for _, c := range []struct{ old, now, want string }{
		{`{"value":4,"ceiling":16}`, `{"value":8,"ceiling":16}`, `{"changes":[{"key":"igloos.cores","value":4}]}`},
		{`{"value":4,"ceiling":16}`, `{"value":4,"ceiling":32}`, `{"changes":[{"key":"igloos.cores","value":4},{"ceiling":true,"key":"igloos.cores","value":16}]}`},
		{`{"value":4,"ceiling":null}`, `{"value":4,"ceiling":32}`, `{"changes":[{"key":"igloos.cores","value":4},{"ceiling":true,"key":"igloos.cores","reset":true}]}`},
	} {
		got, err := settingRollback([]byte(c.old), []byte(c.now), "igloos.cores")
		if err != nil || string(got) != c.want {
			t.Errorf("%s from %s: %s (%v)\nwant %s", c.old, c.now, got, err, c.want)
		}
	}
	if _, err := settingRollback([]byte(`{}`), []byte(`{}`), "no.such_setting"); !errors.Is(err, errNoRollBack) {
		t.Errorf("an unknown setting = %v", err)
	}
}

func TestEverySettingsChangeKeepsEachSettingsVersion(t *testing.T) {
	s, pool := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies everything at once
	frank := signIn(t, s, "microsoft", "frank")
	patch := func(body string) {
		t.Helper()
		if rec := propose(s, http.MethodPatch, "/api/admin/settings", body, "Tuning", carol); rec.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	patch(`{"changes":[{"key":"system.auto_migrate","value":false}]}`)
	patch(`{"changes":[{"key":"system.auto_migrate","value":true},{"key":"igloos.cores","value":16,"ceiling":true}]}`)
	patch(`{"changes":[{"key":"igloos.cores","value":32,"ceiling":true}]}`)

	migrate := history(t, s, "/api/admin/history/setting/system.auto_migrate", carol)
	if len(migrate) != 2 || migrate[1].ChangeRequest != nil {
		t.Fatalf("auto_migrate history = %+v; a change that needs no approval keeps a version without a request", migrate)
	}
	cores := history(t, s, "/api/admin/history/setting/igloos.cores", carol)
	if len(cores) != 2 || cores[0].ChangeRequest == nil {
		t.Fatalf("cores history = %+v", cores)
	}
	v1 := decode[ObjectVersion](t, call(s, http.MethodGet, fmt.Sprintf("/api/admin/history/setting/igloos.cores/%d", cores[1].Version), carol))
	if v1.Content == nil || (*v1.Content)["ceiling"] != 16.0 {
		t.Fatalf("version 1 = %+v", v1)
	}
	rec := propose(s, http.MethodPost, fmt.Sprintf("/api/admin/history/setting/igloos.cores/%d/rollback", cores[1].Version), ``, "32 was too many", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("roll back = %d %s", rec.Code, rec.Body)
	}
	var ceiling string
	if err := pool.QueryRow(t.Context(), `SELECT value_json::text FROM setting_ceilings WHERE key = 'igloos.cores'`).Scan(&ceiling); err != nil || ceiling != "16" {
		t.Errorf("ceiling after the roll back = %q (%v)", ceiling, err)
	}
	if rec := call(s, http.MethodGet, "/api/admin/history/setting/no.such_setting", carol); rec.Code != http.StatusOK || len(decode[ObjectHistory](t, rec).Versions) != 0 {
		t.Errorf("an unknown setting's history = %d %s", rec.Code, rec.Body)
	}

	// A group's value is written to a policy, which keeps the version.
	var group string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	rec = propose(s, http.MethodPost, "/api/admin/settings/igloos.max_running_igloos/group-values", fmt.Sprintf(`{"group":%q,"value":3}`, group), "More for quants", frank)
	made := decode[Policy](t, rec)
	if rec.Code != http.StatusOK {
		t.Fatalf("group value = %d %s", rec.Code, rec.Body)
	}
	if list := history(t, s, "/api/admin/history/policy/"+made.Id.String(), frank); len(list) != 1 || list[0].Version != 1 {
		t.Errorf("the policy's history = %+v", list)
	}
}

// Attachments, role assignments, runtime and template statuses, and states
// set on the status page keep versions like any governed object (spec §13.2).
func TestEveryKindOfGovernedChangeKeepsVersions(t *testing.T) {
	s, pool := changeServer(t)
	s.runtimes = runtimes.New(pool)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.statusStore = status.NewStore(pool)
	s.status = status.New(status.Sources{Checks: func(context.Context) map[string]error { return nil }, Overrides: s.statusStore.Overrides})
	carol := signIn(t, s, "microsoft", "carol")
	fiona := signIn(t, s, "microsoft", "fiona") // approves
	signIn(t, s, "microsoft", "dave")
	change := func(method, path, body string) ChangeRequest {
		t.Helper()
		rec := propose(s, method, path, body, "Needed", carol)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		return approve(t, s, decode[proposed](t, rec).ChangeRequest, fiona)
	}
	rollBack := func(kind, object string, version int) {
		t.Helper()
		change(http.MethodPost, fmt.Sprintf("/api/admin/history/%s/%s/%d/rollback", kind, object, version), ``)
	}

	// A group's policies: attached, replaced as a list, and rolled back.
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Quant Research","owners":[%q]}`, userID(t, pool, "Carol Clark")), carol)
	group := decode[Group](t, rec).Id.String()
	a := change(http.MethodPost, "/api/admin/policies", `{"name":"A","kind":"grant","fields":{"igloos.cores":8}}`).TargetId
	b := change(http.MethodPost, "/api/admin/policies", `{"name":"B","kind":"grant","fields":{"igloos.cores":4}}`).TargetId
	policiesOf := func() string {
		names := []string{}
		for _, p := range decode[ListGroupPolicies200JSONResponse](t, call(s, http.MethodGet, "/api/admin/groups/"+group+"/policies", carol)).Policies {
			if !p.Builtin {
				names = append(names, p.Name)
			}
		}
		return strings.Join(names, ",")
	}
	change(http.MethodPost, "/api/admin/groups/"+group+"/policies", fmt.Sprintf(`{"policy":%q}`, a))
	change(http.MethodPut, "/api/admin/groups/"+group+"/policies", fmt.Sprintf(`{"policies":[%q]}`, b))
	if got := policiesOf(); got != "B" {
		t.Fatalf("after setting the list: %s", got)
	}
	if rec := propose(s, http.MethodPut, "/api/admin/groups/"+group+"/policies", `{"policies":["00000000-0000-4000-8000-000000000001"]}`, "Needed", carol); rec.Code != http.StatusNotFound {
		t.Errorf("a list with a policy that is gone = %d %s", rec.Code, rec.Body)
	}
	v1 := decode[ObjectVersion](t, call(s, http.MethodGet, "/api/admin/history/group_policies/"+group+"/1", carol))
	if v1.Content == nil || fmt.Sprint(*v1.Content) != fmt.Sprintf("map[policies:[map[id:%s name:A]]]", a) {
		t.Fatalf("version 1 of the group's policies = %+v", v1.Content)
	}
	rollBack("group_policies", group, 1)
	if got := policiesOf(); got != "A" {
		t.Fatalf("after the roll back: %s", got)
	}

	// Template and runtime versions, by name and version.
	if _, err := pool.Exec(t.Context(), `INSERT INTO templates (id, version, name, flavour, status, vmid, built_at)
		VALUES ('base', '2026.11.1', 'Base', 'base', 'current', 9000, now()), ('base', '2026.12.1', 'Base', 'base', 'current', 9001, now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO runtimes (lang, version, sha256, scan_json, scanned_at)
		VALUES ('python', '3.12.8', '', '{"scanner":"trivy","counts":{},"fixable":{},"top":[]}', now())`); err != nil {
		t.Fatal(err)
	}
	for kind, x := range map[string]struct{ object, path string }{
		"template_version": {"base@2026.11.1", "/api/admin/templates/base/versions/2026.11.1/status"},
		"runtime_version":  {"python@3.12.8", "/api/admin/runtimes/python/3.12.8/status"},
	} {
		change(http.MethodPut, x.path, `{"status":"current"}`)
		change(http.MethodPut, x.path, `{"status":"blocked"}`)
		rollBack(kind, x.object, 1)
		list := history(t, s, "/api/admin/history/"+kind+"/"+x.object, carol)
		last := decode[ObjectVersion](t, call(s, http.MethodGet, "/api/admin/history/"+kind+"/"+x.object+"/3", carol))
		if len(list) != 3 || last.Content == nil || (*last.Content)["status"] != "current" {
			t.Errorf("%s: %d versions, last %+v", kind, len(list), last.Content)
		}
	}

	// An assignment has its making and its end, and nothing between to go back to.
	given := change(http.MethodPost, "/api/admin/role-assignments", fmt.Sprintf(`{"role_id":%q,"principal_type":"user","principal_id":%q,"scope":{"type":"global"},"reason":"Cover"}`,
		roleNamed(t, s, carol, "helpdesk").Id, userID(t, pool, "Dave Diaz"))).TargetId
	if rec := propose(s, http.MethodPost, "/api/admin/history/role_assignment/"+given+"/1/rollback", ``, "Back", carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "unchanged" {
		t.Errorf("roll back of an assignment = %d %s", rec.Code, rec.Body)
	}
	change(http.MethodDelete, "/api/admin/role-assignments/"+given, ``)
	if list := history(t, s, "/api/admin/history/role_assignment/"+given, carol); len(list) != 2 || !list[0].Deleted || list[1].Deleted {
		t.Errorf("an assignment's history = %+v", list)
	}

	// A state set by hand waits for a second person (spec §13.1); an incident does not.
	const egress = "/api/admin/status/components/egress/override"
	if rec := propose(s, http.MethodPut, egress, `{"state":"outage"}`, "Down", carol); rec.Code != http.StatusAccepted || statusOf(t, s)["egress"] != "operational" {
		t.Fatalf("a proposed state = %d %s, page %v", rec.Code, rec.Body, statusOf(t, s))
	}
	change(http.MethodPut, egress, `{"state":"degraded","message":"Slow"}`)
	change(http.MethodPut, egress, `{"state":"maintenance"}`)
	rollBack("status_component", "egress", 1)
	if got := statusOf(t, s); got["egress"] != "degraded" || got["egress.message"] != "Slow" {
		t.Errorf("after the roll back the page says %v", got)
	}
	change(http.MethodDelete, egress, ``)
	if list := history(t, s, "/api/admin/history/status_component/egress", carol); len(list) != 4 || !list[0].Deleted || statusOf(t, s)["egress"] != "operational" {
		t.Errorf("a component's history = %+v", list)
	}
	if rec := send(s, http.MethodPost, "/api/admin/status/incidents", `{"kind":"incident","impact":"degraded","title":"Egress is slow","message":"We are looking.","components":["egress"]}`, carol); rec.Code >= 300 {
		t.Errorf("an incident = %d %s", rec.Code, rec.Body)
	}
}

package api

import (
	"fmt"
	"net/http"
	"testing"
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
		got, err := versionedKinds[kind].body([]byte(c.old), 5)
		if err != nil || string(got) != c.want {
			t.Errorf("%s: %s (%v)\nwant %s", kind, got, err, c.want)
		}
	}
}

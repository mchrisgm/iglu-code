package api

import (
	"net/http"
	"testing"
)

func TestEgressSetsAreManagedByCatalogueAdmins(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads sets, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	carolID := userID(t, pool, "Carol Clark")
	const path = "/api/admin/egress-sets"
	draft := `{"id":"python-docs","name":"Python docs","description":"The manuals","domains":["docs.python.org","*.readthedocs.io"],"owner":"` + carolID + `","review_due":"2027-06-30"}`

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) []byte {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
		return rec.Body.Bytes()
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	expect("an auditor creates", http.MethodPost, path, draft, erin, http.StatusForbidden, "forbidden")

	rec := send(s, http.MethodPost, path, draft, frank)
	set := decode[EgressSet](t, rec)
	if rec.Code != http.StatusCreated || set.Id != "python-docs" || set.Owner == nil || set.Owner.Name != "Carol Clark" ||
		set.ReviewDue.String() != "2027-06-30" || len(set.Domains) != 2 || set.Version != 1 {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("the same id", http.MethodPost, path, draft, carol, http.StatusConflict, "id_taken")
	expect("a bad domain", http.MethodPost, path, `{"id":"other","name":"Other","domains":["10.0.0.1"],"owner":"`+carolID+`","review_due":"2027-06-30"}`, carol, http.StatusUnprocessableEntity, "invalid")

	list := decode[ListEgressSets200JSONResponse](t, send(s, http.MethodGet, path, "", erin))
	if len(list.Sets) != 1 || list.Sets[0].Id != "python-docs" {
		t.Errorf("an auditor lists %+v", list)
	}

	change := `{"name":"Python docs","domains":["docs.python.org"],"owner":"` + carolID + `","review_due":"2027-12-31","version":1}`
	rec = send(s, http.MethodPut, path+"/python-docs", change, carol)
	if got := decode[EgressSet](t, rec); rec.Code != http.StatusOK || got.Version != 2 || len(got.Domains) != 1 {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/python-docs", change, carol, http.StatusConflict, "stale")
	expect("a missing set", http.MethodGet, path+"/missing", "", erin, http.StatusNotFound, "not_found")

	if _, err := pool.Exec(t.Context(), `INSERT INTO policies (name, kind, fields) VALUES ('Py', 'grant', '{"network.egress_sets": ["python-docs"]}')`); err != nil {
		t.Fatal(err)
	}
	expect("a set a policy names", http.MethodDelete, path+"/python-docs", "", carol, http.StatusConflict, "in_use")
	if _, err := pool.Exec(t.Context(), `DELETE FROM policies WHERE name = 'Py'`); err != nil {
		t.Fatal(err)
	}
	expect("delete", http.MethodDelete, path+"/python-docs", "", carol, http.StatusNoContent, "")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'egress_set.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "egress_set.create,egress_set.change,egress_set.delete" {
		t.Errorf("audited %q", actions)
	}
}

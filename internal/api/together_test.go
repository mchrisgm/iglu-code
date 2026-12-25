package api

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/ops"
)

func TestOperationsRecordedTogetherAreUngovernedChanges(t *testing.T) {
	changing := changingOperations(t)
	for name := range recordedTogether {
		if _, ok := changing[name]; !ok {
			t.Errorf("recordedTogether names %s, which changes nothing", name)
		}
		if _, governed := governedOperations[name]; governed {
			t.Errorf("recordedTogether names %s, which change approval runs in one transaction already", name)
		}
	}
}

// Spec §21: everything is audited. So a change whose event cannot be written
// does not happen (D-971), whichever way it reaches the database.
func TestAChangeWhoseEventCannotBeWrittenIsUndone(t *testing.T) {
	s, pool := changeServer(t)
	s.ops = ops.New(pool)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "dave")
	dave := userID(t, pool, "Dave Diaz")

	run := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run(`CREATE FUNCTION no_events() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'the disk is full'; END $$`)
	run(`CREATE TRIGGER no_events BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION no_events()`)
	changes := []struct {
		name, method, target, body string
		made                       string
		approvers                  int
	}{
		{"an operation that only changes the database", http.MethodPost, "/api/admin/users/" + dave + "/suspend", "", `SELECT count(*) FROM users WHERE status = 'suspended'`, 1},
		{"one that asks elsewhere too", http.MethodPost, "/api/admin/freeze", `{"scope":"all","message":"Back soon","reason":"Upgrade"}`, `SELECT count(*) FROM ops_freezes`, 1},
		{"a step of the setup", http.MethodPut, "/api/admin/setup/steps/security", `{"state":"done"}`, `SELECT count(*) FROM setup_progress`, 1},
		{"an invitation, which looks the person up first", http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example"}`, `SELECT count(*) FROM pending_users`, 1},
		{"a governed change applied at once", http.MethodPost, "/api/admin/policies", `{"name":"First","kind":"grant","fields":{}}`, `SELECT count(*) FROM policies WHERE name = 'First'`, 1},
		{"a proposal", http.MethodPost, "/api/admin/policies", `{"name":"Second","kind":"grant","fields":{}}`, `SELECT count(*) FROM change_requests WHERE status = 'pending'`, 2},
	}
	approvers := 0
	s.changes.Approvers = func(context.Context) (int, error) { return approvers, nil }
	for _, c := range changes {
		approvers = c.approvers
		run(`ALTER TABLE audit_events ENABLE TRIGGER no_events`)
		if rec := propose(s, c.method, c.target, c.body, "A reason", carol); rec.Code != http.StatusInternalServerError || count(c.made) != 0 {
			t.Errorf("%s = %d %s, want 500 and nothing made", c.name, rec.Code, rec.Body)
		}
		run(`ALTER TABLE audit_events DISABLE TRIGGER no_events`)
		if rec := propose(s, c.method, c.target, c.body, "A reason", carol); rec.Code >= 300 || count(c.made) != 1 {
			t.Errorf("%s, once its event can be written = %d %s", c.name, rec.Code, rec.Body)
		}
	}
	run(`ALTER TABLE audit_events ENABLE TRIGGER no_events`)
	start := call(s, http.MethodGet, "/auth/login/microsoft")
	loc, _ := url.Parse(start.Header().Get("Location"))
	done := call(s, http.MethodGet, "/auth/callback/microsoft?code=nina&state="+url.QueryEscape(loc.Query().Get("state")), cookie(start, loginCookie))
	if cookie(done, sessionCookie) != nil || count(`SELECT count(*) FROM users WHERE display_name = 'Nina Nash'`) != 0 {
		t.Errorf("a sign-in without its event = %q, and it stayed", done.Header().Get("Location"))
	}

	for _, action := range []string{"user.suspend", "ops.freeze", "change_request.apply", "policy.create", "change_request.propose"} {
		if n := count(`SELECT count(*) FROM audit_events WHERE action = '` + action + `'`); n != 1 {
			t.Errorf("%d events of %s, want 1", n, action)
		}
	}
}

package api

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"testing"
)

func TestDataSourceCatalogueIsManagedByCatalogueAdmins(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // policy admin: manages the catalogues
	erin := signIn(t, s, "microsoft", "erin")   // auditor: reads, changes none
	dave := signIn(t, s, "microsoft", "dave")   // no role
	signIn(t, s, "microsoft", "carol")          // an owner must be an active person, and an approver
	signIn(t, s, "microsoft", "fiona")          // a second approver: no bootstrap mode
	const path = "/api/admin/data-sources"
	carol := userID(t, pool, "Carol Clark")
	draft := fmt.Sprintf(`{"slug":"trades-uat","name":"Trades UAT","type":"postgres","environment":"uat","classification":"confidential",
		"owners":[%q],"config":{"host":"trades-uat.db.firm.example","database":"trades","nfs_version":"4.2"},"auth_modes":["service","user_password"],
		"secrets":{"read":"trades-uat-ro"},"tags":["Market-Data"]}`, carol)

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no role", http.MethodGet, path, "", dave, http.StatusForbidden, "forbidden")
	expect("an auditor creates", http.MethodPost, path, draft, erin, http.StatusForbidden, "forbidden")

	// A new source waits for a second person (spec §8.1, §13.1)...
	if rec := propose(s, http.MethodPost, path, draft, "New UAT copy of trades", frank); rec.Code != http.StatusAccepted {
		t.Fatalf("with four-eyes on = %d %s", rec.Code, rec.Body)
	}
	// ...and, with four-eyes off, applies at once and is versioned.
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, path, draft, frank)
	made := decode[DataSource](t, rec)
	if rec.Code != http.StatusCreated || made.Version != 1 || !made.Enabled || !made.Discoverable || made.Config.Port == nil || *made.Config.Port != 5432 ||
		made.Config.NfsVersion != nil || len(made.Targets) != 1 || made.Targets[0].Host != "trades-uat.db.firm.example" || made.Tags[0] != "market-data" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, strings.Replace(strings.Replace(draft, "trades-uat.db.firm.example", "10.9.8.7", 1), `"trades-uat"`, `"other"`, 1), frank)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "config" {
		t.Errorf("an address outside the data networks = %d %s", rec.Code, rec.Body)
	}
	expect("the same slug", http.MethodPost, path, strings.Replace(draft, "Trades UAT", "Trades again", 1), frank, http.StatusConflict, "slug_taken")
	if list := decode[ListDataSources200JSONResponse](t, send(s, http.MethodGet, path, "", erin)); len(list.Sources) != 1 || list.Sources[0].People == nil ||
		(*list.Sources[0].People)[made.Owners[0].String()] == "" {
		t.Errorf("an auditor lists %+v", list)
	}
	if got := decode[DataSource](t, send(s, http.MethodGet, path+"/trades-uat", "", erin)); got.People == nil || len(*got.People) != len(made.Owners) {
		t.Errorf("an auditor reads %+v", got)
	}

	change := fmt.Sprintf(`{"name":"Trades UAT","type":"postgres","environment":"uat","classification":"restricted","owners":[%q],
		"config":{"host":"trades-uat.db.firm.example","database":"trades"},"auth_modes":["user_password"],"enabled":false,"version":1}`, carol)
	rec = send(s, http.MethodPut, path+"/trades-uat", change, frank)
	if got := decode[DataSource](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Enabled || got.Discoverable || got.Secrets.Read != nil {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPut, path+"/trades-uat", change, frank, http.StatusConflict, "stale")
	expect("a new type", http.MethodPut, path+"/trades-uat", strings.Replace(strings.Replace(change, "postgres", "mysql", 1), `"version":1`, `"version":2`, 1), frank, http.StatusUnprocessableEntity, "invalid")
	expect("a missing source", http.MethodGet, path+"/missing", "", erin, http.StatusNotFound, "not_found")
	if list := history(t, s, "/api/admin/history/data_source/trades-uat", frank); len(list) != 2 {
		t.Errorf("history = %+v", list)
	}
	expect("delete", http.MethodDelete, path+"/trades-uat", "", frank, http.StatusNoContent, "")
	expect("delete again", http.MethodDelete, path+"/trades-uat", "", frank, http.StatusNotFound, "not_found")

	var actions, details string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id), string_agg(details_json::text, ' ') FROM audit_events WHERE action LIKE 'data_source.%'`).Scan(&actions, &details); err != nil {
		t.Fatal(err)
	}
	if actions != "data_source.create,data_source.change,data_source.delete" || !strings.Contains(details, "trades-uat-ro") {
		t.Errorf("audited %q %s", actions, details)
	}
}

func TestATestConnectionRunsTheTypesHandshake(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.dataSources.Allowed = func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")} }
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() { // a Postgres that offers TLS
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.ReadFull(c, make([]byte, 8))
			_, _ = c.Write([]byte("S"))
			_ = c.Close()
		}
	}()
	src := fmt.Sprintf(`{"slug":"local","name":"Local","type":"postgres","environment":"dev","classification":"internal","owners":[%q],
		"config":{"host":"127.0.0.1","port":%d,"database":"x"},"auth_modes":["user_password"]}`, userID(t, pool, "Carol Clark"), l.Addr().(*net.TCPAddr).Port)
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", src, frank); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/data-sources/local/test", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("no role = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, "/api/admin/data-sources/local/test", "", frank)
	got := decode[TestDataSource200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(got.Results) != 1 || !got.Results[0].Ok || got.Results[0].Check != "Postgres SSLRequest" {
		t.Fatalf("test = %d %s", rec.Code, rec.Body)
	}
	// Signing in needs a service account: this source has none, so it is skipped, not failed.
	rec = send(s, http.MethodPost, "/api/admin/data-sources/local/test", `{"sign_in":true}`, frank)
	got = decode[TestDataSource200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || len(got.Results) != 2 || got.Results[1].Skipped == nil || !*got.Results[1].Skipped || got.Results[1].Ok {
		t.Fatalf("test with sign-in = %d %s", rec.Code, rec.Body)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'data_source.test' AND outcome = 'success'`).Scan(&n); err != nil || n != 2 {
		t.Errorf("audited %d (%v)", n, err)
	}
}

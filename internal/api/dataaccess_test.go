package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestADataRequestIsAskedForDecidedByTheOwnerAndShownAsAGrant(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // manages the catalogue
	dave := signIn(t, s, "microsoft", "dave")   // asks
	erin := signIn(t, s, "microsoft", "erin")   // neither owner nor manager
	owner := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")
	for _, q := range []string{
		`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`,
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('UAT data', 'grant',
			'{"data.data_access": [{"source": "env:uat", "mode": "read", "requires_approval": "owner", "max_grant_days": 30}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	src := fmt.Sprintf(`{"slug":"trades-uat","name":"Trades UAT","type":"postgres","environment":"uat","classification":"confidential",
		"owners":[%q],"config":{"host":"trades-uat.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-uat-ro"}}`,
		userID(t, pool, "Carol Clark"))
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", src, frank); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}

	mine := decode[ListMyDataSources200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources", "", dave))
	if len(mine.Sources) != 1 || len(mine.Sources[0].Options) != 1 || mine.Sources[0].Grant != nil || mine.Sources[0].Options[0].RequiresApproval != "owner" {
		t.Fatalf("before asking %+v", mine)
	}
	const ask = `{"source":"trades-uat","mode":"read","justification":"Reconcile the November trades"}`
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("no justification", http.MethodPost, "/api/data-access-requests", strings.Replace(ask, "Reconcile the November trades", " ", 1), dave, http.StatusUnprocessableEntity, "invalid")
	expect("more than the rule allows", http.MethodPost, "/api/data-access-requests", strings.Replace(ask, `"read"`, `"read_write"`, 1), dave, http.StatusUnprocessableEntity, "not_entitled")
	expect("a missing source", http.MethodPost, "/api/data-access-requests", strings.Replace(ask, "trades-uat", "nope", 1), dave, http.StatusNotFound, "not_found")

	rec := send(s, http.MethodPost, "/api/data-access-requests", ask, dave)
	r := decode[DataAccessRequest](t, rec)
	if rec.Code != http.StatusCreated || r.Status != "pending" || r.Days != 30 || r.Approval != "owner" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("asking twice", http.MethodPost, "/api/data-access-requests", ask, dave, http.StatusConflict, "pending")
	decision := "/api/data-access-requests/" + r.Id.String() + "/decision"
	if _, err := pool.Exec(t.Context(), `WITH g AS (INSERT INTO groups (name) VALUES ('Traders') RETURNING id)
		INSERT INTO group_members (group_id, user_id) SELECT g.id, $1 FROM g`, userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}
	// Whoever decides sees the requester's groups and what will apply (§8.4).
	queue := decode[ListDataAccessRequests200JSONResponse](t, send(s, http.MethodGet, "/api/data-access-requests", "", owner)).ToDecide
	if len(queue) != 1 || queue[0].Context == nil || !slices.Equal(queue[0].Context.Groups, []string{"Traders"}) || queue[0].Context.Conditions == nil || len(queue[0].Context.Igloos) != 0 {
		t.Errorf("what the owner sees: %+v", queue)
	}
	if mine := decode[ListDataAccessRequests200JSONResponse](t, send(s, http.MethodGet, "/api/data-access-requests", "", dave)).Mine; len(mine) != 1 || mine[0].Context != nil {
		t.Errorf("the requester's own list: %+v", mine)
	}
	expect("the requester decides", http.MethodPost, decision, `{"approve":true}`, dave, http.StatusForbidden, "forbidden")
	expect("someone else decides", http.MethodPost, decision, `{"approve":true}`, erin, http.StatusForbidden, "forbidden")

	lists := decode[ListDataAccessRequests200JSONResponse](t, send(s, http.MethodGet, "/api/data-access-requests", "", owner))
	if len(lists.ToDecide) != 1 || lists.ToDecide[0].Requester.Name != "Dave Diaz" {
		t.Fatalf("the owner's list %+v", lists)
	}
	rec = send(s, http.MethodPost, decision, `{"approve":true,"note":"Until month end"}`, owner)
	if got := decode[DataAccessRequest](t, rec); rec.Code != http.StatusOK || got.Status != "approved" {
		t.Fatalf("decision = %d %s", rec.Code, rec.Body)
	}
	expect("deciding again", http.MethodPost, decision, `{"approve":false}`, owner, http.StatusConflict, "decided")

	mine = decode[ListMyDataSources200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources", "", dave))
	if g := mine.Sources[0].Grant; g == nil || g.Mode != "read" || g.AuthMode != "service" || mine.Sources[0].PendingRequest != nil {
		t.Fatalf("after approval %+v", mine.Sources[0])
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'data_request.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "data_request.create,data_request.decide" {
		t.Errorf("audited %q", actions)
	}
	var told int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM notifications WHERE kind LIKE 'data_request.%'`).Scan(&told); err != nil {
		t.Fatal(err)
	}
	if told != 2 {
		t.Errorf("%d notices, want one to the owner and one to the requester", told)
	}
}

func TestOwnersSeeWhoHasAccessGrantDirectlyAndRevoke(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	dave := signIn(t, s, "microsoft", "dave")
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads policies
	owner := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona")
	for _, q := range []string{
		`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`,
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('UAT data', 'grant',
			'{"data.data_access": [{"source": "env:uat", "mode": "read"}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	carol, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	const src = `{"slug":"%s","name":"Trades %s","type":"postgres","environment":"%s","classification":"confidential","owner_can_grant":true,
		"owners":[%q],"config":{"host":"trades.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-ro"}}`
	for _, env := range []string{"uat", "prod"} {
		if rec := send(s, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(src, "trades-"+env, env, env, carol), frank); rec.Code != http.StatusCreated {
			t.Fatalf("source = %d %s", rec.Code, rec.Body)
		}
	}
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("someone with no part in it", http.MethodGet, "/api/data-sources/trades-uat/access", "", dave, http.StatusNotFound, "not_found")
	uat := decode[GetDataSourceAccess200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources/trades-uat/access", "", erin))
	if len(uat.People) < 5 || uat.People[0].Via != "rule" || uat.People[0].Rule.Policy != "UAT data" {
		t.Fatalf("UAT: everyone through the policy %+v", uat)
	}

	grant := fmt.Sprintf(`{"user_id":%q,"mode":"read","days":5,"reason":"Quarter-end reconciliation"}`, daveID)
	expect("a non-owner grants", http.MethodPost, "/api/data-sources/trades-prod/grants", grant, frank, http.StatusForbidden, "forbidden")
	expect("read-write on production", http.MethodPost, "/api/data-sources/trades-prod/grants", strings.Replace(grant, `"read"`, `"read_write"`, 1), owner, http.StatusUnprocessableEntity, "invalid")
	rec := send(s, http.MethodPost, "/api/data-sources/trades-prod/grants", grant, owner)
	g := decode[DataGrant](t, rec)
	if rec.Code != http.StatusCreated || g.Mode != "read" {
		t.Fatalf("grant = %d %s", rec.Code, rec.Body)
	}
	prod := decode[GetDataSourceAccess200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources/trades-prod/access", "", owner))
	if len(prod.People) != 1 || prod.People[0].Via != "owner_grant" || prod.People[0].Person.Name != "Dave Diaz" || prod.People[0].ApprovedBy[0].Name != "Carol Clark" {
		t.Fatalf("production: only the grant %+v", prod)
	}
	mine := decode[ListMyDataSources200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources", "", dave))
	if len(mine.Sources) != 2 || mine.Sources[0].Slug != "trades-prod" || mine.Sources[0].Grant == nil {
		t.Fatalf("Dave's sources %+v", mine)
	}

	// The data access report: the same holders across sources, with bytes.
	if _, err := pool.Exec(t.Context(), `INSERT INTO data_usage (igloo_id, user_id, source_id, hour, connections, bytes_up, bytes_down)
		SELECT gen_random_uuid(), $1, id, h, 1, 1000, 2000 FROM data_sources, unnest(ARRAY[now() - interval '1 day', now() - interval '40 days']) h
		WHERE slug = 'trades-prod'`, daveID); err != nil {
		t.Fatal(err)
	}
	expect("the report without data.report.read", http.MethodGet, "/api/admin/data-access-report", "", dave, http.StatusForbidden, "forbidden")
	type reportBody struct{ Rows []DataAccessReportRow }
	report := decode[reportBody](t, send(s, http.MethodGet, "/api/admin/data-access-report?environment=prod", "", erin))
	if rows := report.Rows; len(rows) != 1 || rows[0].Source.Slug != "trades-prod" || rows[0].Source.Owners[0].Name != "Carol Clark" ||
		rows[0].Holder.Via != "owner_grant" || rows[0].Holder.Bytes30d == nil || *rows[0].Holder.Bytes30d != 3000 {
		t.Fatalf("report = %+v", report)
	}
	if all := decode[reportBody](t, send(s, http.MethodGet, "/api/admin/data-access-report?owner="+carol, "", erin)); len(all.Rows) < 6 {
		t.Errorf("both of Carol's sources: %d rows", len(all.Rows))
	}
	csvRec := send(s, http.MethodGet, "/api/admin/data-access-report?environment=prod&format=csv", "", erin)
	if csvRec.Code != http.StatusOK || !strings.HasPrefix(csvRec.Header().Get("Content-Type"), "text/csv") ||
		!strings.HasPrefix(csvRec.Body.String(), "source,source_name,type,") || !strings.Contains(csvRec.Body.String(), "Dave Diaz,read,service,owner_grant") {
		t.Errorf("csv = %d %s %s", csvRec.Code, csvRec.Header(), csvRec.Body)
	}

	revoke := "/api/data-sources/trades-prod/grants/" + g.Id.String()
	expect("dave revokes", http.MethodDelete, revoke, "", dave, http.StatusForbidden, "forbidden")
	expect("the owner revokes", http.MethodDelete, revoke, "", owner, http.StatusNoContent, "")
	expect("revoked twice", http.MethodDelete, revoke, "", owner, http.StatusNotFound, "not_found")
	if prod := decode[GetDataSourceAccess200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources/trades-prod/access", "", owner)); len(prod.People) != 0 {
		t.Errorf("after revoking %+v", prod)
	}
	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'data_grant.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "data_grant.create,data_grant.revoke" {
		t.Errorf("audited %q", actions)
	}
}

// A data request is never routed to an approver across a barrier, and they
// cannot decide it (spec §5.9).
func TestADataRequestIsNotRoutedAcrossABarrier(t *testing.T) {
	s, pool := changeServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	owner := signIn(t, s, "microsoft", "carol")
	research, trading := twoGroups(t, pool)
	daveID, carolID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Carol Clark")
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, daveID, trading, carolID); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := pool.QueryRow(t.Context(), `WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id),
		g AS (INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, $1::uuid, 'a' FROM b UNION ALL SELECT id, $2::uuid, 'b' FROM b),
		d AS (INSERT INTO data_sources (slug, name, type, environment, classification, owner_user_ids, auth_modes_allowed, discoverable) VALUES ('trades-uat', 'Trades UAT', 'postgres', 'uat', 'confidential', ARRAY[$3::uuid], ARRAY['service'], true) RETURNING id)
		INSERT INTO data_access_requests (user_id, source_id, mode, auth_mode, justification, days, approval, rule_ref)
		SELECT $4, id, 'read', 'service', 'Reconcile', 7, 'owner', '{}' FROM d RETURNING id::text`, research, trading, carolID, daveID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if got := decode[ListDataAccessRequests200JSONResponse](t, send(s, http.MethodGet, "/api/data-access-requests", "", owner)); len(got.ToDecide) != 0 {
		t.Errorf("an owner across the barrier sees %+v", got.ToDecide)
	}
	if rec := send(s, http.MethodPost, "/api/data-access-requests/"+id+"/decision", `{"approve":true}`, owner); rec.Code != http.StatusForbidden {
		t.Errorf("deciding across the barrier = %d %s", rec.Code, rec.Body)
	}
	if got := decode[ListDataAccessRequests200JSONResponse](t, send(s, http.MethodGet, "/api/data-access-requests", "", dave)); len(got.Mine) != 1 || got.Mine[0].Status != "pending" {
		t.Errorf("the requester's list %+v", got.Mine)
	}
}

func TestDisablingASourceTellsItsOwnersAndWhoHasItAttached(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	const src = `{"slug":"trades-uat","name":"Trades UAT","type":"postgres","environment":"uat","classification":"confidential",
		"owners":[%q],"config":{"host":"trades.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-ro"}%s}`
	owner := userID(t, pool, "Carol Clark")
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(src, owner, ""), frank); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}
	// Dave's stopped igloo has it attached.
	daveID := userID(t, pool, "Dave Diaz")
	for _, q := range []string{
		`INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)`,
		`INSERT INTO igloos (owner_id, name, status, template_id, template_version) VALUES ('` + daveID + `', 'work', 'stopped', 'base', '1')`,
		`INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	rec := send(s, http.MethodPut, "/api/admin/data-sources/trades-uat", fmt.Sprintf(src, owner, `,"enabled":false,"version":1`), frank)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body)
	}
	for name, who := range map[string]*http.Cookie{"the owner": carol, "who has it attached": dave} {
		if got := send(s, http.MethodGet, "/api/notifications", "", who).Body.String(); !strings.Contains(got, "Trades UAT has been disabled") {
			t.Errorf("%s was not told: %s", name, got)
		}
	}
}

func TestADiscoverableSourceNoRuleGivesIsAskedForAndTheGrantStandsOnItsOwn(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank")
	dave := signIn(t, s, "microsoft", "dave")
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	const src = `{"slug":"%s","name":"%s","type":"postgres","environment":"uat","classification":"internal","discoverable":%t,
		"owners":[%q],"config":{"host":"trades.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-ro"}}`
	owner := userID(t, pool, "Carol Clark")
	for slug, open := range map[string]bool{"open": true, "hidden": false} {
		if rec := send(s, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(src, slug, slug, open, owner), frank); rec.Code != http.StatusCreated {
			t.Fatalf("source = %d %s", rec.Code, rec.Body)
		}
	}
	mine := func() []MyDataSource {
		return decode[ListMyDataSources200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources", "", dave)).Sources
	}
	if got := mine(); len(got) != 1 || got[0].Slug != "open" || len(got[0].Options) == 0 || got[0].Options[0].RequiresApproval != "owner" {
		t.Fatalf("before asking %+v", got)
	}
	if rec := send(s, http.MethodPost, "/api/data-access-requests", `{"source":"hidden","mode":"read","justification":"x"}`, dave); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("asking for a hidden source = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, "/api/data-access-requests", `{"source":"open","mode":"read","justification":"Month end"}`, dave)
	if rec.Code != http.StatusCreated {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	r := decode[DataAccessRequest](t, rec)
	if rec := send(s, http.MethodPost, "/api/data-access-requests/"+r.Id.String()+"/decision", `{"approve":true}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE data_sources SET discoverable = false WHERE slug = 'open'`); err != nil {
		t.Fatal(err)
	}
	if got := mine(); len(got) != 1 || got[0].Grant == nil || got[0].Grant.Mode != "read" {
		t.Errorf("after approval, unlisted %+v", got)
	}
}

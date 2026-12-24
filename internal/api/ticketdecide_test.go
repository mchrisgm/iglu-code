package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// clocked moves the ticketing clock on by late, and does what is due then.
type clocked struct {
	*Server
	late time.Duration
}

func ticketClock(s *Server) *clocked {
	c := &clocked{Server: s}
	s.tickets.Now = func() time.Time { return time.Now().Add(c.late) }
	s.tickets.Decide = s.DecideByTicket
	s.notify.InTicket = s.tickets.Decides
	return c
}

func (c *clocked) pass(t *testing.T, later time.Duration) {
	t.Helper()
	c.late += later
	if err := c.tickets.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func one(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var out string
	if err := pool.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

// ticketOf is the number of a request's ticket.
func ticketOf(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	return one(t, pool, `SELECT number FROM ticket_links WHERE object_id = $1`, id)
}

// Every kind of request is decided by its ticket alone when an admin says so
// (spec §13.5): the pages refuse, nobody is asked, and Iglu does what the
// ticket says.
func TestATicketDecidesForEveryKindOfRequest(t *testing.T) {
	s, fake, pool := ticketServer(t)
	clock := ticketClock(s)
	carol := signIn(t, s, "microsoft", "carol") // alone, so that the mappings apply at once
	kinds := []string{"access_request", "data_access_request", "download_request", "barrier_crossing", "change_request", "transfer", "template_publish"}
	for _, kind := range kinds {
		ticketsFor(t, s, carol, kind, "ticket")
	}
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	alpha, quants := teamIgloo(t, s, pool)
	s.igloos.Notices = s.notify
	if rec := send(s, http.MethodPost, "/api/igloos/"+alpha+"/publish-template", `{"name":"quant-base","group":"`+quants+`","groups":["`+quants+`"]}`, alice); rec.Code != http.StatusAccepted {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	packed(t, pool)
	kept := s.igloos
	a := askEverything(t, s, pool)
	s.igloos = kept // the one with groups
	run(t, pool, `INSERT INTO igloos (owner_id, name, status, template_id, template_version, settings_json) SELECT id, 'beta', 'archived', 'base', '1', '{}' FROM users WHERE display_name = 'Alice Adams'`)
	run(t, pool, `INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d WHERE i.name = 'beta'`)
	run(t, pool, `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Transfers', 'grant', '{"features.transfer": "approval"}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	ids := map[string]string{
		"access_request":      one(t, pool, `SELECT id::text FROM access_requests`),
		"data_access_request": one(t, pool, `SELECT id::text FROM data_access_requests`),
		"download_request":    one(t, pool, `SELECT id::text FROM download_requests`),
		"barrier_crossing":    one(t, pool, `SELECT id::text FROM barrier_crossings`),
		"change_request":      one(t, pool, `SELECT id::text FROM change_requests WHERE status = 'pending'`),
		"transfer": one(t, pool, `INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, expires_at)
			SELECT i.id, i.owner_id, u.id, i.owner_id, now() + interval '1 day' FROM igloos i, users u WHERE i.name = 'beta' AND u.display_name = 'Dave Diaz' RETURNING id::text`),
		"template_publish": one(t, pool, `SELECT id::text FROM template_publishes`),
	}
	clock.pass(t, 0)
	if got := len(fake.Tickets()); got != len(kinds) {
		t.Fatalf("%d tickets were made", got)
	}

	for name, tt := range map[string]struct {
		method, path, body string
		who                *http.Cookie
	}{
		"access_request":         {http.MethodPost, "/api/access-requests/" + ids["access_request"] + "/decision", `{"approve":true}`, a.jane},
		"data_access_request":    {http.MethodPost, "/api/data-access-requests/" + ids["data_access_request"] + "/decision", `{"approve":true}`, a.erin},
		"download_request":       {http.MethodPost, "/api/downloads/" + ids["download_request"] + "/decision", `{"approve":true}`, a.dave},
		"barrier_crossing":       {http.MethodPost, "/api/admin/barrier-crossings/" + ids["barrier_crossing"] + "/approve", `{}`, a.quinn},
		"change_request":         {http.MethodPost, "/api/admin/change-requests/" + ids["change_request"] + "/approve", `{}`, a.fiona},
		"change_request, reject": {http.MethodPost, "/api/admin/change-requests/" + ids["change_request"] + "/reject", `{"comment":"No"}`, a.fiona},
		"transfer":               {http.MethodPost, "/api/transfers/" + ids["transfer"] + "/accept", "", a.dave},
		"template_publish":       {http.MethodPost, "/api/template-publishes/" + ids["template_publish"] + "/decision", `{"approve":true}`, a.dave},
	} {
		kind, _, _ := strings.Cut(name, ",")
		rec := send(s, tt.method, tt.path, tt.body, tt.who)
		if e := decode[Error](t, rec); rec.Code != http.StatusConflict || e.Error != "decided_in_ticket" || !strings.Contains(e.Message, ticketOf(t, pool, ids[kind])) {
			t.Errorf("%s in Iglu = %d %s", name, rec.Code, rec.Body)
		}
	}
	for name, who := range map[string]*http.Cookie{"Erin": a.erin, "Quinn": a.quinn, "Fiona": a.fiona, "Jane": a.jane, "Carol": carol} {
		if got := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", who)).Approvals; len(got) != 0 {
			t.Errorf("%s is still asked for %+v", name, got)
		}
	}
	// Dave can say no to the igloo, and to nothing else.
	if got := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", a.dave)).Approvals; len(got) != 1 || got[0].Kind != ApprovalKindTransfer {
		t.Errorf("Dave is asked for %+v", got)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM notifications WHERE kind LIKE '%pending'`); n != "0" {
		t.Errorf("%s people were asked to decide in Iglu", n)
	}

	// Lucy is in Iglu, and is nobody's requester.
	signIn(t, s, "microsoft", "lucy")
	lucy := ticketing.Person{Name: "Lucy", Logins: []string{one(t, pool, `SELECT login FROM identities i JOIN users u ON u.id = i.user_id WHERE u.display_name LIKE 'Lucy%'`)}}
	for _, kind := range kinds {
		by := lucy
		if kind == "data_access_request" || kind == "download_request" || kind == "transfer" {
			by = ticketing.Person{Name: "Alex Smith", Logins: []string{"alex@partner.example"}}
		}
		if err := fake.Decide(ticketOf(t, pool, ids[kind]), by, "approved"); err != nil {
			t.Fatal(err)
		}
	}
	clock.pass(t, 3*time.Minute)
	lucyID := userID(t, pool, one(t, pool, `SELECT display_name FROM users WHERE display_name LIKE 'Lucy%'`))
	for kind, tt := range map[string][2]string{
		"access_request":      {`SELECT r.status || g.field || (r.decided_by = g.granted_by) || r.decided_by FROM access_requests r JOIN grants g ON g.request_id = r.id WHERE r.id = $1`, "approvedigloos.corestrue" + lucyID},
		"data_access_request": {`SELECT r.status || cardinality(g.approved_by) || coalesce(r.owner_decided_by::text, ' nobody') FROM data_access_requests r JOIN data_access_grants g ON g.request_id = r.id WHERE r.id = $1`, "approved0 nobody"},
		"download_request":    {`SELECT status || (SELECT count(*) FROM download_decisions) FROM download_requests WHERE id = $1`, "approved0"},
		"barrier_crossing":    {`SELECT status || approved_by FROM barrier_crossings WHERE id = $1`, "approved" + lucyID},
		"change_request":      {`SELECT status || decided_by || (SELECT count(*) FROM policies WHERE name = 'Developers') FROM change_requests WHERE id = $1`, "applied" + lucyID + "1"},
		"transfer":            {`SELECT o.status || u.display_name FROM transfer_offers o JOIN igloos i ON i.id = o.igloo_id JOIN users u ON u.id = i.owner_id WHERE o.id = $1`, "acceptedDave Diaz"},
		"template_publish":    {`SELECT p.status || t.status || g.decided_by FROM template_publishes p JOIN template_publish_groups g ON g.publish_id = p.id JOIN templates t ON t.id = p.template_id WHERE p.id = $1`, "publishedcurrent" + lucyID},
	} {
		if got := one(t, pool, tt[0], ids[kind]); got != tt[1] {
			t.Errorf("%s ended as %q, want %q", kind, got, tt[1])
		}
	}
	if got := one(t, pool, `SELECT coalesce(string_agg(object_type || ': ' || problem || last_error, '; '), '') FROM ticket_links WHERE problem || last_error <> ''`); got != "" {
		t.Errorf("tickets with a problem: %s", got)
	}
	d := auditDetails(t, pool, "access_request.decide")
	if d["source"] != "ticket" || d["client"] != ticketOf(t, pool, ids["access_request"]) {
		t.Errorf("the audit log has %v", d)
	}
	mine := decode[ListMyAccessRequests200JSONResponse](t, call(s, http.MethodGet, "/api/me/access-requests", a.bob)).Requests[0]
	if mine.Status != "approved" || mine.Ticket == nil || mine.Ticket.Decides || *mine.Ticket.Decision != "approved" || !strings.HasPrefix(*mine.Ticket.DecidedBy, "Lucy") {
		t.Errorf("Bob sees %+v with %+v", mine, mine.Ticket)
	}
}

// Mapped to "either", the first decision counts, wherever it is made.
func TestTheFirstDecisionCounts(t *testing.T) {
	s, fake, pool := ticketServer(t)
	clock := ticketClock(s)
	carol := signIn(t, s, "microsoft", "carol")
	ticketsFor(t, s, carol, "access_request", "either")
	jane, bob := signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "bob")
	ask := func(field string) (id string) {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"`+field+`","value":8,"justification":"Model training","days":3}`, bob)
		if rec.Code != http.StatusCreated {
			t.Fatalf("ask = %d %s", rec.Code, rec.Body)
		}
		clock.pass(t, 0)
		return one(t, pool, `SELECT id::text FROM access_requests WHERE field = $1`, field)
	}
	here, there := ask("igloos.cores"), ask("igloos.max_igloos")
	carolLogin := one(t, pool, `SELECT login FROM identities i JOIN users u ON u.id = i.user_id WHERE u.display_name LIKE 'Carol%'`)
	if rec := send(s, http.MethodPost, "/api/access-requests/"+here+"/decision", `{"approve":false,"note":"Not now"}`, jane); rec.Code != http.StatusOK {
		t.Fatalf("decide in Iglu = %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{here, there} {
		if err := fake.Decide(ticketOf(t, pool, id), ticketing.Person{Name: "Carol", Logins: []string{carolLogin}}, "approved"); err != nil {
			t.Fatal(err)
		}
	}
	clock.pass(t, 3*time.Minute)
	for id, want := range map[string]string{here: "denied", there: "approved"} {
		if got := one(t, pool, `SELECT status FROM access_requests WHERE id = $1`, id); got != want {
			t.Errorf("a request is %s, want %s", got, want)
		}
	}
	rec := send(s, http.MethodPost, "/api/access-requests/"+there+"/decision", `{"approve":false}`, jane)
	if rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "decided" {
		t.Errorf("deciding it again in Iglu = %d %s", rec.Code, rec.Body)
	}
}

// A transfer that its recipient accepted is decided, whatever its ticket says
// while the igloo is on its way.
func TestATicketDoesNotStopAnIglooOnItsWay(t *testing.T) {
	s, _, pool := ticketServer(t)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "dave")
	run(t, pool, `INSERT INTO igloos (owner_id, name, status, status_detail, template_id, template_version, settings_json)
		SELECT id, 'beta', 'saving', 'Being handed over to Dave Diaz', 'base', '1', '{}' FROM users WHERE display_name = 'Bob Brown'`)
	id := one(t, pool, `INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, expires_at)
		SELECT i.id, i.owner_id, u.id, i.owner_id, now() + interval '1 day' FROM igloos i, users u WHERE i.name = 'beta' AND u.display_name = 'Dave Diaz' RETURNING id::text`)
	no := ticketing.Decision{Kind: ticketing.Transfer, ID: id, Name: "Alex Smith", Ticket: "REQ1"}
	var p *ticketing.Problem
	if err := s.DecideByTicket(t.Context(), no); !errors.As(err, &p) || p.Code != "decided" || one(t, pool, `SELECT status FROM transfer_offers`) != "open" {
		t.Errorf("on its way: %v, and the offer is %s", err, one(t, pool, `SELECT status FROM transfer_offers`))
	}
	run(t, pool, `UPDATE igloos SET status = 'stopped', status_detail = ''`) // it did not get there
	if err := s.DecideByTicket(t.Context(), no); err != nil || one(t, pool, `SELECT status FROM transfer_offers`) != "declined" {
		t.Errorf("back with its owner: %v, and the offer is %s", err, one(t, pool, `SELECT status FROM transfer_offers`))
	}
}

// Who decides in a ticket must be on the requester's side of a barrier, and
// must not gain from a change they approve.
func TestWhatRulesOutAnApproverRulesThemOutInTickets(t *testing.T) {
	s, _, pool := ticketServer(t)
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "pete")
	bob, pete := userID(t, pool, "Bob Brown"), userID(t, pool, "Pete Park")
	research, trading := twoGroups(t, pool)
	run(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, bob, trading, pete)
	if _, err := s.barriers.Create(t.Context(), barriers.Draft{Name: "Research and Trading", Mode: "block", Owner: bob, Enabled: true, SideA: []string{research}, SideB: []string{trading}}); err != nil {
		t.Fatal(err)
	}
	id := one(t, pool, `INSERT INTO access_requests (user_id, field, value, justification, days) VALUES ($1, 'igloos.cores', '8', 'Why', 3) RETURNING id::text`, bob)
	err := s.DecideByTicket(t.Context(), ticketing.Decision{Kind: ticketing.AccessRequest, ID: id, Approve: true, UserID: pete, Name: "Pete Park", Ticket: "REQ1", Parties: []string{bob}})
	var p *ticketing.Problem
	if !errors.As(err, &p) || p.Code != "barrier" || one(t, pool, `SELECT status FROM access_requests`) != "pending" {
		t.Errorf("across a barrier: %v", err)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM audit_events WHERE action = 'barrier.blocked' AND actor_user_id = $1`, pete); n != "1" {
		t.Errorf("the audit log has %s attempts", n)
	}

	change := one(t, pool, `INSERT INTO change_requests (author_id, author_provider, kind, operation, method, path, status, mode, reason, expires_at, body)
		VALUES ($1, 'microsoft', 'role_assignment', 'CreateRoleAssignment', 'POST', '/api/admin/role-assignments', 'pending', 'four_eyes', 'Why', now() + interval '1 day',
			jsonb_build_object('principal_type', 'user', 'principal_id', $2::text, 'role_id', (SELECT id FROM roles WHERE name = 'helpdesk'), 'scope', '{"type":"global"}'::jsonb)) RETURNING id::text`, bob, pete)
	run(t, pool, `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'user', $1 FROM roles WHERE name = 'admin'`, bob)
	run(t, pool, `UPDATE barriers SET enabled = false`)
	err = s.DecideByTicket(t.Context(), ticketing.Decision{Kind: ticketing.ChangeRequest, ID: change, Approve: true, UserID: pete, Name: "Pete Park", Ticket: "CHG1", Parties: []string{bob}})
	if !errors.As(err, &p) || p.Code != "own_change" {
		t.Errorf("a role for the approver: %v", err)
	}
}

func TestTicketingWebhooksProveThemselves(t *testing.T) {
	s, fake, pool := ticketServer(t)
	clock := ticketClock(s)
	carol, bob := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "bob")
	hook := func(path, body string, headers ...string) int {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Host = "iglu.firm.example"
		req.RemoteAddr = "203.0.113.9:4711"
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec.Code
	}
	const now, jira, header = "/webhooks/servicenow", "/webhooks/jira", "X-Iglu-Webhook-Secret"
	if got := hook(now, `{}`, header, "hook"); got != http.StatusNotFound {
		t.Errorf("a webhook nobody set up = %d", got)
	}
	secrets := s.tickets.Secrets
	s.tickets.Secrets = func(ctx context.Context, name string) (string, error) {
		if name == "hooks" {
			return "hook", nil
		}
		return secrets(ctx, name)
	}
	ticketsFor(t, s, carol, "access_request", "ticket")
	if rec := send(s, http.MethodPatch, ticketPath+"/servicenow", `{"name":"ServiceNow","base_url":"https://firm.service-now.example","auth":"oauth","username":"iglu",
		"secret_ref":"ticketing-secret","webhook_secret_ref":"hooks","webhook_ips":["203.0.113.0/24"],"enabled":true,"version":1}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, ticketPath, `{"id":"jira","provider":"jira_cloud","name":"Jira","base_url":"https://firm.atlassian.example","auth":"basic","username":"iglu@firm.example",
		"secret_ref":"ticketing-secret","webhook_secret_ref":"hooks","enabled":true}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect Jira = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"Model training","days":3}`, bob); rec.Code != http.StatusCreated {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	clock.pass(t, 0)
	made := fake.Tickets()[0]
	if err := fake.Decide(made.Number, ticketing.Person{Name: "Alex", Logins: []string{"alex@partner.example"}}, "approved"); err != nil {
		t.Fatal(err)
	}
	event := `{"webhookEvent":"jira:issue_updated","issue":{"id":"10001","key":"OPS-1"}}`
	mac := hmac.New(sha256.New, []byte("hook"))
	mac.Write([]byte(event))
	signature := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	for name, tt := range map[string]struct{ got, want int }{
		"ServiceNow with another secret": {hook(now, `{"number":"`+made.Number+`"}`, header, "guess"), http.StatusUnauthorized},
		"ServiceNow without a secret":    {hook(now, `{"number":"`+made.Number+`"}`), http.StatusUnauthorized},
		"ServiceNow without a record":    {hook(now, `{}`, header, "hook"), http.StatusBadRequest},
		"Jira":                           {hook(jira, event, "X-Hub-Signature", signature), http.StatusAccepted},
		"Jira, another event":            {hook(jira, event+" ", "X-Hub-Signature", signature), http.StatusUnauthorized},
		"Jira without a signature":       {hook(jira, event), http.StatusUnauthorized},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", name, tt.got, tt.want)
		}
	}
	clock.pass(t, 0)
	if got := one(t, pool, `SELECT status FROM access_requests`); got != "pending" {
		t.Errorf("before the right webhook the request is %s", got)
	}
	if got := hook(now, `{"number":"`+made.Number+`","approval":"rejected"}`, header, "hook"); got != http.StatusAccepted {
		t.Errorf("ServiceNow = %d", got)
	}
	clock.pass(t, 0)
	if got := one(t, pool, `SELECT status FROM access_requests`); got != "approved" {
		t.Errorf("after it the request is %s", got)
	}
}

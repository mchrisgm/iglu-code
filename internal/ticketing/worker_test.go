package ticketing

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
)

// desk is a service with a connected ServiceNow, some people and a clock.
type desk struct {
	*Service
	fake  *Fake
	pool  *pgxpool.Pool
	audit *audit.Log
	late  time.Duration
	// Dave asks, Carol decides, Fiona is someone else.
	dave, carol, fiona string
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	s, fake, pool := newService(t)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	d := &desk{Service: s, fake: fake, pool: pool, audit: audit.New(pool, keys)}
	s.Audit = d.audit
	s.Now = func() time.Time { return time.Now().Add(d.late) }
	connect(t, s, "servicenow-oauth")
	d.dave, d.carol, d.fiona = d.person(t, "Dave Okafor", "dave@firm.example"), d.person(t, "Carol Danvers", "carol@firm.example"), d.person(t, "Fiona Berg", "fiona@firm.example")
	return d
}

func (d *desk) row(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var out string
	if err := d.pool.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (d *desk) run(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := d.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (d *desk) person(t *testing.T, name, email string) string {
	t.Helper()
	return d.row(t, `INSERT INTO users (display_name, email) VALUES ($1, $2) RETURNING id::text`, name, email)
}

func (d *desk) put(t *testing.T, m Mapping) {
	t.Helper()
	is, err := d.Mapping(t.Context(), m.Kind)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = is.Version
	if _, err := d.PutMapping(t.Context(), m); err != nil {
		t.Fatal(err)
	}
}

// asks makes an access request of Dave's.
func (d *desk) asks(t *testing.T, field string) string {
	t.Helper()
	return d.row(t, `INSERT INTO access_requests (user_id, field, value, justification, days) VALUES ($1, $2, '8', 'The nightly risk model.', 30) RETURNING id::text`, d.dave, field)
}

func (d *desk) pass(t *testing.T) {
	t.Helper()
	if err := d.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// ticket is what a request shows of its ticket.
func (d *desk) ticket(t *testing.T, kind, id string) *Shown {
	t.Helper()
	of, err := d.Of(t.Context(), kind, id)
	if err != nil {
		t.Fatal(err)
	}
	return of[id]
}

func (d *desk) events(t *testing.T, action string) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = $1`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAMappedRequestBecomesATicketInTheBackground(t *testing.T) {
	d := newDesk(t)
	early := d.asks(t, "igloos.cores")
	d.pass(t)
	if got := d.ticket(t, AccessRequest, early); got != nil || len(d.fake.Tickets()) != 0 {
		t.Fatalf("nobody mapped it, and it has %+v", got)
	}

	d.put(t, nowMapping(AccessRequest))
	if got := d.ticket(t, AccessRequest, early); got == nil || !got.Pending || got.Provider != ServiceNow {
		t.Errorf("before the ticket is made the request shows %+v", got)
	}
	d.pass(t)
	d.pass(t)
	made := d.fake.Tickets()
	if len(made) != 1 {
		t.Fatalf("made %d tickets", len(made))
	}
	for field, want := range map[string]string{
		"short_description": "[Iglu] Access request: Cores per igloo: 8, for 30 days",
		"description":       "Dave Okafor (dave@firm.example): The nightly risk model.\n\nhttps://iglu.firm.example/requests",
		"category":          "Software",
	} {
		if got := made[0].Fields[field]; got != want {
			t.Errorf("%s is %q, want %q", field, got, want)
		}
	}
	got := d.ticket(t, AccessRequest, early)
	if got == nil || got.Pending || got.Number != made[0].Number || !strings.Contains(got.URL, made[0].ID) || !got.Decides || got.State != "Requested" || got.SyncedAt == nil {
		t.Errorf("the request shows %+v", got)
	}
	if d.events(t, "ticket.create") != 1 {
		t.Error("the ticket is not in the audit log once")
	}
}

func TestRequestsOutliveATicketingToolThatIsDown(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	d.fake.Down = true
	id := d.asks(t, "igloos.cores")
	for range 3 {
		d.pass(t)
	}
	if got := d.ticket(t, AccessRequest, id); got == nil || !got.Pending {
		t.Errorf("the request shows %+v", got)
	}
	queue, n, err := d.RetryQueue(t.Context())
	if err != nil || n != 1 || len(queue) != 1 || queue[0].Tries != 1 || !strings.Contains(queue[0].Error, "503") || queue[0].Kind != AccessRequest || queue[0].ConnectionName != "ServiceNow" {
		t.Fatalf("the retry queue is %+v, %d, %v", queue, n, err)
	}
	if wait := queue[0].NextAt.Sub(d.Now()); wait < 20*time.Second || wait > 40*time.Second {
		t.Errorf("the next try is in %s", wait)
	}
	d.late = time.Minute
	d.pass(t)
	if queue, _, _ = d.RetryQueue(t.Context()); queue[0].Tries != 2 || queue[0].NextAt.Sub(d.Now()) < 50*time.Second {
		t.Errorf("after the second try the queue is %+v", queue)
	}
	if d.events(t, "ticket.fail") != 1 {
		t.Error("a series of failures is not in the audit log once")
	}

	d.fake.Down = false
	d.pass(t)
	if len(d.fake.Tickets()) != 0 {
		t.Error("it did not wait for the next try")
	}
	if err := d.Retry(t.Context(), queue[0].ID); err != nil {
		t.Fatal(err)
	}
	d.pass(t)
	if _, n, _ = d.RetryQueue(t.Context()); n != 0 || len(d.fake.Tickets()) != 1 || d.ticket(t, AccessRequest, id).Pending {
		t.Errorf("tried again on demand: %d in the queue, %d tickets", n, len(d.fake.Tickets()))
	}
	err = d.Retry(t.Context(), id)
	problem(t, err, "not_found", "")
}

func TestABrokenConnectionHoldsUpNoOther(t *testing.T) {
	d := newDesk(t)
	broken := drafts["jira-cloud-basic"]
	broken.SecretRef = "gone"
	if _, err := d.CreateConnection(t.Context(), "jira", JiraCloud, broken); err != nil {
		t.Fatal(err)
	}
	d.put(t, nowMapping(AccessRequest))
	d.put(t, Mapping{Kind: ChangeRequest, CreateTicket: true, Connection: "jira", Target: "OPS", Category: "Task", ApprovalSource: InIglu, Fields: map[string]string{"summary": "{request.summary}"}})
	d.asks(t, "igloos.cores")
	d.changes(t, "policy", "four_eyes", "pending")
	d.pass(t)
	queue, _, err := d.RetryQueue(t.Context())
	if err != nil || len(d.fake.Tickets()) != 1 || len(queue) != 1 || queue[0].Connection != "jira" {
		t.Errorf("made %d tickets, the queue is %+v, %v", len(d.fake.Tickets()), queue, err)
	}
}

func (d *desk) changes(t *testing.T, kind, mode, status string) string {
	t.Helper()
	return d.row(t, `INSERT INTO change_requests (author_id, author_provider, kind, operation, method, path, status, mode, reason, target_id, expires_at, after_json)
		VALUES ($1, 'microsoft', $2, 'updateIt', 'PUT', '/x', $3, $4, 'A bigger disk.', 'p1', now() + interval '1 day', '{"name": "Developer-Standard"}') RETURNING id::text`, d.dave, kind, status, mode)
}

// loses passes a call on and loses the first answer to a create.
type loses struct {
	next http.RoundTripper
	done bool
}

func (l *loses) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := l.next.RoundTrip(r)
	if err == nil && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/table/sc_request") && !l.done {
		l.done = true
		return nil, context.DeadlineExceeded
	}
	return res, err
}

func TestALostAnswerMakesNoSecondTicket(t *testing.T) {
	d := newDesk(t)
	d.Client = &http.Client{Transport: &loses{next: d.fake}}
	d.put(t, nowMapping(AccessRequest))
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	d.late = time.Minute
	d.pass(t)
	if made := d.fake.Tickets(); len(made) != 1 || d.ticket(t, AccessRequest, id).Number != made[0].Number {
		t.Errorf("%d tickets, the request shows %+v", len(made), d.ticket(t, AccessRequest, id))
	}
}

func TestTheTicketOfAFinishedRequestIsClosed(t *testing.T) {
	d := newDesk(t)
	m := nowMapping(AccessRequest)
	m.ApprovalSource = InIglu
	d.put(t, m)
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	if d.ticket(t, AccessRequest, id).Decides {
		t.Error("the ticket decides, though Iglu should")
	}
	d.run(t, `UPDATE access_requests SET status = 'approved', decided_by = $2, decided_at = now(), note = 'For March only.' WHERE id = $1`, id, d.carol)
	d.pass(t)
	d.pass(t)
	made := d.fake.Tickets()[0]
	if len(made.Comments) != 1 || made.Comments[0] != "Approved in Iglu by Carol Danvers. For March only." {
		t.Errorf("the ticket's comments are %q", made.Comments)
	}
	if made.Fields["state"] != "3" || made.Fields["close_notes"] != "Approved by Carol Danvers. For March only." {
		t.Errorf("the ticket was left with %v", made.Fields)
	}
	if d.events(t, "ticket.close") != 1 {
		t.Error("closing it is not in the audit log once")
	}

	// Decided or taken back before a ticket was there.
	quick, gone := d.asks(t, "igloos.memory_mb"), d.asks(t, "igloos.disk_gb")
	d.run(t, `UPDATE access_requests SET status = 'denied', decided_by = $2, decided_at = now() WHERE id = $1`, quick, d.carol)
	d.run(t, `UPDATE access_requests SET status = 'withdrawn', decided_at = now() WHERE id = $1`, gone)
	d.pass(t)
	made = d.fake.Tickets()[len(d.fake.Tickets())-1]
	if len(d.fake.Tickets()) != 2 || made.Comments[0] != "Denied in Iglu by Carol Danvers." || made.Fields["state"] != "3" {
		t.Errorf("%d tickets, the last with %q", len(d.fake.Tickets()), made.Comments)
	}
	if d.ticket(t, AccessRequest, gone) != nil {
		t.Error("a request taken back at once waits for a ticket")
	}
}

func TestARequestTakenBackDuringAnOutageGetsNoTicket(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	d.fake.Down = true
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	d.run(t, `UPDATE access_requests SET status = 'withdrawn', decided_at = now() WHERE id = $1`, id)
	d.fake.Down, d.late = false, time.Minute
	d.pass(t)
	if len(d.fake.Tickets()) != 0 || d.ticket(t, AccessRequest, id) != nil {
		t.Errorf("%d tickets, the request shows %+v", len(d.fake.Tickets()), d.ticket(t, AccessRequest, id))
	}
}

// A ticket whose making Iglu did not hear of is closed with its request, not
// left waiting for an approver.
func TestATicketMadeForARequestTakenBackIsClosed(t *testing.T) {
	d := newDesk(t)
	d.Client = &http.Client{Transport: &loses{next: d.fake}}
	d.put(t, nowMapping(AccessRequest))
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	d.run(t, `UPDATE access_requests SET status = 'withdrawn', decided_at = now() WHERE id = $1`, id)
	d.late = time.Minute
	d.pass(t)
	made := d.fake.Tickets()
	if len(made) != 1 || len(made[0].Comments) != 1 || made[0].Comments[0] != "Withdrawn in Iglu." || made[0].Fields["state"] != "3" {
		t.Errorf("the tool has %+v", made)
	}
}

// Requests whose ticket was never made go where the mapping points now, and
// wait for no connection that is off.
func TestTicketsStillToBeMadeFollowTheMapping(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	d.fake.Down = true
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	version := 1
	turn := func(enabled bool) {
		t.Helper()
		c := drafts["servicenow-oauth"]
		c.Enabled = enabled
		if _, err := d.ChangeConnection(t.Context(), "servicenow-oauth", version, c); err != nil {
			t.Fatal(err)
		}
		version++
	}
	turn(false)
	d.pass(t)
	if _, n, err := d.RetryQueue(t.Context()); n != 0 || err != nil || d.ticket(t, AccessRequest, id) != nil {
		t.Errorf("with the connection off %d wait, %v, and the request shows %+v", n, err, d.ticket(t, AccessRequest, id))
	}
	turn(true)
	d.pass(t)
	d.fake.Down = false
	connect(t, d.Service, "jira-cloud-basic")
	d.put(t, Mapping{Kind: AccessRequest, CreateTicket: true, Connection: "jira-cloud-basic", Target: "OPS", Category: "Task", ApprovalSource: InIglu, Fields: map[string]string{"summary": "{request.summary}"}})
	d.pass(t)
	if got := d.ticket(t, AccessRequest, id); got == nil || got.Pending || got.Provider != JiraCloud || len(d.fake.Tickets()) != 1 {
		t.Errorf("mapped to Jira the request shows %+v", got)
	}
}

// A wrong address answers "not found" for every ticket. None is given up.
func TestAWrongAddressGivesUpNoTicket(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	d.Client = &http.Client{Transport: nowhere{}}
	d.late = 3 * time.Minute
	d.pass(t)
	if got := d.ticket(t, AccessRequest, id); got == nil || !got.Decides || got.Problem != "" {
		t.Errorf("at a wrong address the request shows %+v", got)
	}
	d.Client = &http.Client{Transport: d.fake}
	d.decides(t, d.lastTicket(t).Number, "Carol", "carol@firm.example", "approved")
	got := d.takes(t)
	d.late += 3 * time.Minute
	d.pass(t)
	if len(*got) != 1 {
		t.Errorf("at the right address Iglu took %+v", *got)
	}
}

type nowhere struct{}

func (nowhere) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{}, Body: http.NoBody, Request: r}, nil
}

func TestATicketThatIsGoneLeavesTheDecisionToIglu(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	id := d.asks(t, "igloos.cores")
	d.pass(t)
	d.run(t, `UPDATE ticket_links SET ticket_id = 'gone'`)
	d.late = 3 * time.Minute
	d.pass(t)
	got := d.ticket(t, AccessRequest, id)
	if got == nil || got.Decides || got.Problem == "" {
		t.Errorf("the request shows %+v", got)
	}
}

func TestEveryKindOfRequestHasATicketThatSaysWhatIsAsked(t *testing.T) {
	d := newDesk(t)
	igloo := d.row(t, `INSERT INTO igloos (owner_id, name) VALUES ($1, 'risk-models') RETURNING id::text`, d.dave)
	source := d.row(t, `INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable) VALUES ('trades', 'Trades PROD', 'postgres', 'prod', 'restricted', '{service}', true) RETURNING id::text`)
	barrier := d.row(t, `INSERT INTO barriers (name, mode) VALUES ('Research and Trading', 'block') RETURNING id::text`)
	group := d.row(t, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	want := map[string]string{
		DataAccessRequest: "Read access to Trades PROD, for 7 days | | Trades PROD | restricted | /requests",
		DownloadRequest:   "2 files (3 MB) from risk-models | risk-models | | | /approvals/downloads/ID",
		Transfer:          "risk-models, from Dave Okafor to Fiona Berg | risk-models | | | /?transfer=ID",
		ChangeRequest:     "Change a policy: Developer-Standard | | | | /admin/changes/ID",
		TeamTemplate:      "Quant base, for Quants | risk-models | | | /team-templates?publish=ID",
		BarrierCrossing:   "Research and Trading, for 5 days | | | | /admin/barriers",
	}
	ids := map[string]string{
		DataAccessRequest: d.row(t, `INSERT INTO data_access_requests (user_id, source_id, mode, auth_mode, justification, days, approval, rule_ref) VALUES ($1, $2, 'read', 'service', 'Why', 7, 'owner', '{}') RETURNING id::text`, d.dave, source),
		DownloadRequest: d.row(t, `INSERT INTO download_requests (igloo_id, igloo_name, requester_id, files, total_bytes, rules, expires_at, justification) VALUES ($2, 'risk-models', $1, '[{}, {}]', 3145728, '{}', now() + interval '1 day', 'Why') RETURNING id::text`,
			d.dave, igloo),
		Transfer: d.row(t, `INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, expires_at, message) VALUES ($1, $2, $3, $2, now() + interval '1 day', 'Why') RETURNING id::text`, igloo, d.dave, d.fiona),
		TeamTemplate: d.row(t, `INSERT INTO template_publishes (requested_by, igloo_name, template_id, next_version, name, keep_work, based_on_template_id, based_on_version, mode, status, version_note, scanned_at)
			VALUES ($1, 'risk-models', 'team-1', false, 'Quant base', false, 'ubuntu', '1', 'owner_approval', 'waiting', 'Why', now()) RETURNING id::text`, d.dave),
		BarrierCrossing: d.row(t, `INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, days) VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'Why', 5) RETURNING id::text`, barrier, d.dave, d.fiona),
		ChangeRequest:   d.changes(t, "policy", "four_eyes", "pending"),
	}
	d.run(t, `INSERT INTO template_publish_groups (publish_id, group_id) VALUES ($1, $2)`, ids[TeamTemplate], group)
	for kind := range want {
		m := nowMapping(kind)
		m.Fields = map[string]string{"short_description": "{request.summary} | {igloo.name} | {source.name} | {source.classification} | {link}", "u_id": "{request.id}", "u_who": "{requester.upn}"}
		d.put(t, m)
	}
	// These get none: a change to ticketing itself, and one nobody decides.
	d.changes(t, "ticket_mapping", "four_eyes", "pending")
	d.changes(t, "policy", "bootstrap", "applied")
	d.run(t, `INSERT INTO download_requests (igloo_id, igloo_name, requester_id, files, total_bytes, rules, expires_at, status, auto_approved) VALUES ($2, 'risk-models', $1, '[]', 1, '{}', now(), 'approved', true)`, d.dave, igloo)
	d.pass(t)
	made := map[string]string{}
	for _, x := range d.fake.Tickets() {
		if x.Fields["u_who"] != "dave@firm.example" {
			t.Errorf("a ticket is from %v", x.Fields["u_who"])
		}
		made[x.Fields["u_id"].(string)] = x.Fields["short_description"].(string)
	}
	if len(made) != len(want) {
		t.Errorf("made %d tickets, want %d", len(made), len(want))
	}
	for kind, text := range want {
		full := strings.Join(strings.Fields(strings.ReplaceAll(text, " /", " https://iglu.firm.example/")), " ")
		if got := strings.ReplaceAll(made[ids[kind]], ids[kind], "ID"); got != full {
			t.Errorf("%s: %q, want %q", kind, got, full)
		}
	}
}

// A problem report's ticket carries the diagnostics, and closing it closes the
// report (spec §13.5).
func TestAProblemReportsTicketHasItsDiagnosticsAndClosesIt(t *testing.T) {
	d := newDesk(t)
	connect(t, d.Service, "jira-cloud-basic")
	solved := map[string]string{}
	d.Solved = func(_ context.Context, report, ticket string) error {
		solved[report] = ticket
		d.run(t, `UPDATE problem_reports SET status = 'closed', closed_at = now() WHERE id = $1`, report)
		return nil
	}
	reports := func(igloo string) string {
		return d.row(t, `INSERT INTO problem_reports (user_id, igloo_name, diagnostics, description, status, sent_at) VALUES ($1, $2, 'Iglu 1.2.3', 'The terminal stops.', 'open', now()) RETURNING id::text`, d.dave, igloo)
	}
	for _, x := range []struct {
		m             Mapping
		closed, title string
		igloo         string
	}{
		{nowMapping(ProblemReport), "3", "[Iglu] Problem report: A problem in risk-models", "risk-models"},
		{Mapping{Kind: ProblemReport, CreateTicket: true, Connection: "jira-cloud-basic", Target: "HELP", Category: "Task", ClosedState: "Done",
			Fields: map[string]string{"summary": "[Iglu] {request.type}: {request.summary}"}}, "Done", "[Iglu] Problem report: A problem in Iglu", ""},
	} {
		x.m.ApprovalSource, x.m.StateField, x.m.ApprovedStates, x.m.RejectedStates = InIglu, "", nil, nil
		d.put(t, x.m)
		d.run(t, `INSERT INTO problem_reports (user_id, diagnostics) VALUES ($1, 'only a draft') ON CONFLICT DO NOTHING`, d.dave)
		id := reports(x.igloo)
		d.pass(t)
		made := d.fake.Tickets()
		last := made[len(made)-1]
		if title := fmt.Sprint(last.Fields["short_description"], last.Fields["summary"]); !strings.Contains(title, x.title) {
			t.Errorf("the ticket is called %q", title)
		}
		if len(last.Files) != 1 || last.Files[0].Name != "iglu-diagnostics.txt" || string(last.Files[0].Data) != "Iglu 1.2.3" {
			t.Fatalf("the ticket's files are %+v", last.Files)
		}
		if err := d.fake.Close(last.Number, x.closed); err != nil {
			t.Fatal(err)
		}
		d.late += 3 * time.Minute
		d.pass(t)
		d.late += time.Hour
		d.pass(t)
		if solved[id] != last.Number {
			t.Errorf("closing %s closed %v", last.Number, solved)
		}
		last = d.fake.Tickets()[len(made)-1]
		if len(last.Files) != 1 || len(last.Comments) != 0 {
			t.Errorf("afterwards Iglu wrote %q and %d files", last.Comments, len(last.Files))
		}
	}
	if n := len(d.fake.Tickets()); n != 2 {
		t.Errorf("%d tickets for two reports", n)
	}

	// One that helpdesk closes in Iglu closes its ticket.
	id := reports("risk-models")
	d.pass(t)
	d.run(t, `UPDATE problem_reports SET status = 'closed', closed_at = now(), closed_by = $2, closed_note = 'Restarted the terminal.' WHERE id = $1`, id, d.carol)
	d.pass(t)
	last := d.fake.Tickets()[2]
	if last.State != "Done" || len(last.Comments) != 1 || last.Comments[0] != "Closed in Iglu by Carol Danvers. Restarted the terminal." || solved[id] != "" {
		t.Errorf("the ticket is %s and says %q", last.State, last.Comments)
	}
}

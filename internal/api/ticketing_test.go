package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/problems"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

const (
	ticketPath = "/api/admin/integrations/ticketing"
	snow       = `{"id":"servicenow","provider":"servicenow","name":"ServiceNow","base_url":"https://firm.service-now.example","auth":"oauth","username":"iglu","secret_ref":"ticketing-secret","enabled":true}`
	toSnow     = `{"create_ticket":true,"connection":"servicenow","target":"sc_request","category":"access",
		"fields":{"short_description":"{request.type}: {request.summary}","description":"{request.justification}\n\n{link}"},
		"approval_source":"either","state_field":"approval","approved_states":["approved"],"rejected_states":["rejected"],"closed_state":"3","version":0}`
)

// ticketServer is a changeServer whose ticketing tools are the fake.
func ticketServer(t *testing.T) (*Server, *ticketing.Fake, *pgxpool.Pool) {
	t.Helper()
	s, pool := changeServer(t)
	fake := ticketing.NewFake("not-a-real-secret")
	s.tickets = ticketing.New(pool, origin, fake)
	s.tickets.Audit = s.audit
	s.problems = problems.New(pool, Version())
	s.tickets.Secrets = func(_ context.Context, name string) (string, error) {
		if name != "ticketing-secret" {
			return "", errors.New("no such secret")
		}
		return "not-a-real-secret", nil
	}
	return s, fake, pool
}

func TestAdminsConnectATicketingTool(t *testing.T) {
	s, fake, pool := ticketServer(t)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	dave := signIn(t, s, "microsoft", "dave")
	for name, who := range map[string]*http.Cookie{"an auditor": erin, "a person without a role": dave} {
		if rec := send(s, http.MethodPost, ticketPath, snow, who); rec.Code != http.StatusForbidden {
			t.Errorf("%s connects one: %d", name, rec.Code)
		}
		if rec := send(s, http.MethodPost, ticketPath+"/servicenow/test", "", who); rec.Code != http.StatusForbidden {
			t.Errorf("%s tests one: %d", name, rec.Code)
		}
	}
	if rec := send(s, http.MethodGet, ticketPath, "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("a person without a role lists them: %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated || decode[TicketConnection](t, rec).Version != 1 {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	rec := send(s, http.MethodPost, ticketPath, strings.NewReplacer(`"servicenow","provider"`, `"two","provider"`, "https:", "http:").Replace(snow), carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "base_url" {
		t.Errorf("a plain http address = %d %s", rec.Code, rec.Body)
	}

	rec = send(s, http.MethodPost, ticketPath+"/servicenow/test", "", carol)
	if got := decode[TestTicketConnection200JSONResponse](t, rec); rec.Code != http.StatusOK || !got.Ok || !strings.HasPrefix(got.Message, "Signed in as ") {
		t.Errorf("test = %d %s", rec.Code, rec.Body)
	}
	fake.Down = true
	rec = send(s, http.MethodPost, ticketPath+"/servicenow/test", "", carol)
	if got := decode[TestTicketConnection200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Ok || got.Message == "" {
		t.Errorf("test of one that is down = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, ticketPath+"/gone/test", "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("test of none = %d %s", rec.Code, rec.Body)
	}

	off := `{"name":"ServiceNow","base_url":"https://firm.service-now.example","auth":"oauth","username":"iglu","secret_ref":"ticketing-secret","enabled":false,"version":1}`
	if rec := send(s, http.MethodPatch, ticketPath+"/servicenow", off, carol); rec.Code != http.StatusOK || decode[TicketConnection](t, rec).Enabled {
		t.Errorf("turn off = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, ticketPath+"/servicenow", off, carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "stale" {
		t.Errorf("a stale version = %d %s", rec.Code, rec.Body)
	}
	if list := history(t, s, "/api/admin/history/ticket_integration/servicenow", carol); len(list) != 2 {
		t.Errorf("history = %+v", list)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/history/ticket_integration/servicenow/1/rollback", "", "Back on", carol); rec.Code != http.StatusOK {
		t.Errorf("roll back = %d %s", rec.Code, rec.Body)
	}
	if c, err := s.tickets.Connection(t.Context(), "servicenow"); err != nil || !c.Enabled {
		t.Errorf("rolled back to %+v %v", c, err)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action || ' ' || outcome, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'ticket_integration.%' AND outcome <> 'denied'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if want := "ticket_integration.create success,ticket_integration.test success,ticket_integration.test failure,ticket_integration.change success,ticket_integration.change success"; actions != want {
		t.Errorf("audited %q, want %q", actions, want)
	}
}

func TestAdminsChooseWhatARequestBecomes(t *testing.T) {
	s, _, _ := ticketServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	erin := signIn(t, s, "microsoft", "erin")
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	const mapping = ticketPath + "/mappings/access_request"
	if rec := send(s, http.MethodPut, mapping, toSnow, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor maps = %d", rec.Code)
	}
	list := decode[ListTicketMappings200JSONResponse](t, send(s, http.MethodGet, ticketPath+"/mappings", "", carol))
	if len(list.Mappings) != len(ticketing.Kinds) || list.Mappings[0].Version != 0 || list.Mappings[0].CreateTicket || len(list.Placeholders) == 0 {
		t.Errorf("before any mapping: %+v", list)
	}

	preview := strings.Replace(toSnow, `"create_ticket"`, `"kind":"access_request","create_ticket"`, 1)
	rec := send(s, http.MethodPost, ticketPath+"/mappings/preview", preview, carol)
	got := decode[TicketPreview](t, rec)
	if rec.Code != http.StatusOK || got.Connection != "ServiceNow" || got.Target != "sc_request" ||
		got.Fields["short_description"] != "Access request: Cores per igloo: 8, for 30 days" || !strings.Contains(got.DescriptionHtml, "<p>") {
		t.Errorf("preview = %d %s", rec.Code, rec.Body)
	}
	if m := decode[TicketMapping](t, send(s, http.MethodGet, mapping, "", carol)); m.Version != 0 {
		t.Errorf("a preview wrote %+v", m)
	}

	if rec := send(s, http.MethodPut, mapping, toSnow, carol); rec.Code != http.StatusOK || decode[TicketMapping](t, rec).Version != 1 {
		t.Fatalf("map = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, mapping, toSnow, carol); rec.Code != http.StatusConflict {
		t.Errorf("a stale version = %d %s", rec.Code, rec.Body)
	}
	bad := strings.Replace(toSnow, "{link}", "{password}", 1)
	rec = send(s, http.MethodPut, mapping, bad, carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "fields" {
		t.Errorf("an unknown placeholder = %d %s", rec.Code, rec.Body)
	}
	iglu := strings.NewReplacer(`"either"`, `"iglu"`, `"version":0`, `"version":1`).Replace(toSnow)
	if rec := send(s, http.MethodPut, mapping, iglu, carol); rec.Code != http.StatusOK {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/history/ticket_mapping/access_request/1/rollback", "", "Either again", carol); rec.Code != http.StatusOK {
		t.Errorf("roll back = %d %s", rec.Code, rec.Body)
	}
	if m, err := s.tickets.Mapping(t.Context(), ticketing.AccessRequest); err != nil || m.ApprovalSource != ticketing.Either || m.Version != 3 {
		t.Errorf("rolled back to %+v %v", m, err)
	}
}

// Who gets tickets and who decides is a security setting, so with four-eyes on
// it waits for a second person like every other.
func TestTicketingChangesWaitForASecondPerson(t *testing.T) {
	s, _, _ := ticketServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "fiona") // a second approver ends bootstrap mode
	rec := propose(s, http.MethodPost, ticketPath, snow, "Tickets for the helpdesk", carol)
	if cr := decode[proposed](t, rec).ChangeRequest; rec.Code != http.StatusAccepted || cr.Kind != "ticket_integration" {
		t.Errorf("propose = %d %s", rec.Code, rec.Body)
	}
	if all, err := s.tickets.Connections(t.Context()); err != nil || len(all) != 0 {
		t.Errorf("applied without a second person: %+v %v", all, err)
	}
}

func TestAnImportPutsBackTicketing(t *testing.T) {
	s, _, pool := ticketServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, ticketPath+"/mappings/access_request", toSnow, carol); rec.Code != http.StatusOK {
		t.Fatalf("map = %d %s", rec.Code, rec.Body)
	}
	for path, want := range map[string]string{
		"/api/admin/ticket-integrations/servicenow/export": "secret_ref: ticketing-secret",
		"/api/admin/ticket-mappings/access_request/export": "approval_source: either",
	} {
		if rec := send(s, http.MethodGet, path, "", carol); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s = %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodGet, "/api/admin/ticket-mappings/transfer/export", "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("a mapping nobody wrote exports = %d", rec.Code)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["ticket_integrations","ticket_mappings"]}`, carol).Body.Bytes()

	validate := func() (ImportValidation, map[string]ImportValidationObjectsAction) {
		v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
		got := map[string]ImportValidationObjectsAction{}
		for _, o := range v.Objects {
			got[o.Path] = o.Action
		}
		return v, got
	}
	load := func(v ImportValidation, body string) {
		t.Helper()
		if rec := send(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`",`+body+`}`, carol); rec.Code != http.StatusOK {
			t.Fatalf("import = %d %s", rec.Code, rec.Body)
		}
	}
	// Into an Iglu without either.
	if _, err := pool.Exec(t.Context(), `DELETE FROM ticket_mappings; DELETE FROM ticket_integrations`); err != nil {
		t.Fatal(err)
	}
	v, got := validate()
	if got["ticket-integrations/servicenow"] != "create" || got["ticket-mappings/access_request"] != "create" || len(v.Problems) != 0 {
		t.Fatalf("diff = %v, problems %v", got, v.Problems)
	}
	load(v, `"strategy":"overwrite"`)
	c, err := s.tickets.Connection(t.Context(), "servicenow")
	if err != nil || c.SecretRef != "ticketing-secret" || !c.Enabled {
		t.Errorf("the connection = %+v %v", c, err)
	}
	m, err := s.tickets.Mapping(t.Context(), ticketing.AccessRequest)
	if err != nil || m.ApprovalSource != ticketing.Either || m.Fields["description"] != "{request.justification}\n\n{link}" {
		t.Errorf("the mapping = %+v %v", m, err)
	}
	if v, got = validate(); got["ticket-integrations/servicenow"] != "unchanged" || got["ticket-mappings/access_request"] != "unchanged" {
		t.Errorf("after the import: %v", got)
	}

	// Over a mapping that has changed since.
	changed := strings.NewReplacer(`"either"`, `"iglu"`, `"version":0`, `"version":1`).Replace(toSnow)
	if rec := send(s, http.MethodPut, ticketPath+"/mappings/access_request", changed, carol); rec.Code != http.StatusOK {
		t.Fatalf("change = %d %s", rec.Code, rec.Body)
	}
	v, _ = validate()
	load(v, `"strategy":"overwrite","mirror":true`)
	if m, err := s.tickets.Mapping(t.Context(), ticketing.AccessRequest); err != nil || m.ApprovalSource != ticketing.Either {
		t.Errorf("the mapping after an overwrite = %+v %v", m, err)
	}

	// A connection's tickets are its tool's, so another tool under its id is refused.
	if _, err := pool.Exec(t.Context(), `UPDATE ticket_integrations SET provider = 'jira_dc'`); err != nil {
		t.Fatal(err)
	}
	if v, _ = validate(); len(v.Problems) != 1 || !strings.Contains(v.Problems[0], "servicenow") {
		b, _ := json.Marshal(v)
		t.Errorf("another tool under the same id: %s", b)
	}
}

// ticketsFor connects the fake ServiceNow and maps a kind of request to it.
func ticketsFor(t *testing.T, s *Server, admin *http.Cookie, kind, source string) {
	t.Helper()
	if rec := send(s, http.MethodPost, ticketPath, snow, admin); rec.Code != http.StatusCreated && rec.Code != http.StatusConflict {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, ticketPath+"/mappings/"+kind, strings.Replace(toSnow, `"either"`, `"`+source+`"`, 1), admin); rec.Code != http.StatusOK {
		t.Fatalf("map = %d %s", rec.Code, rec.Body)
	}
}

func TestARequestShowsItsTicketAndTheQueueWhatWaits(t *testing.T) {
	s, fake, _ := ticketServer(t)
	carol, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	ticketsFor(t, s, carol, "access_request", "iglu")
	fake.Down = true
	if rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"The risk model.","days":7}`, dave); rec.Code != http.StatusCreated {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	mine := func() *RequestTicket {
		rec := send(s, http.MethodGet, "/api/me/access-requests", "", dave)
		return decode[ListMyAccessRequests200JSONResponse](t, rec).Requests[0].Ticket
	}
	queue := func() ListTicketRetryQueue200JSONResponse {
		rec := send(s, http.MethodGet, ticketPath+"/retry-queue", "", carol)
		if rec.Code != http.StatusOK {
			t.Fatalf("queue = %d %s", rec.Code, rec.Body)
		}
		return decode[ListTicketRetryQueue200JSONResponse](t, rec)
	}
	if got := mine(); got == nil || !got.Pending || got.Provider != "servicenow" || got.Number != nil {
		t.Errorf("right after asking the request shows %+v", got)
	}
	if err := s.tickets.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	waiting := queue()
	if waiting.Total != 1 || len(waiting.Tickets) != 1 || waiting.Tickets[0].Tries != 1 || waiting.Tickets[0].Error == "" || waiting.Tickets[0].Kind != "access_request" {
		t.Fatalf("the queue is %+v", waiting)
	}
	retry := ticketPath + "/retry-queue/" + waiting.Tickets[0].Id.String() + "/retry"
	for _, path := range []string{ticketPath + "/retry-queue", retry} {
		method := map[bool]string{true: http.MethodPost, false: http.MethodGet}[path == retry]
		if rec := send(s, method, path, "", dave); rec.Code != http.StatusForbidden {
			t.Errorf("a person without a role: %s = %d", path, rec.Code)
		}
	}
	fake.Down = false
	if rec := send(s, http.MethodPost, retry, "", carol); rec.Code != http.StatusAccepted {
		t.Errorf("retry = %d %s", rec.Code, rec.Body)
	}
	if err := s.tickets.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := mine(); got == nil || got.Pending || *got.Number != fake.Tickets()[0].Number || got.Url == nil || got.Decides {
		t.Errorf("the request shows %+v", got)
	}
	if got := queue(); got.Total != 0 || len(got.Tickets) != 0 {
		t.Errorf("the queue is %+v", got)
	}
	if rec := send(s, http.MethodPost, strings.Replace(retry, waiting.Tickets[0].Id.String(), "00000000-0000-4000-8000-000000000000", 1), "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("retry of none = %d %s", rec.Code, rec.Body)
	}
}

// Emergency changes need the number of an open ServiceNow change once the
// setting says so (spec §13.5), apart from those that repair ticketing itself.
func TestEmergencyChangesNeedAChangeNumber(t *testing.T) {
	s, fake, pool := ticketServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	lucy := signIn(t, s, "microsoft", "lucy")
	draft := `{"name":"Hotfix","kind":"grant","fields":{}}`
	policies := "/api/admin/policies"
	run(t, pool, `INSERT INTO settings (key, value_json) VALUES ('change_requests.require_ticket_ref', 'true')`)
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	rec := propose(s, http.MethodPost, policies, draft, "", carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Error != "reason_required" || (*e.Details)["change_number"] != true {
		t.Errorf("the prompt does not learn that a number is needed: %d %s", rec.Code, rec.Body)
	}
	for name, number := range map[string]string{"none": "", "words": "the outage", "a query": "CHG0030001^ORactive=true", "one ServiceNow does not have": "CHG0099999", "a closed change": "CHG0030002"} {
		rec := emergency(s, http.MethodPost, policies, draft, "Outage", carol, number)
		if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Error != "change_number" {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
		}
	}
	fake.Down = true
	rec = emergency(s, http.MethodPost, policies, draft, "Outage", carol, "CHG0030001")
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Error != "change_number" || !strings.Contains(e.Message, "second approver") {
		t.Errorf("with ServiceNow down = %d %s", rec.Code, rec.Body)
	}
	repair := `{"name":"ServiceNow, new address","base_url":"https://firm2.service-now.example","auth":"oauth","username":"iglu","secret_ref":"ticketing-secret","enabled":true,"version":1}`
	if rec := emergency(s, http.MethodPatch, ticketPath+"/servicenow", repair, "It moved", carol); rec.Code != http.StatusOK {
		t.Errorf("repairing the connection meanwhile = %d %s", rec.Code, rec.Body)
	}
	fake.Down = false

	// Without an emergency no number is needed.
	if rec := propose(s, http.MethodPost, policies, draft, "Bigger igloos", carol); rec.Code != http.StatusAccepted {
		t.Errorf("a change for a second approver = %d %s", rec.Code, rec.Body)
	}
	if rec := emergency(s, http.MethodPost, policies, draft, "Outage", carol, " chg0030001 "); rec.Code != http.StatusCreated {
		t.Fatalf("with an open change = %d %s", rec.Code, rec.Body)
	}
	queue := decode[ListChangeRequests200JSONResponse](t, call(s, http.MethodGet, "/api/admin/change-requests?queue=review", lucy)).ChangeRequests
	if len(queue) != 3 || deref(queue[0].TicketRef) != "CHG0030001" || queue[1].TicketRef != nil {
		t.Errorf("review queue = %+v", queue)
	}
	if d := auditDetails(t, pool, "change_request.emergency"); d["change_number"] != "CHG0030001" {
		t.Errorf("the audit log has %v", d)
	}
}

// Spec §4.2: the invite message goes to the ticket the onboarding already has.
func TestAnInviteMessageGoesToAnOnboardingTicket(t *testing.T) {
	s, fake, pool := ticketServer(t)
	carol, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	rec := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example","welcome_note":"Welcome, Sam.","active_from":"2099-01-06"}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	path := "/api/admin/pending-users/" + decode[PendingUser](t, rec).Id.String()
	got := decode[PendingUser](t, send(s, http.MethodGet, path, "", carol))
	want := "Hello,\n\nYou have been set up on Iglu, the firm's development environment: " + origin + "\n\nSign in with your firm Microsoft account, sam@firm.example.\nYour access starts on 6 January 2099.\n\nWelcome, Sam."
	if got.InviteMessage == nil || *got.InviteMessage != want || deref(got.TakesTicket) {
		t.Errorf("without a ticketing tool: %q, takes a ticket %v", deref(got.InviteMessage), deref(got.TakesTicket))
	}
	hugo := decode[PendingUser](t, send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"hugo@contractor.example","github_login":"hugo-hale"}`, carol))
	hugo = decode[PendingUser](t, send(s, http.MethodGet, "/api/admin/pending-users/"+hugo.Id.String(), "", carol))
	if !strings.HasSuffix(deref(hugo.InviteMessage), "Sign in with GitHub as hugo-hale.") {
		t.Errorf("someone who signs in with GitHub gets %q", deref(hugo.InviteMessage))
	}
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	if got := decode[PendingUser](t, send(s, http.MethodGet, path, "", carol)); !deref(got.TakesTicket) {
		t.Error("a connected tool is not offered")
	}
	fake.Open(ticketing.ServiceNow, "sc_req_item", "RITM0010009")
	if rec := send(s, http.MethodPost, path+"/ticket", `{"number":"RITM0010009"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("a person without the permission = %d", rec.Code)
	}
	rec = send(s, http.MethodPost, path+"/ticket", `{"number":"RITM0010009"}`, carol)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"number":"RITM0010009"`) {
		t.Fatalf("attach = %d %s", rec.Code, rec.Body)
	}
	if kept := fake.Tickets()[0]; len(kept.Comments) != 1 || kept.Comments[0] != want {
		t.Errorf("the ticket holds %q", kept.Comments)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM audit_events WHERE action = 'pending_user.message_ticket' AND details_json->>'ticket' = 'RITM0010009' AND details_json::text NOT LIKE '%sam@%'`); n != "1" {
		t.Errorf("%s audit events", n)
	}
	rec = send(s, http.MethodPost, path+"/ticket", `{"number":"RITM0010010"}`, carol)
	if e := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || e.Details == nil || (*e.Details)["field"] != "number" {
		t.Errorf("a number nobody has = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path, "", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, path+"/ticket", `{"number":"RITM0010009"}`, carol); rec.Code != http.StatusConflict {
		t.Errorf("a revoked invitation = %d", rec.Code)
	}
}

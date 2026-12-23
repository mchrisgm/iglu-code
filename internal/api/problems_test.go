package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// longLogs is an agent whose log is long and holds a secret at its end.
type longLogs struct{ agentapi.Fake }

func (longLogs) LogStream(_ context.Context, unit string, _ time.Time, follow bool, fn func(agentapi.LogLine) error) error {
	if unit != "iglu-agent" || follow {
		return fmt.Errorf("asked for %s", unit)
	}
	for i := range 250 {
		msg := fmt.Sprintf("line %d", i)
		if i == 249 {
			msg = fmt.Sprintf("cloning https://dave:%s@github.com/firm/risk", "hunter2secret")
		}
		if err := fn(agentapi.LogLine{TS: time.Now(), Level: "INFO", Unit: unit, Msg: msg}); err != nil {
			return err
		}
	}
	return nil
}

// davesIgloo is a running igloo of Dave's with some history.
func davesIgloo(t *testing.T, s *Server, pool *pgxpool.Pool) string {
	t.Helper()
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return longLogs{} }
	id := one(t, pool, `INSERT INTO igloos (owner_id, name, status, ip, settings_json) SELECT id, 'risk-models', 'running', '10.77.0.9', '{"igloos.cores": 4}' FROM users WHERE display_name = 'Dave Diaz' RETURNING id::text`)
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	run(t, pool, `UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1`, id, sealed)
	run(t, pool, `INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES ($1, 'clone.failed', '{"repo":"firm/risk","error":"no access","output":"what the script printed"}')`, id)
	run(t, pool, `INSERT INTO egress_decisions (igloo_id, user_id, host, port, reason, minute, count)
			SELECT id, owner_id, x.host, 443, x.reason, now(), 3 FROM igloos, (VALUES ('pastebin.example', 'not_allowed'), ('pypi.org', '')) x(host, reason) WHERE id = $1`, id)
	return id
}

const problemPath = "/api/me/problem-reports"

func startProblem(t *testing.T, s *Server, igloo string, who *http.Cookie) ProblemReport {
	t.Helper()
	body := `{}`
	if igloo != "" {
		body = `{"igloo_id":"` + igloo + `"}`
	}
	rec := send(s, http.MethodPost, problemPath, body, who)
	if rec.Code != http.StatusCreated {
		t.Fatalf("start = %d %s", rec.Code, rec.Body)
	}
	return decode[ProblemReport](t, rec)
}

func TestAProblemReportShowsWhatItSends(t *testing.T) {
	s, _, pool := ticketServer(t)
	dave, jane := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane")
	id := davesIgloo(t, s, pool)
	r := startProblem(t, s, id, dave)
	if r.Status != "draft" || r.IglooName != "risk-models" || r.Diagnostics == nil {
		t.Fatalf("the draft is %+v", r)
	}
	for _, want := range []string{"risk-models", "running", "igloos.cores: 4", "clone.failed", "firm/risk", "no access", "pastebin.example:443", "not_allowed", "line 248", Version()} {
		if !strings.Contains(*r.Diagnostics, want) {
			t.Errorf("the diagnostics lack %q", want)
		}
	}
	for _, not := range []string{"hunter2secret", "what the script printed", "pypi.org", "line 49\n"} {
		if strings.Contains(*r.Diagnostics, not) {
			t.Errorf("the diagnostics hold %q", not)
		}
	}
	if t.Failed() {
		t.Log(*r.Diagnostics)
	}
	if rec := send(s, http.MethodPost, problemPath, `{"igloo_id":"`+id+`"}`, jane); rec.Code != http.StatusNotFound {
		t.Errorf("a report about someone else's igloo = %d %s", rec.Code, rec.Body)
	}
	to := func(id string) string { return problemPath + "/" + id + "/send" }
	if rec := send(s, http.MethodPost, to(r.Id.String()), `{"description":"It is mine now."}`, jane); rec.Code != http.StatusNotFound {
		t.Errorf("someone else sends the draft: %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, to(r.Id.String()), `{"description":"  "}`, dave); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a report without words = %d %s", rec.Code, rec.Body)
	}

	// A new draft takes the place of the one before, which can then not be sent.
	second := startProblem(t, s, "", dave)
	if second.IglooId != nil || strings.Contains(*second.Diagnostics, "risk-models") {
		t.Errorf("a report about no igloo is %+v", second)
	}
	if rec := send(s, http.MethodPost, to(r.Id.String()), `{"description":"The terminal stops."}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("sending a draft that was replaced = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, to(second.Id.String()), `{"description":" The page stays empty. "}`, dave)
	sent := decode[ProblemReport](t, rec)
	if rec.Code != http.StatusOK || sent.Status != "open" || sent.Description != "The page stays empty." {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, to(second.Id.String()), `{"description":"Again."}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("sending it twice = %d", rec.Code)
	}
	startProblem(t, s, id, dave) // a draft is not listed
	mine := decode[ListMyProblemReports200JSONResponse](t, send(s, http.MethodGet, problemPath, "", dave)).Reports
	if len(mine) != 1 || mine[0].Diagnostics != nil || mine[0].Id != second.Id {
		t.Errorf("Dave's reports are %+v", mine)
	}

	if _, err := pool.Exec(t.Context(), `INSERT INTO problem_reports (user_id, diagnostics, status, sent_at) SELECT id, '', 'open', now() FROM users, generate_series(1, 19) WHERE display_name = 'Dave Diaz'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, problemPath, `{}`, dave); rec.Code != http.StatusConflict {
		t.Errorf("a report beside 20 open ones = %d %s", rec.Code, rec.Body)
	}
}

func TestHelpdeskReadsAndClosesProblemReports(t *testing.T) {
	s, _, pool := ticketServer(t)
	dave, jane, erin := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane"), signIn(t, s, "microsoft", "erin")
	r := startProblem(t, s, davesIgloo(t, s, pool), dave)
	at := "/api/admin/problem-reports/" + r.Id.String()
	if rec := send(s, http.MethodGet, at, "", jane); rec.Code != http.StatusNotFound {
		t.Errorf("helpdesk reads a draft: %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, problemPath+"/"+r.Id.String()+"/send", `{"description":"The terminal stops."}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	notice := func(kind, name string) string {
		return one(t, pool, `SELECT count(*)::text FROM notifications n JOIN users u ON u.id = n.user_id WHERE n.kind = $1 AND u.display_name = $2`, kind, name)
	}
	if notice("problem_report.new", "Jane Jones") != "1" || notice("problem_report.new", "Dave Diaz") != "0" {
		t.Error("helpdesk was not told of the report")
	}
	for _, x := range []struct{ method, path, body string }{{http.MethodGet, "/api/admin/problem-reports", ""}, {http.MethodGet, at, ""}, {http.MethodPost, at + "/close", `{}`}} {
		if rec := send(s, x.method, x.path, x.body, erin); rec.Code != http.StatusForbidden {
			t.Errorf("an auditor: %s %s = %d", x.method, x.path, rec.Code)
		}
	}
	all := decode[ListProblemReports200JSONResponse](t, send(s, http.MethodGet, "/api/admin/problem-reports", "", jane)).Reports
	if len(all) != 1 || all[0].User.Name != "Dave Diaz" || all[0].Diagnostics != nil || all[0].Description != "The terminal stops." {
		t.Fatalf("helpdesk lists %+v", all)
	}
	rec := send(s, http.MethodGet, at, "", jane)
	if got := decode[ProblemReport](t, rec); rec.Code != http.StatusOK || got.Diagnostics == nil || *got.Diagnostics != *r.Diagnostics {
		t.Errorf("one report = %d %s", rec.Code, rec.Body)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM audit_events WHERE action = 'problem_report.view'`); n != "1" {
		t.Errorf("%s looks in the audit log", n)
	}
	rec = send(s, http.MethodPost, at+"/close", `{"note":"Restarted the terminal."}`, jane)
	if got := decode[ProblemReport](t, rec); rec.Code != http.StatusOK || got.Status != "closed" || got.ClosedBy == nil || *got.ClosedNote != "Restarted the terminal." {
		t.Errorf("close = %d %s", rec.Code, rec.Body)
	}
	if notice("problem_report.closed", "Dave Diaz") != "1" {
		t.Error("Dave was not told")
	}
	if rec := send(s, http.MethodPost, at+"/close", `{}`, jane); rec.Code != http.StatusConflict {
		t.Errorf("closing it twice = %d %s", rec.Code, rec.Body)
	}
	list := func(status string) int {
		return len(decode[ListProblemReports200JSONResponse](t, send(s, http.MethodGet, "/api/admin/problem-reports?status="+status, "", jane)).Reports)
	}
	if list("open") != 0 || list("closed") != 1 {
		t.Errorf("%d open and %d closed", list("open"), list("closed"))
	}
	for action, want := range map[string]string{"problem_report.send": "1", "problem_report.close": "1"} {
		if n := one(t, pool, `SELECT count(*)::text FROM audit_events WHERE action = $1`, action); n != want {
			t.Errorf("%s %s events", n, action)
		}
	}
}

func TestATicketTakesOverAProblemReport(t *testing.T) {
	s, fake, pool := ticketServer(t)
	s.tickets.Solved = s.ProblemSolved
	clock := ticketClock(s)
	carol, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "jane")
	if rec := send(s, http.MethodPost, ticketPath, snow, carol); rec.Code != http.StatusCreated {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPut, ticketPath+"/mappings/problem_report", strings.Replace(toSnow, `"either"`, `"iglu"`, 1), carol); rec.Code != http.StatusOK {
		t.Fatalf("map = %d %s", rec.Code, rec.Body)
	}
	r := startProblem(t, s, davesIgloo(t, s, pool), dave)
	if rec := send(s, http.MethodPost, problemPath+"/"+r.Id.String()+"/send", `{"description":"The terminal stops."}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM notifications WHERE kind = 'problem_report.new'`); n != "0" {
		t.Errorf("%s people were told of a report that has a ticket", n)
	}
	clock.pass(t, 0)
	made := fake.Tickets()
	if len(made) != 1 || len(made[0].Files) != 1 || string(made[0].Files[0].Data) != *r.Diagnostics {
		t.Fatalf("made %+v", made)
	}
	if err := fake.Close(made[0].Number, "3"); err != nil {
		t.Fatal(err)
	}
	clock.pass(t, 3*time.Minute)
	got := decode[ListMyProblemReports200JSONResponse](t, send(s, http.MethodGet, problemPath, "", dave)).Reports[0]
	if got.Status != "closed" || got.ClosedBy != nil || got.Ticket == nil || *got.Ticket.Number != made[0].Number || !strings.Contains(*got.ClosedNote, made[0].Number) {
		t.Errorf("Dave's report is %+v", got)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM notifications WHERE kind = 'problem_report.closed'`); n != "1" {
		t.Errorf("%s notices that it was closed", n)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM audit_events WHERE action = 'problem_report.close' AND details_json->>'source' = 'ticket'`); n != "1" {
		t.Errorf("%s events that it was closed", n)
	}
	// A second word from the ticket changes nothing.
	if err := s.ProblemSolved(t.Context(), r.Id.String(), ticketing.ServiceNow); err != nil {
		t.Error(err)
	}
}

func TestABarrierHidesProblemReports(t *testing.T) {
	s, _, pool := ticketServer(t)
	dave, jane := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "jane")
	research, trading := twoGroups(t, pool)
	run(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, userID(t, pool, "Dave Diaz"), trading, userID(t, pool, "Jane Jones"))
	if _, err := s.barriers.Create(t.Context(), barriers.Draft{Name: "Research and Trading", Mode: "block", Owner: userID(t, pool, "Dave Diaz"), Enabled: true, SideA: []string{research}, SideB: []string{trading}}); err != nil {
		t.Fatal(err)
	}
	r := startProblem(t, s, "", dave)
	if rec := send(s, http.MethodPost, problemPath+"/"+r.Id.String()+"/send", `{"description":"The page stays empty."}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	if all := decode[ListProblemReports200JSONResponse](t, send(s, http.MethodGet, "/api/admin/problem-reports", "", jane)).Reports; len(all) != 0 {
		t.Errorf("across a barrier helpdesk lists %+v", all)
	}
	if rec := send(s, http.MethodGet, "/api/admin/problem-reports/"+r.Id.String(), "", jane); rec.Code != http.StatusNotFound {
		t.Errorf("across a barrier helpdesk reads one: %d", rec.Code)
	}
	if n := one(t, pool, `SELECT count(*)::text FROM notifications WHERE kind = 'problem_report.new'`); n != "0" {
		t.Errorf("across a barrier %s people were told", n)
	}
}

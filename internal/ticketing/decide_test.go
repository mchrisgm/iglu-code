package ticketing

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// takes makes the desk apply the decisions of tickets to access requests, and
// keeps what it was given.
func (d *desk) takes(t *testing.T) *[]Decision {
	t.Helper()
	var got []Decision
	d.Decide = func(_ context.Context, x Decision) error {
		got = append(got, x)
		d.run(t, `UPDATE access_requests SET status = CASE WHEN $2 THEN 'approved' ELSE 'denied' END, decided_by = nullif($3, '')::uuid, decided_at = now() WHERE id = $1`, x.ID, x.Approve, x.UserID)
		return nil
	}
	return &got
}

// later lets d go by and does what is due then.
func (d *desk) later(t *testing.T, by time.Duration) {
	t.Helper()
	d.late += by
	d.pass(t)
}

// ticketed is an access request of Dave's with a ticket, and the ticket.
func (d *desk) ticketed(t *testing.T, field string) (string, FakeTicket) {
	t.Helper()
	id := d.asks(t, field)
	d.pass(t)
	return id, d.lastTicket(t)
}

func (d *desk) lastTicket(t *testing.T) FakeTicket {
	t.Helper()
	all := d.fake.Tickets()
	if len(all) == 0 {
		t.Fatal("there is no ticket")
	}
	return all[len(all)-1]
}

func (d *desk) decides(t *testing.T, number, name, login, decision string) {
	t.Helper()
	p := Person{Name: name}
	if login != "" {
		p.Logins = []string{login}
	}
	if err := d.fake.Decide(number, p, decision); err != nil {
		t.Fatal(err)
	}
}

func TestIgluTakesTheDecisionOfATicket(t *testing.T) {
	d := newDesk(t)
	got := d.takes(t)
	d.put(t, nowMapping(AccessRequest))
	id, made := d.ticketed(t, "igloos.cores")
	d.later(t, 3*time.Minute)
	if len(*got) != 0 {
		t.Fatalf("a ticket nobody decided gave %+v", *got)
	}
	d.decides(t, made.Number, "Danvers, Carol", "Carol@Firm.example", "approved")
	d.pass(t)
	if len(*got) != 0 {
		t.Error("it was read again before two minutes had gone by")
	}
	d.later(t, 3*time.Minute)
	if len(*got) != 1 {
		t.Fatalf("got %d decisions", len(*got))
	}
	x := (*got)[0]
	if x.Kind != AccessRequest || x.ID != id || !x.Approve || x.UserID != d.carol || x.Name != "Carol Danvers" || x.Ticket != made.Number || len(x.Parties) != 1 || x.Parties[0] != d.dave {
		t.Errorf("the decision is %+v", x)
	}
	shown := d.ticket(t, AccessRequest, id)
	if shown.Decision != Approved || shown.DecidedBy != "Carol Danvers" || shown.Decides || shown.Problem != "" {
		t.Errorf("the request shows %+v", shown)
	}
	if made = d.lastTicket(t); len(made.Comments) != 1 || made.Comments[0] != "Iglu took this decision: approved." || made.Fields["state"] != "3" {
		t.Errorf("the ticket was left with %q and %v", made.Comments, made.Fields)
	}
	if n := d.row(t, `SELECT count(*)::text FROM audit_events WHERE action = 'ticket.decide' AND outcome = 'success' AND actor_user_id = $1 AND details_json ->> 'decision' = 'approved'`, d.carol); n != "1" {
		t.Errorf("the audit log has %s of it", n)
	}
}

func TestNobodyDecidesTheirOwnRequestInItsTicket(t *testing.T) {
	d := newDesk(t)
	got := d.takes(t)
	d.put(t, nowMapping(AccessRequest))
	id, made := d.ticketed(t, "igloos.cores")
	d.decides(t, made.Number, "Dave", "dave@firm.example", "approved")
	for range 3 {
		d.later(t, 3*time.Minute)
	}
	if len(*got) != 0 {
		t.Fatalf("Iglu took %+v", *got)
	}
	want := "Iglu did not take this decision: Dave Okafor is part of the request, so someone else has to decide it."
	if made = d.lastTicket(t); len(made.Comments) != 1 || made.Comments[0] != want {
		t.Errorf("the ticket's comments are %q", made.Comments)
	}
	if shown := d.ticket(t, AccessRequest, id); !shown.Decides || shown.Decision != "" || shown.Problem != want {
		t.Errorf("the request shows %+v", shown)
	}
	if n := d.row(t, `SELECT count(*)::text FROM audit_events WHERE action = 'ticket.decide' AND outcome = 'denied' AND actor_user_id = $1`, d.dave); n != "1" {
		t.Errorf("the audit log has %s of it", n)
	}

	// Someone else approves it too.
	d.decides(t, made.Number, "Carol Danvers", "carol@firm.example", "approved")
	d.later(t, 3*time.Minute)
	if len(*got) != 1 || (*got)[0].UserID != d.carol {
		t.Errorf("Iglu took %+v", *got)
	}
	if shown := d.ticket(t, AccessRequest, id); shown.Problem != "" || shown.Decision != Approved {
		t.Errorf("the request shows %+v", shown)
	}
}

func TestWhoseDecisionInATicketCounts(t *testing.T) {
	d := newDesk(t)
	got := d.takes(t)
	d.put(t, nowMapping(AccessRequest))
	d.run(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, d.fiona)
	for name, tt := range map[string]struct {
		who, login, decision string
		userID, by, problem  string
	}{
		"someone Iglu does not know":            {"Alex Smith", "alex@partner.example", "approved", "", "Alex Smith", ""},
		"an approval of nobody in particular":   {"Alex Smith", "", "approved", "", "", "does not say who"},
		"a rejection of nobody in particular":   {"Alex Smith", "", "rejected", "", "Alex Smith", ""},
		"the requester under another address":   {"dave  okafor", "dave@home.example", "approved", "", "", "is part of the request"},
		"the requester who rejects it":          {"Dave", "dave@firm.example", "rejected", "", "", "is part of the request"},
		"someone whose Iglu account is stopped": {"Fiona Berg", "fiona@firm.example", "approved", "", "", "of Fiona Berg is suspended"},
	} {
		*got = nil
		id, made := d.ticketed(t, "igloos.cores")
		d.decides(t, made.Number, tt.who, tt.login, tt.decision)
		d.later(t, 3*time.Minute)
		shown := d.ticket(t, AccessRequest, id)
		switch {
		case tt.problem != "":
			if len(*got) != 0 || !strings.Contains(shown.Problem, tt.problem) {
				t.Errorf("%s: Iglu took %+v, the request shows %q", name, *got, shown.Problem)
			}
		case len(*got) != 1 || (*got)[0].UserID != tt.userID || (*got)[0].Name != tt.by || (*got)[0].Approve != (tt.decision == "approved") || shown.DecidedBy != tt.by:
			t.Errorf("%s: Iglu took %+v, the request shows %+v", name, *got, shown)
		}
		d.run(t, `UPDATE access_requests SET status = 'withdrawn', decided_at = now() WHERE status = 'pending'`)
		d.pass(t)
	}
}

func TestADecisionIgluRefusesIsAnsweredOnce(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	id, made := d.ticketed(t, "igloos.cores")
	var err error
	calls := 0
	d.Decide = func(context.Context, Decision) error { calls++; return err }

	err = errors.New("the database is away")
	d.decides(t, made.Number, "Carol Danvers", "carol@firm.example", "approved")
	d.late += 3 * time.Minute
	if d.Pass(t.Context()) == nil || calls != 1 {
		t.Errorf("%d calls and no error", calls)
	}
	err = &Problem{Code: "refused", Message: "An information barrier stands between them."}
	for range 3 {
		d.later(t, 6*time.Minute)
	}
	if calls != 2 {
		t.Errorf("Iglu tried %d times", calls)
	}
	want := "Iglu did not take this decision: An information barrier stands between them."
	if made = d.lastTicket(t); len(made.Comments) != 1 || made.Comments[0] != want || d.ticket(t, AccessRequest, id).Problem != want {
		t.Errorf("the ticket's comments are %q, the request shows %+v", made.Comments, d.ticket(t, AccessRequest, id))
	}

	// Set back and decided again, it is tried again.
	d.decides(t, made.Number, "", "", "requested")
	d.later(t, 3*time.Minute)
	err = &Problem{Code: "decided", Message: "Someone was quicker in Iglu."}
	d.decides(t, made.Number, "Carol Danvers", "carol@firm.example", "approved")
	d.later(t, 3*time.Minute)
	if made = d.lastTicket(t); calls != 3 || len(made.Comments) != 1 {
		t.Errorf("%d calls, the ticket's comments are %q", calls, made.Comments)
	}
}

// An igloo that is starting or being saved cannot change hands yet, so its
// ticket's decision is taken later.
func TestADecisionIsTakenOnceTheIglooIsNoLongerBusy(t *testing.T) {
	d := newDesk(t)
	d.put(t, nowMapping(AccessRequest))
	id, ticket := d.ticketed(t, "igloos.cores")
	d.decides(t, ticket.Number, "Carol", "carol@firm.example", "approved")
	busy, taken := true, 0
	d.Decide = func(context.Context, Decision) error {
		if busy {
			return &Fault{Message: "The igloo is busy just now."}
		}
		taken++
		return nil
	}
	for range 3 {
		d.late += 3 * time.Minute
		d.pass(t)
	}
	queue, n, err := d.RetryQueue(t.Context())
	if err != nil || n != 1 || queue[0].Tries != 3 || queue[0].Error != "The igloo is busy just now." || d.events(t, "ticket.fail") != 1 {
		t.Errorf("while it is busy the queue is %+v, %d, %v", queue, n, err)
	}
	busy = false
	d.late += 10 * time.Minute
	d.pass(t)
	if _, n, _ := d.RetryQueue(t.Context()); taken != 1 || n != 0 || d.ticket(t, AccessRequest, id).Problem != "" {
		t.Errorf("taken %d times, %d in the queue, the request shows %+v", taken, n, d.ticket(t, AccessRequest, id))
	}
}

func TestOnlyAMappingThatSaysSoTakesDecisionsFromTickets(t *testing.T) {
	d := newDesk(t)
	got := d.takes(t)
	for source, want := range map[string]int{InIglu: 0, Either: 1} {
		*got = nil
		m := nowMapping(AccessRequest)
		m.ApprovalSource = source
		d.put(t, m)
		id, made := d.ticketed(t, "igloos.cores")
		d.decides(t, made.Number, "Carol Danvers", "carol@firm.example", "approved")
		d.later(t, 2*time.Hour)
		if len(*got) != want {
			t.Errorf("%s: Iglu took %+v", source, *got)
		}
		d.run(t, `UPDATE access_requests SET status = 'withdrawn', decided_at = now() WHERE id = $1 AND status = 'pending'`, id)
		d.pass(t)
	}
}

func TestAWebhookHasItsTicketReadAtOnce(t *testing.T) {
	d := newDesk(t)
	got := d.takes(t)
	d.put(t, nowMapping(AccessRequest))
	_, made := d.ticketed(t, "igloos.cores")
	d.decides(t, made.Number, "Carol Danvers", "carol@firm.example", "approved")
	for _, wrong := range [][2]string{{"servicenow-oauth", "REQ0000000"}, {"servicenow-oauth", ""}, {"jira", made.Number}} {
		if err := d.Changed(t.Context(), wrong[0], wrong[1]); err != nil {
			t.Fatal(err)
		}
	}
	d.pass(t)
	if len(*got) != 0 {
		t.Error("news of another ticket had this one read")
	}
	if err := d.Changed(t.Context(), "servicenow-oauth", made.ID); err != nil {
		t.Fatal(err)
	}
	d.pass(t)
	if len(*got) != 1 {
		t.Error("news of the ticket did not have it read")
	}
}

func TestAWebhookProvesWhichConnectionItIsOf(t *testing.T) {
	d := newDesk(t)
	draft := drafts["servicenow-oauth"]
	draft.WebhookSecretRef, draft.WebhookIPs = "hooks", []string{"203.0.113.0/24"}
	if _, err := d.ChangeConnection(t.Context(), "servicenow-oauth", 1, draft); err != nil {
		t.Fatal(err)
	}
	secrets := d.Secrets
	d.Secrets = func(ctx context.Context, name string) (string, error) {
		if name == "hooks" {
			return "hook-secret", nil
		}
		return secrets(ctx, name)
	}
	is := func(want string) func(string) bool { return func(secret string) bool { return secret == want } }
	inside, outside := netip.MustParseAddr("203.0.113.9"), netip.MustParseAddr("198.51.100.9")
	for name, tt := range map[string]struct {
		provider string
		from     netip.Addr
		proves   func(string) bool
		want     string
		code     string
	}{
		"the secret from a listed address":  {ServiceNow, inside, is("hook-secret"), "servicenow-oauth", ""},
		"the secret from elsewhere":         {ServiceNow, outside, is("hook-secret"), "", "forbidden"},
		"another secret":                    {ServiceNow, inside, is("guess"), "", "forbidden"},
		"a tool without a webhook's secret": {JiraCloud, inside, is("hook-secret"), "", "not_found"},
	} {
		c, err := d.WebhookOf(t.Context(), tt.provider, tt.from, tt.proves)
		if tt.code != "" {
			problem(t, err, tt.code, "")
		} else if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if c != tt.want {
			t.Errorf("%s is of %q", name, c)
		}
	}
	d.Secrets = func(context.Context, string) (string, error) { return "", errors.New("the vault is away") }
	if _, err := d.WebhookOf(t.Context(), ServiceNow, inside, is("hook-secret")); err == nil || errors.As(err, new(*Problem)) {
		t.Errorf("without the vault the answer is %v", err)
	}
}

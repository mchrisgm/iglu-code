package ticketing

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const testSecret = "not-a-real-secret" //nolint:gosec // G101: what the fake takes

func newService(t *testing.T) (*Service, *Fake, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	fake := NewFake(testSecret)
	s := New(pool, "https://iglu.firm.example", fake)
	s.Secrets = func(_ context.Context, name string) (string, error) {
		if name != "ticketing-secret" {
			return "", secrets.ErrNoSecret
		}
		return testSecret, nil
	}
	return s, fake, pool
}

var drafts = map[string]ConnectionDraft{
	"servicenow-oauth": {Name: "ServiceNow", BaseURL: "https://firm.service-now.example/", Auth: OAuth, Username: "iglu-client", SecretRef: "ticketing-secret", Enabled: true},
	"servicenow-basic": {Name: "ServiceNow, basic", BaseURL: "https://firm.service-now.example", Auth: Basic, Username: "svc_iglu", SecretRef: "ticketing-secret", Enabled: true},
	"jira-cloud-oauth": {Name: "Jira", BaseURL: "https://firm.atlassian.example", Auth: OAuth, Username: "client", CloudID: "12345678-1234-1234-1234-123456789ABC", SecretRef: "ticketing-secret", Enabled: true},
	"jira-cloud-basic": {Name: "Jira, basic", BaseURL: "https://firm.atlassian.example", Auth: Basic, Username: "iglu@firm.example", SecretRef: "ticketing-secret", Enabled: true},
	"jira-dc-token":    {Name: "Jira Data Center", BaseURL: "https://tools.firm.example/jira", Auth: Token, SecretRef: "ticketing-secret", Enabled: true},
	"jira-dc-basic":    {Name: "Jira Data Center, basic", BaseURL: "https://tools.firm.example/jira", Auth: Basic, Username: "svc_iglu", SecretRef: "ticketing-secret", Enabled: true},
}

func providerOf(id string) string {
	switch {
	case strings.HasPrefix(id, "servicenow"):
		return ServiceNow
	case strings.HasPrefix(id, "jira-cloud"):
		return JiraCloud
	}
	return JiraDC
}

func connect(t *testing.T, s *Service, id string) Connection {
	t.Helper()
	c, err := s.CreateConnection(t.Context(), id, providerOf(id), drafts[id])
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

func TestConnectionsAreKeptAndChecked(t *testing.T) {
	s, _, _ := newService(t)
	c := connect(t, s, "servicenow-oauth")
	if c.BaseURL != "https://firm.service-now.example" || c.Version != 1 || !c.Enabled {
		t.Errorf("kept %+v", c)
	}
	base := drafts["servicenow-basic"]
	for _, bad := range []struct {
		field, id, provider string
		change              func(*ConnectionDraft)
	}{
		{"id", "Service Now", ServiceNow, func(*ConnectionDraft) {}},
		{"id", "retry-queue", ServiceNow, func(*ConnectionDraft) {}},
		{"provider", "other", "zendesk", func(*ConnectionDraft) {}},
		{"name", "other", ServiceNow, func(d *ConnectionDraft) { d.Name = " " }},
		{"name", "other", ServiceNow, func(d *ConnectionDraft) { d.Name = "servicenow" }}, // taken, whatever the case
		{"base_url", "other", ServiceNow, func(d *ConnectionDraft) { d.BaseURL = "http://firm.service-now.example" }},
		{"base_url", "other", ServiceNow, func(d *ConnectionDraft) { d.BaseURL = "https://user:pass@firm.service-now.example" }},
		{"base_url", "other", ServiceNow, func(d *ConnectionDraft) { d.BaseURL = "https://firm.service-now.example/?x=1" }},
		{"auth", "other", ServiceNow, func(d *ConnectionDraft) { d.Auth = Token }},
		{"username", "other", ServiceNow, func(d *ConnectionDraft) { d.Username = "" }},
		{"username", "other", ServiceNow, func(d *ConnectionDraft) { d.Username = "a:b" }},
		{"cloud_id", "other", JiraCloud, func(d *ConnectionDraft) { d.Auth = OAuth }},
		{"secret_ref", "other", ServiceNow, func(d *ConnectionDraft) { d.SecretRef = "a secret itself!" }},
		{"webhook_ips", "other", ServiceNow, func(d *ConnectionDraft) { d.WebhookSecretRef = "hook" }},
		{"webhook_ips", "other", ServiceNow, func(d *ConnectionDraft) { d.WebhookIPs = []string{"firm.example"} }},
	} {
		d := base
		bad.change(&d)
		_, err := s.CreateConnection(t.Context(), bad.id, bad.provider, d)
		code := "invalid"
		if d.Name == "servicenow" {
			code = "name_taken"
		}
		problem(t, err, code, bad.field)
	}
	base.WebhookSecretRef, base.WebhookIPs, base.Enabled = "hook", []string{"203.0.113.7", "198.51.100.9/24", "203.0.113.7"}, false
	changed, err := s.ChangeConnection(t.Context(), c.ID, 1, base)
	if err != nil || changed.Version != 2 || changed.Enabled || len(changed.WebhookIPs) != 2 || changed.WebhookIPs[1].String() != "198.51.100.0/24" {
		t.Errorf("changed to %+v, %v", changed, err)
	}
	_, err = s.ChangeConnection(t.Context(), c.ID, 1, base)
	problem(t, err, "conflict", "")
	_, err = s.ChangeConnection(t.Context(), "gone", 1, base)
	problem(t, err, "not_found", "")
}

// Each tool with each way of signing in: a ticket is made, read, commented,
// given a file, decided by a person and finished.
func TestATicketLivesInEachTool(t *testing.T) {
	for id := range drafts {
		t.Run(id, func(t *testing.T) {
			s, fake, _ := newService(t)
			c := connect(t, s, id)
			ctx := t.Context()
			if _, err := s.Test(ctx, id); err != nil {
				t.Fatal("test connection: ", err)
			}
			tool, m := s.tool(c), Mapping{ApprovedStates: []string{"Approved"}, RejectedStates: []string{"Rejected"}, StateField: "approval"}
			target, category, line := "OPS", "Task", "summary"
			if c.Provider == ServiceNow {
				target, category, line = "sc_request", "Software", "short_description"
			}
			ticket, err := tool.create(ctx, c, target, category, "iglu-key-1", map[string]any{line: "More cores", "description": "First line\nsecond\n\nhttps://iglu.firm.example/requests"})
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(ticket.URL, c.BaseURL+"/") || ticket.Number == "" {
				t.Errorf("made %+v", ticket)
			}
			got, ok, err := tool.find(ctx, c, target, "iglu-key-1")
			if err != nil || ok != (c.Provider == ServiceNow) || ok && got != ticket {
				t.Errorf("found %+v, %v, %v", got, ok, err)
			}
			if _, ok, err := tool.find(ctx, c, target, "iglu-key-2"); ok || err != nil {
				t.Errorf("found a ticket nobody made, %v", err)
			}
			if at, err := tool.look(ctx, c, ticket, m); err != nil || at.State == "" || at.Decision != "" {
				t.Errorf("a new ticket looks like %+v, %v", at, err)
			}
			if err := tool.comment(ctx, c, ticket, "Look [code]<b>here</b>[/code]"); err != nil {
				t.Error("comment: ", err)
			}
			if err := tool.attach(ctx, c, ticket, `bundle "1".json`, "application/json", []byte(`{"a":1}`)); err != nil {
				t.Error("attach: ", err)
			}
			if err := fake.Decide(ticket.Number, Person{Name: "Carol", Logins: []string{"carol@firm.example"}}, Approved); err != nil {
				t.Fatal(err)
			}
			at, err := tool.look(ctx, c, ticket, m)
			if err != nil || at.Decision != Approved || len(at.By) != 1 || at.By[0].Name != "Carol" || at.By[0].Logins[0] != "carol@firm.example" {
				t.Errorf("an approved ticket looks like %+v, %v", at, err)
			}
			if err := tool.finish(ctx, c, ticket, "Done", map[string]any{"resolution": "Fixed"}); err != nil {
				t.Error("finish: ", err)
			}
			kept := fake.Tickets()[0]
			if len(kept.Files) != 1 || string(kept.Files[0].Data) != `{"a":1}` || kept.Files[0].Type != "application/json" || len(kept.Comments) != 1 || kept.Fields["resolution"] != "Fixed" {
				t.Errorf("the tool holds %+v", kept)
			}
			if c.Provider == ServiceNow && (kept.Comments[0] != "Look (code)<b>here</b>(/code)" || kept.Fields["state"] != "Done" || kept.Fields["category"] != "Software") {
				t.Errorf("ServiceNow holds %+v", kept)
			}
			if c.Provider == JiraDC && kept.Fields["description"] != "First line\nsecond\n\nhttps://iglu.firm.example/requests" {
				t.Errorf("Data Center's description is %q", kept.Fields["description"])
			}
		})
	}
}

func TestWhatATicketingToolRefusesIsSaidPlainly(t *testing.T) {
	s, fake, _ := newService(t)
	c := connect(t, s, "servicenow-oauth")
	ctx := t.Context()
	fake.Down = true
	if _, err := s.Test(ctx, c.ID); !isDown(err) || !strings.Contains(err.Error(), "503") {
		t.Errorf("a tool that is down: %v", err)
	}
	fake.Down, fake.Secret = false, "another"
	if _, err := s.Test(ctx, c.ID); !isDown(err) || !strings.Contains(err.Error(), "The client secret is wrong") || strings.Contains(err.Error(), testSecret) {
		t.Errorf("a wrong secret: %v", err)
	}
	fake.Secret = testSecret
	if _, err := s.Test(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := (serviceNow{s}).look(ctx, c, Ticket{ID: "gone", Target: "incident"}, Mapping{}); !missing(err) || isDown(err) {
		t.Errorf("a ticket that is gone: %v", err)
	}
	// An access token the tool took back is asked for again, once.
	fake.tokens = 40
	if _, err := s.Test(ctx, c.ID); err != nil || fake.tokens != 41 {
		t.Errorf("a token taken back: %v, %d tokens", err, fake.tokens)
	}
	// One that ended is not even tried.
	s.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if _, err := s.Test(ctx, c.ID); err != nil || fake.tokens != 42 {
		t.Errorf("a token that ended: %v, %d tokens", err, fake.tokens)
	}
	d := drafts["servicenow-basic"]
	d.SecretRef = "missing"
	if _, err := s.CreateConnection(ctx, "servicenow-basic", ServiceNow, d); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Test(ctx, "servicenow-basic"); !isDown(err) || !strings.Contains(err.Error(), "no secret missing") {
		t.Errorf("no secret: %v", err)
	}
}

func TestTextBecomesWhatTheAPITakes(t *testing.T) {
	s := New(nil, "https://iglu.firm.example", nil)
	j := jira{s}
	if got := j.prose(Connection{Provider: JiraDC}, "See !img.png! {code} [x|http://evil] https://iglu.firm.example/requests-a"); got != `See \!img.png\! \{code\} \[x\|http://evil\] https://iglu.firm.example/requests-a` {
		t.Errorf("wiki text %q", got)
	}
	for _, word := range []string{"https://iglu.firm.example/[Approve|https://evil.example/login]", "https://iglu.firm.example/!http://evil.example/a.png!", "https://iglu.firm.example/\t[a|https://evil.example]",
		"https://iglu.firm.example/{color:red}"} {
		if got := j.prose(Connection{Provider: JiraDC}, word).(string); regexp.MustCompile(`(^|[^\\])[\[\]!|{}]`).MatchString(got) || j.own(word) {
			t.Errorf("%q becomes %q", word, got)
		}
	}
	doc := document("One\ntwo https://iglu.firm.example/a\n\nhttps://evil.example", j.own)
	paragraphs := doc["content"].([]node)
	if len(paragraphs) != 2 || len(paragraphs[0]["content"].([]node)) != 4 || words(jsonOf(t, doc)) != "One\ntwo https://iglu.firm.example/ahttps://evil.example" {
		t.Errorf("document %+v", doc)
	}
	if link := paragraphs[0]["content"].([]node)[3]; link["marks"] == nil {
		t.Errorf("Iglu's own address is no link: %+v", link)
	}
	if foreign := paragraphs[1]["content"].([]node)[0]; foreign["marks"] != nil {
		t.Errorf("another address is a link: %+v", foreign)
	}
}

// A comment goes to a ticket people already have, by its number, whichever
// connection holds it.
func TestACommentGoesToATicketByItsNumber(t *testing.T) {
	s, fake, _ := newService(t)
	ctx := t.Context()
	if on, err := s.Connected(ctx); on || err != nil {
		t.Errorf("connected without a connection: %v, %v", on, err)
	}
	_, _, err := s.CommentOn(ctx, "INC0020001", "Hello")
	problem(t, err, "invalid", "number")
	connect(t, s, "servicenow-basic")
	connect(t, s, "jira-dc-token")
	if on, err := s.Connected(ctx); !on || err != nil {
		t.Errorf("not connected: %v, %v", on, err)
	}
	fake.Open(ServiceNow, "incident", "INC0020001", "Laptop")
	fake.Open(JiraCloud, "HR", "HR-7", "Sam starts") // the fake has one Jira for both
	for given, want := range map[string]string{" inc0020001 ": "INC0020001", "hr-7": "HR-7"} {
		ticket, c, err := s.CommentOn(ctx, given, "Hello [code]Sam[/code]")
		if err != nil || ticket.Number != want || !strings.HasPrefix(ticket.URL, c.BaseURL+"/") {
			t.Errorf("commented on %+v in %s, %v", ticket, c.Name, err)
		}
	}
	for _, kept := range fake.Tickets() {
		if len(kept.Comments) != 1 || !strings.HasPrefix(kept.Comments[0], "Hello ") || strings.Contains(kept.Comments[0], "[code]") {
			t.Errorf("%s holds %q", kept.Number, kept.Comments)
		}
	}
	for _, bad := range []string{"", "INC0020002", "HR-8", "INC0020001^active=true", "../myself", "Sam"} {
		_, _, err := s.CommentOn(ctx, bad, "Hello")
		problem(t, err, "invalid", "number")
	}
	fake.Down = true
	_, _, err = s.CommentOn(ctx, "INC0020001", "Hello")
	problem(t, err, "invalid", "")
	fake.Down = false
	// Two tools with the same number: Iglu does not choose.
	connect(t, s, "jira-cloud-basic")
	_, _, err = s.CommentOn(ctx, "HR-7", "Hello")
	problem(t, err, "invalid", "number")
}

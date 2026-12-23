package ticketing

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Ticket is a ticket as its tool names it.
type Ticket struct {
	// ID is ServiceNow's sys_id or Jira's issue id.
	ID string
	// Number is what people call it, such as CHG0030001 or OPS-12.
	Number string
	URL    string
	// Target is the table or the project it is in.
	Target string
}

// Person is someone as a ticketing tool knows them.
type Person struct {
	Name string
	// Logins are the addresses and sign-in names the tool shows of them.
	Logins []string
}

// The decisions a ticket's state can stand for.
const (
	Approved = "approved"
	Rejected = "rejected"
)

// sight is what a look at a ticket shows.
type sight struct {
	State string
	// Decision is what the mapping says the state stands for, or "".
	Decision string
	// By are those who decided, as far as the tool says.
	By []Person
	// Closed says that the ticket is in the state that the mapping closes to.
	Closed bool
}

// tool is what Iglu asks of a ticketing tool.
type tool interface {
	// test signs in and says as whom.
	test(ctx context.Context, c Connection) (string, error)
	create(ctx context.Context, c Connection, target, category, key string, fields map[string]any) (Ticket, error)
	// find looks for the ticket an earlier try made, of which Iglu got no answer.
	find(ctx context.Context, c Connection, target, key string) (Ticket, bool, error)
	look(ctx context.Context, c Connection, t Ticket, m Mapping) (sight, error)
	// named is the ticket that people know by this number.
	named(ctx context.Context, c Connection, number string) (Ticket, bool, error)
	comment(ctx context.Context, c Connection, t Ticket, text string) error
	attach(ctx context.Context, c Connection, t Ticket, name, contentType string, data []byte) error
	// finish moves a ticket to the state of a request that is over.
	finish(ctx context.Context, c Connection, t Ticket, state string, fields map[string]any) error
}

func (s *Service) tool(c Connection) tool {
	if c.Provider == ServiceNow {
		return serviceNow{s}
	}
	return jira{s}
}

// closes says whether a state is the one that the mapping closes tickets to, by
// any of its names.
func (m Mapping) closes(names ...string) bool {
	return m.ClosedState != "" && slices.ContainsFunc(names, func(is string) bool { return strings.EqualFold(m.ClosedState, strings.TrimSpace(is)) })
}

// decisionOf is what a mapping makes of a state, by any of its names.
func (m Mapping) decisionOf(names ...string) string {
	among := func(list []string) bool {
		return slices.ContainsFunc(list, func(want string) bool {
			return slices.ContainsFunc(names, func(is string) bool { return strings.EqualFold(want, strings.TrimSpace(is)) })
		})
	}
	switch {
	case among(m.RejectedStates): // first, so that a state in both gives nothing away
		return Rejected
	case among(m.ApprovedStates):
		return Approved
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// serviceNow is ServiceNow's Table and Attachment APIs.
type serviceNow struct{ s *Service }

// both is a value and how people read it (sysparm_display_value=all).
type both struct {
	Value string `json:"value"`
	Shown string `json:"display_value"`
}

type nowRecord struct {
	ID     string `json:"sys_id"`
	Number string `json:"number"`
	Key    string `json:"correlation_id"`
	Active string `json:"active"`
	// Table is the record's own table, when it was found in one that it extends.
	Table string `json:"sys_class_name"`
}

func (n serviceNow) ticket(c Connection, table string, r nowRecord) Ticket {
	return Ticket{ID: r.ID, Number: r.Number, Target: table, URL: n.s.page(c, "/"+table+".do?sys_id="+url.QueryEscape(r.ID), r.Number)}
}

func (n serviceNow) test(ctx context.Context, c Connection) (string, error) {
	var got struct {
		Result []nowRecord `json:"result"`
	}
	err := n.s.call(ctx, c, http.MethodGet, "/table/task", url.Values{"sysparm_limit": {"1"}, "sysparm_fields": {"sys_id"}}, nil, &got)
	return c.Username, err
}

func (n serviceNow) create(ctx context.Context, c Connection, table, category, key string, fields map[string]any) (Ticket, error) {
	body := maps.Clone(fields)
	body["correlation_id"], body["correlation_display"] = key, "Iglu"
	if category != "" {
		body["category"] = category
	}
	var got struct {
		Result nowRecord `json:"result"`
	}
	if err := n.s.call(ctx, c, http.MethodPost, "/table/"+url.PathEscape(table), url.Values{"sysparm_fields": {"sys_id,number"}}, body, &got); err != nil {
		return Ticket{}, err
	}
	if got.Result.ID == "" {
		return Ticket{}, &Fault{Message: "ServiceNow did not say which record it made.", Down: true}
	}
	return n.ticket(c, table, got.Result), nil
}

// one is the record whose field is value. ServiceNow leaves out the parts of a
// query it does not understand, so what comes back is compared.
func (n serviceNow) one(ctx context.Context, c Connection, table, field, value string, is func(nowRecord) string) (nowRecord, bool, error) {
	var got struct {
		Result []nowRecord `json:"result"`
	}
	err := n.s.call(ctx, c, http.MethodGet, "/table/"+url.PathEscape(table), url.Values{"sysparm_query": {field + "=" + value},
		"sysparm_fields": {"sys_id,number,correlation_id,active,sys_class_name"}, "sysparm_limit": {"1"}}, nil, &got)
	if missing(err) { // how some instances say that they found none
		return nowRecord{}, false, nil
	}
	if err != nil || len(got.Result) == 0 || !strings.EqualFold(is(got.Result[0]), value) {
		return nowRecord{}, false, err
	}
	return got.Result[0], true, nil
}

func (n serviceNow) find(ctx context.Context, c Connection, table, key string) (Ticket, bool, error) {
	r, ok, err := n.one(ctx, c, table, "correlation_id", key, func(r nowRecord) string { return r.Key })
	if !ok {
		return Ticket{}, false, err
	}
	return n.ticket(c, table, r), true, nil
}

// named looks in task, the table that ServiceNow's tickets of every kind extend.
func (n serviceNow) named(ctx context.Context, c Connection, number string) (Ticket, bool, error) {
	r, ok, err := n.one(ctx, c, "task", "number", number, func(r nowRecord) string { return r.Number })
	if !ok {
		return Ticket{}, false, err
	}
	return n.ticket(c, cmpOr(r.Table, "task"), r), true, nil
}

// nowNumber is how ServiceNow numbers changes and other tickets: a prefix the
// firm can choose, and digits. issueKey is how Jira does.
var (
	nowNumber = regexp.MustCompile(`^[A-Z]{2,10}[0-9]{4,15}$`)
	issueKey  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,99}-[0-9]{1,15}$`)
)

// CommentOn adds a comment to a ticket that people already have, in whichever
// connection has one with this number.
func (s *Service) CommentOn(ctx context.Context, number, text string) (Ticket, Connection, error) {
	refuse := func(field, why string) (Ticket, Connection, error) {
		return Ticket{}, Connection{}, &Problem{Code: "invalid", Message: why, Field: field}
	}
	number = strings.ToUpper(strings.TrimSpace(number))
	inNow := nowNumber.MatchString(number)
	if !inNow && !issueKey.MatchString(number) {
		return refuse("number", "Give a ticket's number, such as RITM0010009 in ServiceNow or OPS-12 in Jira.")
	}
	all, err := s.Connections(ctx)
	if err != nil {
		return Ticket{}, Connection{}, err
	}
	var ticket Ticket
	var holder Connection
	for _, c := range all {
		if !c.Enabled || (c.Provider == ServiceNow) != inNow {
			continue
		}
		t, ok, err := s.tool(c).named(ctx, c, number)
		if f, down := errors.AsType[*Fault](err); down {
			return refuse("", c.Name+" could not be asked about "+number+": "+f.Message)
		} else if err != nil {
			return Ticket{}, Connection{}, err
		}
		if ok && holder.ID != "" {
			return refuse("number", "Both "+holder.Name+" and "+c.Name+" have a ticket "+number+". Add the message there yourself.")
		}
		if ok {
			ticket, holder = t, c
		}
	}
	if holder.ID == "" {
		return refuse("number", "No connected ticketing tool shows Iglu a ticket "+number+".")
	}
	err = s.tool(holder).comment(ctx, holder, ticket, text)
	if f, down := errors.AsType[*Fault](err); down {
		return refuse("", holder.Name+" did not take the message: "+f.Message)
	}
	return ticket, holder, err
}

// Connected says whether any ticketing tool is connected and on.
func (s *Service) Connected(ctx context.Context) (bool, error) {
	all, err := s.Connections(ctx)
	return slices.ContainsFunc(all, func(c Connection) bool { return c.Enabled }), err
}

// OpenChange checks that a ServiceNow connection has an open change with this
// number, and returns the number as ServiceNow writes it (spec §13.5). Not
// being able to ask is a refusal too: the change can wait for a second person.
func (s *Service) OpenChange(ctx context.Context, number string) (string, error) {
	refuse := func(why string) (string, error) { return "", &Problem{Code: "change_number", Message: why} }
	number = strings.ToUpper(strings.TrimSpace(number))
	if !nowNumber.MatchString(number) {
		return refuse("Give the number of the ServiceNow change this emergency is part of, such as CHG0030001.")
	}
	all, err := s.Connections(ctx)
	if err != nil {
		return "", err
	}
	why := "No ServiceNow connection is on, so the change number can't be checked. Send the change to a second approver instead."
	for _, c := range all {
		if c.Provider != ServiceNow || !c.Enabled {
			continue
		}
		r, ok, err := serviceNow{s}.one(ctx, c, "change_request", "number", number, func(r nowRecord) string { return r.Number })
		if f, down := errors.AsType[*Fault](err); down {
			why = c.Name + " could not be asked about " + number + ": " + f.Message + " Try again, or send the change to a second approver."
			continue
		} else if err != nil {
			return "", err
		}
		if ok && r.Active == "true" {
			return r.Number, nil
		}
		why = c.Name + " has no change " + number + "."
		if ok {
			why = number + " is closed in " + c.Name + ". Give the number of an open change."
		}
	}
	return refuse(why)
}

func (n serviceNow) look(ctx context.Context, c Connection, t Ticket, m Mapping) (sight, error) {
	field := cmpOr(m.StateField, "state")
	var got struct {
		Result map[string]both `json:"result"`
	}
	if err := n.s.call(ctx, c, http.MethodGet, "/table/"+url.PathEscape(t.Target)+"/"+url.PathEscape(t.ID),
		url.Values{"sysparm_display_value": {"all"}, "sysparm_fields": {field}}, nil, &got); err != nil {
		return sight{}, err
	}
	state := got.Result[field]
	out := sight{State: cmpOr(state.Shown, state.Value), Decision: m.decisionOf(state.Value, state.Shown), Closed: m.closes(state.Value, state.Shown)}
	if out.Decision == "" {
		return out, nil
	}
	var err error
	out.By, err = n.approvers(ctx, c, t, m, out.Decision)
	return out, err
}

// approvers are the people whose approval records on the ticket say decision,
// in ServiceNow's own words or in one of the mapping's states.
func (n serviceNow) approvers(ctx context.Context, c Connection, t Ticket, m Mapping, decision string) ([]Person, error) {
	var got struct {
		Result []struct {
			Of    string `json:"sysapproval"`
			State string `json:"state"`
			Name  string `json:"approver.name"`
			Email string `json:"approver.email"`
			Login string `json:"approver.user_name"`
		} `json:"result"`
	}
	if err := n.s.call(ctx, c, http.MethodGet, "/table/sysapproval_approver", url.Values{"sysparm_query": {"sysapproval=" + t.ID},
		"sysparm_fields": {"sysapproval,state,approver.name,approver.email,approver.user_name"}, "sysparm_exclude_reference_link": {"true"},
		"sysparm_limit": {"100"}}, nil, &got); err != nil && !missing(err) {
		return nil, err
	}
	var out []Person
	for _, r := range got.Result {
		if r.Of == t.ID && (strings.EqualFold(r.State, decision) || m.decisionOf(r.State) == decision) {
			out = append(out, person(r.Name, r.Email, r.Login))
		}
	}
	return out, nil
}

func person(name string, logins ...string) Person {
	p := Person{Name: strings.TrimSpace(name)}
	for _, l := range logins {
		if l = strings.TrimSpace(l); l != "" {
			p.Logins = append(p.Logins, l)
		}
	}
	return p
}

// tagged are ServiceNow's journal tags, between which it shows HTML.
var tagged = regexp.MustCompile(`(?i)\[(/?code)\]`)

func (n serviceNow) comment(ctx context.Context, c Connection, t Ticket, text string) error {
	return n.finish(ctx, c, t, "", map[string]any{"comments": tagged.ReplaceAllString(text, "($1)")})
}

func (n serviceNow) attach(ctx context.Context, c Connection, t Ticket, name, contentType string, data []byte) error {
	return n.s.send(ctx, c, request{method: http.MethodPost, path: "/attachment/file", body: data, contentType: contentType,
		query: url.Values{"table_name": {t.Target}, "table_sys_id": {t.ID}, "file_name": {name}}}, nil)
}

func (n serviceNow) finish(ctx context.Context, c Connection, t Ticket, state string, fields map[string]any) error {
	body := maps.Clone(fields)
	if state != "" {
		body["state"] = state
	}
	return n.s.call(ctx, c, http.MethodPatch, "/table/"+url.PathEscape(t.Target)+"/"+url.PathEscape(t.ID), url.Values{"sysparm_fields": {"sys_id"}}, body, nil)
}

// jira is Jira's REST API: version 3 on Cloud, 2 on Data Center.
type jira struct{ s *Service }

func (j jira) test(ctx context.Context, c Connection) (string, error) {
	var me struct {
		Name string `json:"displayName"`
	}
	err := j.s.call(ctx, c, http.MethodGet, "/myself", nil, nil, &me)
	return me.Name, err
}

func (j jira) create(ctx context.Context, c Connection, project, issueType, _ string, fields map[string]any) (Ticket, error) {
	body := maps.Clone(fields)
	body["project"], body["issuetype"] = map[string]string{"key": project}, map[string]string{"name": issueType}
	for _, long := range []string{"description", "environment"} {
		if text, ok := body[long].(string); ok {
			body[long] = j.prose(c, text)
		}
	}
	var got struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if err := j.s.call(ctx, c, http.MethodPost, "/issue", nil, map[string]any{"fields": body}, &got); err != nil {
		return Ticket{}, err
	}
	if got.ID == "" || got.Key == "" {
		return Ticket{}, &Fault{Message: "Jira did not say which issue it made.", Down: true}
	}
	return Ticket{ID: got.ID, Number: got.Key, Target: project, URL: j.s.page(c, "/browse/"+url.PathEscape(got.Key), got.Key)}, nil
}

// find finds nothing: Jira has no field that every project lets Iglu set and
// search by.
// shortcut: a create whose answer was lost makes a second issue at the next
// try; mark issues with a property and search for it if that ever happens.
func (jira) find(context.Context, Connection, string, string) (Ticket, bool, error) {
	return Ticket{}, false, nil
}

func (j jira) look(ctx context.Context, c Connection, t Ticket, m Mapping) (sight, error) {
	type user struct {
		Shown string `json:"displayName"`
		Email string `json:"emailAddress"`
		Name  string `json:"name"` // Data Center
		Key   string `json:"key"`  // Data Center
	}
	var got struct {
		Fields struct {
			Status struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"fields"`
		Changelog struct {
			Histories []struct {
				Author  user   `json:"author"`
				Created string `json:"created"`
				Items   []struct {
					Field string `json:"field"`
					To    string `json:"toString"`
				} `json:"items"`
			} `json:"histories"`
		} `json:"changelog"`
	}
	if err := j.s.call(ctx, c, http.MethodGet, "/issue/"+url.PathEscape(t.ID), url.Values{"fields": {"status"}, "expand": {"changelog"}}, nil, &got); err != nil {
		return sight{}, err
	}
	state := got.Fields.Status.Name
	out := sight{State: state, Decision: m.decisionOf(state), Closed: m.closes(state)}
	if out.Decision == "" {
		return out, nil
	}
	// Whoever moved it there last. The two versions list changes in opposite orders.
	var latest time.Time
	for _, h := range got.Changelog.Histories {
		at, err := time.Parse("2006-01-02T15:04:05.000-0700", h.Created)
		if err != nil || at.Before(latest) {
			continue
		}
		for _, item := range h.Items {
			if item.Field == "status" && item.To == state {
				latest, out.By = at, []Person{person(h.Author.Shown, h.Author.Email, h.Author.Name)}
			}
		}
	}
	return out, nil
}

func (j jira) named(ctx context.Context, c Connection, number string) (Ticket, bool, error) {
	var got struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	err := j.s.call(ctx, c, http.MethodGet, "/issue/"+url.PathEscape(number), url.Values{"fields": {"status"}}, nil, &got)
	if missing(err) || err == nil && got.ID == "" {
		return Ticket{}, false, nil
	}
	return Ticket{ID: got.ID, Number: got.Key, URL: j.s.page(c, "/browse/"+url.PathEscape(got.Key), got.Key)}, err == nil, err
}

func (j jira) comment(ctx context.Context, c Connection, t Ticket, text string) error {
	return j.s.call(ctx, c, http.MethodPost, "/issue/"+url.PathEscape(t.ID)+"/comment", nil, map[string]any{"body": j.prose(c, text)}, nil)
}

func (j jira) attach(ctx context.Context, c Connection, t Ticket, name, contentType string, data []byte) error {
	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	part, err := w.CreatePart(map[string][]string{"Content-Disposition": {multipart.FileContentDisposition("file", name)}, "Content-Type": {contentType}})
	if err == nil {
		_, err = part.Write(data)
	}
	if err != nil {
		return err // a buffer takes everything
	}
	if err := w.Close(); err != nil {
		return err
	}
	return j.s.send(ctx, c, request{method: http.MethodPost, path: "/issue/" + url.PathEscape(t.ID) + "/attachments", body: form.Bytes(),
		contentType: w.FormDataContentType(), header: http.Header{"X-Atlassian-Token": {"no-check"}}}, nil)
}

func (j jira) finish(ctx context.Context, c Connection, t Ticket, state string, fields map[string]any) error {
	if state == "" {
		return nil
	}
	if at, err := j.look(ctx, c, t, Mapping{}); err != nil || strings.EqualFold(at.State, state) {
		return err // it is there already
	}
	path := "/issue/" + url.PathEscape(t.ID) + "/transitions"
	var got struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := j.s.call(ctx, c, http.MethodGet, path, nil, nil, &got); err != nil {
		return err
	}
	for _, step := range got.Transitions {
		if strings.EqualFold(step.To.Name, state) || strings.EqualFold(step.Name, state) {
			body := map[string]any{"transition": map[string]string{"id": step.ID}}
			if len(fields) > 0 {
				body["fields"] = fields
			}
			return j.s.call(ctx, c, http.MethodPost, path, nil, body, nil)
		}
	}
	return &Fault{Message: "Jira offers no step to " + state + " from where the issue is.", Status: http.StatusConflict}
}

// marks are the characters Jira Data Center's wiki text gives a meaning.
var marks = regexp.MustCompile(`[\\{}\[\]!|*_^~+#-]`)

// prose is text as the version of the API takes it: Atlassian's document
// format in version 3, wiki text in version 2.
func (j jira) prose(c Connection, text string) any {
	if c.Provider == JiraDC {
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			words := strings.Split(line, " ")
			for k, word := range words {
				if !j.own(word) {
					words[k] = marks.ReplaceAllString(word, `\$0`)
				}
			}
			lines[i] = strings.Join(words, " ")
		}
		return strings.Join(lines, "\n")
	}
	return document(text, j.own)
}

// ownPath is what follows Iglu's address in one of its links, without a character
// that wiki text gives a meaning in the middle of an address.
var ownPath = regexp.MustCompile(`^/[A-Za-z0-9/?=&.%_-]*$`)

// own says whether a word is an address of Iglu's, the only ones shown as links.
func (j jira) own(word string) bool {
	rest, ok := strings.CutPrefix(word, j.s.BaseURL)
	return ok && ownPath.MatchString(rest)
}

type node map[string]any

// document is text in Atlassian's document format:
// https://developer.atlassian.com/cloud/jira/platform/apis/document/structure/
func document(text string, link func(string) bool) node {
	var paragraphs []node
	for _, block := range strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n\n") {
		var inline []node
		for i, line := range strings.Split(strings.Trim(block, "\n"), "\n") {
			if i > 0 {
				inline = append(inline, node{"type": "hardBreak"})
			}
			plain := ""
			for k, word := range strings.Split(line, " ") {
				if k > 0 {
					plain += " "
				}
				if !link(word) {
					plain += word
					continue
				}
				if plain != "" {
					inline, plain = append(inline, node{"type": "text", "text": plain}), ""
				}
				inline = append(inline, node{"type": "text", "text": word, "marks": []node{{"type": "link", "attrs": node{"href": word}}}})
			}
			if plain != "" {
				inline = append(inline, node{"type": "text", "text": plain})
			}
		}
		if inline == nil {
			inline = []node{}
		}
		paragraphs = append(paragraphs, node{"type": "paragraph", "content": inline})
	}
	return node{"type": "doc", "version": 1, "content": paragraphs}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

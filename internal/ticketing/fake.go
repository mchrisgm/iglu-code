package ticketing

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Fake plays a ServiceNow instance and a Jira site for mock mode and tests
// (spec §30), as far as Iglu uses them. It answers as their documentation
// describes; see D-716 for the pages.
type Fake struct {
	// Secret is the password, API token or client secret it takes.
	Secret string
	// Down makes it answer 503.
	Down bool

	mu      sync.Mutex
	tickets []*FakeTicket
	tokens  int
	// started keeps the ids of one start apart from those that Iglu still
	// remembers from an earlier one.
	started int64
}

// FakeTicket is one ticket in the fake.
type FakeTicket struct {
	Tool, Target, ID, Number string
	Fields                   map[string]any
	State                    string // Jira's status, or ServiceNow's approval field
	Comments                 []string
	Files                    []FakeFile
	approvals                []map[string]string
	moves                    []map[string]any
}

// FakeFile is an attachment.
type FakeFile struct {
	Name, Type string
	Data       []byte
}

// NewFake returns a Fake with two ServiceNow changes: CHG0030001, which is
// open, and CHG0030002, which is closed.
func NewFake(secret string) *Fake {
	f := &Fake{Secret: secret, started: time.Now().Unix()}
	for i, active := range []string{"true", "false"} {
		f.tickets = append(f.tickets, &FakeTicket{Tool: ServiceNow, Target: "change_request", ID: fmt.Sprintf("%032x", i+1),
			Number: fmt.Sprintf("CHG%07d", 30001+i), Fields: map[string]any{"active": active, "short_description": "Upgrade the core switch"}})
	}
	return f
}

// Open puts a ticket there that Iglu did not make.
func (f *Fake) Open(tool, target, number, title string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tickets = append(f.tickets, &FakeTicket{Tool: tool, Target: target, ID: fmt.Sprint(90000 + len(f.tickets)), Number: number, Fields: map[string]any{"short_description": title}, State: "New"})
}

// Tickets are copies of the tickets made since the start, the oldest first.
func (f *Fake) Tickets() []FakeTicket {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []FakeTicket{}
	for _, t := range f.tickets {
		if t.Fields["active"] == nil { // not one of the changes it starts with
			c := *t
			c.Comments, c.Files = slices.Clone(t.Comments), slices.Clone(t.Files)
			out = append(out, c)
		}
	}
	return out
}

// Texts are what Iglu filled in, as text.
func (t FakeTicket) Texts() map[string]string {
	out := map[string]string{}
	for k, v := range t.Fields {
		text := words(v)
		if text == "" {
			raw, _ := json.Marshal(v) // it came as JSON
			text = string(raw)
		}
		out[k] = text
	}
	return out
}

// Decide does what a person does who approves or rejects a ticket there.
func (f *Fake) Decide(number string, by Person, decision string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.numbered(number)
	if t == nil {
		return fmt.Errorf("the fake has no ticket %s", number)
	}
	if t.Tool == ServiceNow {
		row := map[string]string{"sysapproval": t.ID, "state": decision, "approver.name": by.Name}
		for i, key := range []string{"approver.email", "approver.user_name"} {
			if i < len(by.Logins) {
				row[key] = by.Logins[i]
			}
		}
		t.approvals, t.State = append(t.approvals, row), decision
		return nil
	}
	author := map[string]any{"displayName": by.Name}
	if len(by.Logins) > 0 {
		author["emailAddress"] = by.Logins[0]
	}
	t.move(strings.ToUpper(decision[:1])+decision[1:], author)
	return nil
}

// Close does what a team does that settles a ticket there: it puts it in state.
func (f *Fake) Close(number, state string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.numbered(number)
	switch {
	case t == nil:
		return fmt.Errorf("the fake has no ticket %s", number)
	case t.Tool == ServiceNow:
		t.Fields["state"] = state
	default:
		t.move(state, map[string]any{"displayName": "The service desk"})
	}
	return nil
}

func (t *FakeTicket) move(to string, author map[string]any) {
	t.moves = append(t.moves, map[string]any{"author": author, "created": time.Now().UTC().Format("2006-01-02T15:04:05.000-0700"),
		"items": []map[string]string{{"field": "status", "fromString": t.State, "toString": to}}})
	t.State = to
}

func (f *Fake) numbered(number string) *FakeTicket {
	for _, t := range f.tickets {
		if t.Number == number {
			return t
		}
	}
	return nil
}

func (f *Fake) found(tool, id string) *FakeTicket {
	for _, t := range f.tickets {
		if t.Tool == tool && (t.ID == id || t.Number == id) {
			return t
		}
	}
	return nil
}

// RoundTrip answers a request in this process, so that mock mode needs no
// address that resolves.
func (f *Fake) RoundTrip(r *http.Request) (*http.Response, error) {
	w := &answer{status: http.StatusOK, header: http.Header{}}
	f.ServeHTTP(w, r)
	if r.Body != nil {
		_ = r.Body.Close() // it was read
	}
	return &http.Response{StatusCode: w.status, Status: http.StatusText(w.status), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: w.header,
		Body: io.NopCloser(&w.body), ContentLength: int64(w.body.Len()), Request: r}, nil
}

type answer struct {
	status int
	header http.Header
	body   bytes.Buffer
}

func (a *answer) Header() http.Header         { return a.header }
func (a *answer) WriteHeader(status int)      { a.status = status }
func (a *answer) Write(b []byte) (int, error) { return a.body.Write(b) }

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down {
		reply(w, http.StatusServiceUnavailable, map[string]any{})
		return
	}
	if strings.HasSuffix(r.URL.Path, "/oauth_token.do") || r.URL.Host == "auth.atlassian.com" {
		f.token(w, r)
		return
	}
	_, password, basic := r.BasicAuth()
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if basic && password != f.Secret || !basic && bearer != f.Secret && bearer != fmt.Sprintf("fake-token-%d", f.tokens) {
		reply(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"message": "User Not Authenticated", "detail": "Required to provide Auth information"}})
		return
	}
	if _, path, ok := strings.Cut(r.URL.Path, "/api/now/"); ok {
		f.serviceNow(w, r, strings.Split(path, "/"))
		return
	}
	for _, version := range []string{"/rest/api/3/", "/rest/api/2/"} {
		if _, path, ok := strings.Cut(r.URL.Path, version); ok {
			f.jira(w, r, strings.Split(path, "/"), version == "/rest/api/3/")
			return
		}
	}
	http.NotFound(w, r)
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) // our own values, into memory or a test's connection
}

func (f *Fake) token(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil || r.PostForm.Get("grant_type") != "client_credentials" || r.PostForm.Get("client_secret") != f.Secret {
		reply(w, http.StatusUnauthorized, map[string]string{"error": "access_denied", "error_description": "The client secret is wrong."})
		return
	}
	f.tokens++
	reply(w, http.StatusOK, map[string]any{"access_token": fmt.Sprintf("fake-token-%d", f.tokens), "token_type": "Bearer", "expires_in": 1799})
}

func (f *Fake) serviceNow(w http.ResponseWriter, r *http.Request, path []string) {
	query := r.URL.Query()
	if path[0] == "attachment" {
		data, _ := io.ReadAll(r.Body) // a buffer of Iglu's
		t := f.found(ServiceNow, query.Get("table_sys_id"))
		if t == nil {
			reply(w, http.StatusNotFound, map[string]any{"error": map[string]string{"message": "No Record found"}})
			return
		}
		t.Files = append(t.Files, FakeFile{Name: query.Get("file_name"), Type: r.Header.Get("Content-Type"), Data: data})
		reply(w, http.StatusCreated, map[string]any{"result": map[string]string{"sys_id": fmt.Sprintf("%032x", len(t.Files))}})
		return
	}
	table := path[1]
	if len(path) > 2 {
		t := f.found(ServiceNow, path[2])
		if t == nil {
			reply(w, http.StatusNotFound, map[string]any{"error": map[string]string{"message": "No Record found", "detail": "Record doesn't exist or ACL restricts the record retrieval"}})
			return
		}
		if r.Method == http.MethodPatch {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body) // Iglu's own JSON
			for k, v := range body {
				if k == "comments" {
					t.Comments = append(t.Comments, fmt.Sprint(v))
					continue
				}
				t.Fields[k] = v
			}
		}
		result := map[string]any{}
		for _, field := range strings.Split(query.Get("sysparm_fields"), ",") {
			result[field] = shown(t.value(field), query.Get("sysparm_display_value") == "all")
		}
		reply(w, http.StatusOK, map[string]any{"result": result})
		return
	}
	if r.Method == http.MethodPost {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body) // Iglu's own JSON
		prefix, ok := map[string]string{"incident": "INC", "change_request": "CHG", "sc_request": "REQ"}[table]
		if !ok {
			prefix = "TKT"
		}
		n := len(f.tickets) + 1
		t := &FakeTicket{Tool: ServiceNow, Target: table, ID: fmt.Sprintf("%016x%016x", f.started, n), Number: fmt.Sprintf("%s%07d", prefix, 10000+n), Fields: body, State: "requested"}
		f.tickets = append(f.tickets, t)
		reply(w, http.StatusCreated, map[string]any{"result": map[string]string{"sys_id": t.ID, "number": t.Number}})
		return
	}
	rows := []map[string]string{}
	field, value, _ := strings.Cut(query.Get("sysparm_query"), "=")
	for _, t := range f.tickets {
		if t.Tool != ServiceNow {
			continue
		}
		if table == "sysapproval_approver" {
			if t.ID == value {
				rows = append(rows, t.approvals...)
			}
			continue
		}
		if (t.Target == table || table == "task") && (field == "" || t.value(field) == value) {
			rows = append(rows, map[string]string{"sys_id": t.ID, "number": t.Number, "correlation_id": t.value("correlation_id"), "active": t.value("active"), "sys_class_name": t.Target})
		}
	}
	reply(w, http.StatusOK, map[string]any{"result": rows})
}

func (t *FakeTicket) value(field string) string {
	switch field {
	case "sys_id":
		return t.ID
	case "number":
		return t.Number
	case "approval":
		return t.State
	}
	if v, ok := t.Fields[field]; ok {
		return fmt.Sprint(v)
	}
	return ""
}

func shown(value string, all bool) any {
	if !all {
		return value
	}
	show := value
	if value != "" {
		show = strings.ToUpper(value[:1]) + value[1:]
	}
	return map[string]string{"value": value, "display_value": show}
}

func (f *Fake) jira(w http.ResponseWriter, r *http.Request, path []string, cloud bool) {
	if path[0] == "myself" {
		reply(w, http.StatusOK, map[string]string{"displayName": "Iglu service account"})
		return
	}
	if len(path) == 1 {
		var body struct {
			Fields map[string]any `json:"fields"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body) // Iglu's own JSON
		if _, text := body.Fields["description"].(string); body.Fields["description"] != nil && text == cloud {
			reply(w, http.StatusBadRequest, map[string]any{"errorMessages": []string{}, "errors": map[string]string{"description": "Operation value must be an Atlassian Document (see the Atlassian Document Format)"}})
			return
		}
		project, _ := body.Fields["project"].(map[string]any)
		key := fmt.Sprint(project["key"])
		n := len(f.tickets) + 1
		t := &FakeTicket{Tool: JiraCloud, Target: key, ID: fmt.Sprintf("%d%05d", f.started, n), Number: fmt.Sprintf("%s-%d", key, n), Fields: body.Fields, State: "To Do"}
		f.tickets = append(f.tickets, t)
		reply(w, http.StatusCreated, map[string]string{"id": t.ID, "key": t.Number, "self": "https://jira.example/rest/api/3/issue/" + t.ID})
		return
	}
	t := f.found(JiraCloud, path[1])
	if t == nil {
		reply(w, http.StatusNotFound, map[string]any{"errorMessages": []string{"Issue does not exist or you do not have permission to see it."}, "errors": map[string]string{}})
		return
	}
	steps := []string{"To Do", "Approved", "Rejected", "Done"}
	switch {
	case len(path) == 2:
		reply(w, http.StatusOK, map[string]any{"id": t.ID, "key": t.Number, "fields": map[string]any{"status": map[string]string{"name": t.State}},
			"changelog": map[string]any{"histories": append([]map[string]any{}, t.moves...)}})
	case path[2] == "comment":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body) // Iglu's own JSON
		t.Comments = append(t.Comments, words(body["body"]))
		reply(w, http.StatusCreated, map[string]string{"id": fmt.Sprint(len(t.Comments))})
	case path[2] == "attachments":
		t.attach(w, r)
	case r.Method == http.MethodGet: // transitions
		list := []map[string]any{}
		for i, name := range steps {
			list = append(list, map[string]any{"id": fmt.Sprint(i), "name": name, "to": map[string]string{"name": name}})
		}
		reply(w, http.StatusOK, map[string]any{"transitions": list})
	default:
		var body struct {
			Transition struct {
				ID int `json:"id,string"`
			} `json:"transition"`
			Fields map[string]any `json:"fields"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body) // Iglu's own JSON
		t.move(steps[body.Transition.ID], map[string]any{"displayName": "Iglu service account"})
		for k, v := range body.Fields {
			t.Fields[k] = v
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (t *FakeTicket) attach(w http.ResponseWriter, r *http.Request) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || r.Header.Get("X-Atlassian-Token") != "no-check" {
		reply(w, http.StatusForbidden, map[string]any{"errorMessages": []string{"XSRF check failed"}})
		return
	}
	part, err := multipart.NewReader(r.Body, params["boundary"]).NextPart()
	if err != nil || part.FormName() != "file" {
		reply(w, http.StatusBadRequest, map[string]any{"errorMessages": []string{"There is no file."}})
		return
	}
	data, _ := io.ReadAll(part) // a buffer of Iglu's
	t.Files = append(t.Files, FakeFile{Name: part.FileName(), Type: part.Header.Get("Content-Type"), Data: data})
	reply(w, http.StatusOK, []any{})
}

// words is the text of a value, a document's as well.
func words(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		out := ""
		for _, x := range v {
			out += words(x)
		}
		return out
	case map[string]any:
		if v["type"] == "hardBreak" {
			return "\n"
		}
		return words(v["text"]) + words(v["content"])
	}
	return ""
}

package ticketing

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func jsonOf(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func nowMapping(kind string) Mapping {
	return Mapping{Kind: kind, CreateTicket: true, Connection: "servicenow-oauth", Target: "sc_request", Category: "Software",
		Fields:         map[string]string{"short_description": "[Iglu] {request.type}: {request.summary}", "description": "{requester.name} ({requester.upn}): {request.justification}\n\n{link}"},
		ApprovalSource: InTicket, StateField: "approval", ApprovedStates: []string{"approved"}, RejectedStates: []string{"rejected"}, ClosedState: "3",
		CloseFields: map[string]string{"close_notes": "{outcome} by {decided_by}. {comment}"}}
}

func TestMappingsAreKeptAndChecked(t *testing.T) {
	s, _, _ := newService(t)
	ctx := t.Context()
	connect(t, s, "servicenow-oauth")
	connect(t, s, "jira-cloud-oauth")
	all, err := s.Mappings(ctx)
	if err != nil || len(all) != len(Kinds) || all[0].CreateTicket || all[0].Version != 0 || all[0].ApprovalSource != InIglu {
		t.Fatalf("before anyone maps anything: %+v, %v", all, err)
	}
	m, err := s.PutMapping(ctx, nowMapping(AccessRequest))
	if err != nil || m.Version != 1 || m.Fields["short_description"] == "" {
		t.Fatalf("put: %+v, %v", m, err)
	}
	if _, err := s.PutMapping(ctx, nowMapping(AccessRequest)); err == nil {
		t.Error("a mapping was written over by someone who had not read it")
	}
	m.ApprovalSource = InIglu
	if m, err = s.PutMapping(ctx, m); err != nil || m.Version != 2 {
		t.Errorf("change: %+v, %v", m, err)
	}
	early := nowMapping(DownloadRequest)
	early.Version = 3
	_, err = s.PutMapping(ctx, early)
	problem(t, err, "conflict", "")
	_, err = s.PutMapping(ctx, nowMapping("lunch_request"))
	problem(t, err, "not_found", "")

	for name, bad := range map[string]struct {
		field  string
		change func(*Mapping)
	}{
		"no such connection":  {"connection", func(m *Mapping) { m.Connection = "gone" }},
		"a system table":      {"target", func(m *Mapping) { m.Target = "sys_user" }},
		"a path":              {"target", func(m *Mapping) { m.Target = "incident/../sys_user" }},
		"no project":          {"target", func(m *Mapping) { m.Connection, m.Target = "jira-cloud-oauth", "a b" }},
		"no issue type":       {"category", func(m *Mapping) { m.Connection, m.Target, m.Category = "jira-cloud-oauth", "OPS", "" }},
		"no title":            {"fields", func(m *Mapping) { delete(m.Fields, "short_description") }},
		"an own field":        {"fields", func(m *Mapping) { m.Fields["correlation_id"] = "x" }},
		"a bad field":         {"fields", func(m *Mapping) { m.Fields["a b"] = "x" }},
		"no such placeholder": {"fields", func(m *Mapping) { m.Fields["urgency"] = "{request.urgency}" }},
		"an outcome too soon": {"fields", func(m *Mapping) { m.Fields["urgency"] = "{outcome}" }},
		"an empty value":      {"fields", func(m *Mapping) { m.Fields["urgency"] = " " }},
		"the state itself":    {"close_fields", func(m *Mapping) { m.CloseFields["state"] = "7" }},
		"fields without one":  {"closed_state", func(m *Mapping) { m.ClosedState = "" }},
		"no such source":      {"approval_source", func(m *Mapping) { m.ApprovalSource = "nobody" }},
		"an approved report":  {"approval_source", func(m *Mapping) { m.Kind = ProblemReport }},
		"no state field":      {"state_field", func(m *Mapping) { m.StateField = "" }},
		"no yes":              {"approved_states", func(m *Mapping) { m.ApprovedStates = nil }},
		"no no":               {"rejected_states", func(m *Mapping) { m.RejectedStates = []string{" "} }},
		"yes and no":          {"rejected_states", func(m *Mapping) { m.RejectedStates = []string{"Approved"} }},
	} {
		m := nowMapping(DataAccessRequest)
		bad.change(&m)
		_, err := s.PutMapping(ctx, m)
		t.Log(name)
		problem(t, err, "invalid", bad.field)
	}
}

func TestTemplatesAreFilledWithoutLettingARequestAddToThem(t *testing.T) {
	r := Request{Kind: AccessRequest, ID: "42", Requester: Requester{Name: "Dave", UPN: "dave@firm.example"},
		Summary: "8 cores\nfor {requester.name}", Justification: "[code]<img src=x>[/code] {link}", Link: "https://iglu.firm.example/requests", Outcome: "Approved"}
	got := fill(map[string]string{
		"summary":     "{request.type}: {request.summary} " + strings.Repeat("x", 400),
		"description": "{requester.upn}\n{request.justification}",
		"priority":    `{"name": "High", "why": ["{request.id}"]}`,
		"odd":         "{not json",
	}, r)
	if text := got["summary"].(string); !strings.HasPrefix(text, "Access request: 8 cores for {requester.name} xx") || len([]rune(text)) != 250 || !strings.HasSuffix(text, "…") {
		t.Errorf("summary %q", got["summary"])
	}
	if got["description"] != "dave@firm.example\n(code)<img src=x>(/code) {link}" {
		t.Errorf("description %q", got["description"])
	}
	if want := map[string]any{"name": "High", "why": []any{"42"}}; !reflect.DeepEqual(got["priority"], want) {
		t.Errorf("priority %v", got["priority"])
	}
	if got["odd"] != "{not json" {
		t.Errorf("odd %v", got["odd"])
	}
}

func TestAPreviewShowsASampleOfEveryKind(t *testing.T) {
	s, _, _ := newService(t)
	connect(t, s, "servicenow-oauth")
	for _, k := range Kinds {
		m := nowMapping(k.ID)
		m.ApprovalSource = InIglu
		p, err := s.Preview(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		if title := p.Fields["short_description"].(string); title != "[Iglu] "+k.Name+": "+k.Sample.Summary || p.Target != "sc_request" {
			t.Errorf("%s: %q", k.ID, title)
		}
	}
	if len(Placeholders()) != 10 {
		t.Errorf("placeholders %v", Placeholders())
	}
}

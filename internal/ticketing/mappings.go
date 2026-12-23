package ticketing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// The kinds of request that can become tickets (spec §13.5). A new kind needs
// an entry in Kinds and its rows in the view ticket_requests; what decides it
// is given to the worker.
const (
	AccessRequest     = "access_request"
	DataAccessRequest = "data_access_request"
	DownloadRequest   = "download_request"
	Transfer          = "transfer"
	ChangeRequest     = "change_request"
	TeamTemplate      = "template_publish"
	BarrierCrossing   = "barrier_crossing"
	ProblemReport     = "problem_report"
	CollabInvite      = "collab_invite"
)

// Kind is one kind of request.
type Kind struct {
	ID string
	// Name is what a ticket and the pages call one.
	Name string
	// Sample is what the preview shows a mapping with.
	Sample Request
	// page is where one is decided in Iglu, with ID for its own.
	page string
	// sum says in a few words what one asks for.
	sum func(r store.TicketRequestRow, d detail) string
}

var sampleRequester = Requester{Name: "Dave Okafor", UPN: "dave@firm.example"}

// Kinds are all of them, in the order the pages list them.
var Kinds = []Kind{
	{AccessRequest, "Access request", Request{Summary: "Cores per igloo: 8, for 30 days", Justification: "The nightly risk model no longer fits into 4 cores."}, "/requests", sumAccess},
	{DataAccessRequest, "Data access request", Request{Summary: "Read access to Trades PROD, for 30 days", Justification: "Reconciling the March trades.", Source: "Trades PROD", Classification: "restricted"}, "/requests", sumData},
	{DownloadRequest, "Download request", Request{Summary: "2 files (3 MB) from risk-models", Justification: "The charts for the monthly report.", Igloo: "risk-models"}, "/approvals/downloads/ID", sumDownload},
	{Transfer, "Transfer", Request{Summary: "risk-models, from Dave Okafor to Fiona Berg", Justification: "I am moving to another team.", Igloo: "risk-models"}, "/?transfer=ID", sumTransfer},
	{ChangeRequest, "Change request", Request{Summary: "Change a policy: Developer-Standard", Justification: "Developers need a bigger disk."}, "/admin/changes/ID", sumChange},
	{TeamTemplate, "Team template approval", Request{Summary: "Quant base, for Quants", Justification: "Adds the pricing library.", Igloo: "risk-models"}, "/team-templates?publish=ID", sumTemplate},
	{CollabInvite, "Collaboration invite", Request{Summary: "Fiona Berg, to work in risk-models, for 60 minutes", Justification: "Fiona knows the pricing library.", Igloo: "risk-models"}, "/", sumCollab},
	{BarrierCrossing, "Information barrier crossing", Request{Summary: "Research and Trading, for 7 days", Justification: "Legal asked for a joint review."}, "/admin/barriers", sumCrossing},
	{ProblemReport, "Problem report", Request{Summary: "A problem in risk-models", Justification: "The terminal stops after a minute. It started this morning. Restarting did not help.", Igloo: "risk-models"}, "/admin/problems/ID", sumProblem},
}

func kindOf(id string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.ID == id })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

// Where the decision on a request is made.
const (
	InIglu   = "iglu"
	InTicket = "ticket"
	Either   = "either"
)

// Mapping says what one kind of request becomes in a ticketing tool.
type Mapping struct {
	Kind         string
	CreateTicket bool
	Connection   string
	// Target is a ServiceNow table, or a Jira project's key.
	Target string
	// Category is a ServiceNow category, or a Jira issue type.
	Category string
	// Fields gives each field of the tool the template of its value.
	Fields         map[string]string
	ApprovalSource string
	// StateField holds the decision in ServiceNow. Jira's is the status.
	StateField                     string
	ApprovedStates, RejectedStates []string
	// ClosedState is what a ticket becomes when its request is over, and
	// CloseFields what else is set then.
	ClosedState string
	CloseFields map[string]string
	// Version is 0 for a kind nobody has mapped yet.
	Version   int
	UpdatedAt time.Time
}

// Requester is who asks for something.
type Requester struct{ ID, Name, UPN string }

// Request is a request as the templates see it.
type Request struct {
	Kind, ID               string
	Requester              Requester
	Summary, Justification string
	Igloo                  string
	Source, Classification string
	// Link is where it is in Iglu.
	Link string
	// Outcome, DecidedBy and Comment are of one that is over.
	Outcome, DecidedBy, Comment string
}

// placeholders are what a template can name.
var placeholders = map[string]func(Request) string{
	"requester.name":        func(r Request) string { return r.Requester.Name },
	"requester.upn":         func(r Request) string { return r.Requester.UPN },
	"request.type":          func(r Request) string { k, _ := kindOf(r.Kind); return k.Name },
	"request.id":            func(r Request) string { return r.ID },
	"request.summary":       func(r Request) string { return r.Summary },
	"request.justification": func(r Request) string { return r.Justification },
	"igloo.name":            func(r Request) string { return r.Igloo },
	"source.name":           func(r Request) string { return r.Source },
	"source.classification": func(r Request) string { return r.Classification },
	"link":                  func(r Request) string { return r.Link },
}

// closing are the placeholders that only the fields of a finished ticket have.
var closing = map[string]func(Request) string{
	"outcome":    func(r Request) string { return r.Outcome },
	"decided_by": func(r Request) string { return r.DecidedBy },
	"comment":    func(r Request) string { return r.Comment },
}

// Placeholders lists what a template can name, for the pages.
func Placeholders() []string { return sortedKeys(placeholders) }

var (
	placeholder  = regexp.MustCompile(`\{([a-z]+(?:[._][a-z]+)*)\}`)
	nowTable     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,79}$`)
	jiraProject  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,254}$`)
	fieldName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,79}$`)
	errNoMapping = &Problem{Code: "not_found", Message: "Iglu has no requests of that kind."}
	// singleLine are the fields that hold one line, and how much of it.
	singleLine = map[string]int{"short_description": 160, "summary": 250}
	// ownFields are set by Iglu itself.
	ownFields = map[string][]string{
		ServiceNow: {"category", "correlation_id", "correlation_display"},
		JiraCloud:  {"project", "issuetype"},
		JiraDC:     {"project", "issuetype"},
	}
)

const (
	templateLimit = 4000
	valueLimit    = 30000 // Jira's text fields take 32,767 characters
)

// Mappings lists every kind of request with its mapping, the ones nobody has
// mapped yet as not making tickets.
func (s *Service) Mappings(ctx context.Context) ([]Mapping, error) {
	rows, err := store.New(s.pool).TicketMappings(ctx)
	if err != nil {
		return nil, fmt.Errorf("ticketing: mappings: %w", err)
	}
	written := map[string]Mapping{}
	for _, r := range rows {
		m, err := mappingOf(r)
		if err != nil {
			return nil, err
		}
		written[m.Kind] = m
	}
	out := make([]Mapping, len(Kinds))
	for i, k := range Kinds {
		m, ok := written[k.ID]
		if !ok {
			m = Mapping{Kind: k.ID, ApprovalSource: InIglu, Fields: map[string]string{}, CloseFields: map[string]string{}}
		}
		out[i] = m
	}
	return out, nil
}

// Mapping returns one kind's.
func (s *Service) Mapping(ctx context.Context, kind string) (Mapping, error) {
	all, err := s.Mappings(ctx)
	if err != nil {
		return Mapping{}, err
	}
	for _, m := range all {
		if m.Kind == kind {
			return m, nil
		}
	}
	return Mapping{}, errNoMapping
}

// PutMapping writes a kind's mapping, at the version the caller read.
func (s *Service) PutMapping(ctx context.Context, m Mapping) (Mapping, error) {
	m, err := s.checkMapping(ctx, m)
	if err != nil {
		return Mapping{}, err
	}
	fields, err := json.Marshal(m.Fields)
	if err != nil {
		return Mapping{}, fmt.Errorf("ticketing: %w", err)
	}
	closeFields, err := json.Marshal(m.CloseFields)
	if err != nil {
		return Mapping{}, fmt.Errorf("ticketing: %w", err)
	}
	n, err := store.New(s.pool).PutTicketMapping(ctx, store.PutTicketMappingParams{Kind: m.Kind, CreateTicket: m.CreateTicket, IntegrationID: m.Connection,
		Target: m.Target, Category: m.Category, Fields: fields, ApprovalSource: m.ApprovalSource, StateField: m.StateField, ApprovedStates: m.ApprovedStates,
		RejectedStates: m.RejectedStates, ClosedState: m.ClosedState, CloseFields: closeFields,
		Version: int32(m.Version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23503" {
		return Mapping{}, invalid("connection", "There is no ticketing connection with that id.")
	}
	if err != nil {
		return Mapping{}, fmt.Errorf("ticketing: write a mapping: %w", err)
	}
	if n == 0 {
		return Mapping{}, &Problem{Code: "conflict", Message: "Someone else changed this mapping. Reload it and make your change again."}
	}
	return s.Mapping(ctx, m.Kind)
}

// checkMapping trims m and refuses what would make no good tickets.
func (s *Service) checkMapping(ctx context.Context, m Mapping) (Mapping, error) {
	if _, ok := kindOf(m.Kind); !ok {
		return m, errNoMapping
	}
	c, err := s.Connection(ctx, m.Connection)
	if p := (*Problem)(nil); errors.As(err, &p) {
		return m, invalid("connection", "Choose the ticketing connection that takes these tickets.")
	}
	if err != nil {
		return m, err
	}
	m.Target, m.Category = strings.TrimSpace(m.Target), strings.TrimSpace(m.Category)
	m.StateField, m.ClosedState = strings.TrimSpace(m.StateField), strings.TrimSpace(m.ClosedState)
	line := "summary"
	if c.Provider == ServiceNow {
		line = "short_description"
		if !nowTable.MatchString(m.Target) || strings.HasPrefix(m.Target, "sys_") {
			return m, invalid("target", "Name the ServiceNow table, such as incident or sc_request.")
		}
	} else {
		if m.Target = strings.ToUpper(m.Target); !jiraProject.MatchString(m.Target) {
			return m, invalid("target", "Give the key of the Jira project, such as OPS.")
		}
		if m.Category == "" {
			return m, invalid("category", "Name the issue type, such as Task.")
		}
	}
	if len(m.Category) > 100 {
		return m, invalid("category", "Keep it to 100 characters.")
	}
	if m.Fields, err = checkFields("fields", c.Provider, m.Fields, false); err != nil {
		return m, err
	}
	if m.Fields[line] == "" {
		return m, invalid("fields", "Every ticket needs the field "+line+".")
	}
	if m.CloseFields, err = checkFields("close_fields", c.Provider, m.CloseFields, true); err != nil {
		return m, err
	}
	if len(m.CloseFields) > 0 && m.ClosedState == "" {
		return m, invalid("closed_state", "Name the state that these fields go with.")
	}
	if len(m.ClosedState) > 100 {
		return m, invalid("closed_state", "Keep it to 100 characters.")
	}
	return checkSource(m, c.Provider)
}

// checkSource checks where decisions are made, and which states stand for them.
func checkSource(m Mapping, provider string) (Mapping, error) {
	var err error
	if m.ApprovedStates, err = checkStates("approved_states", m.ApprovedStates); err != nil {
		return m, err
	}
	if m.RejectedStates, err = checkStates("rejected_states", m.RejectedStates); err != nil {
		return m, err
	}
	switch {
	case !slices.Contains([]string{InIglu, InTicket, Either}, m.ApprovalSource):
		return m, invalid("approval_source", "Choose iglu, ticket or either.")
	case m.ApprovalSource != InIglu && m.Kind == ProblemReport:
		return m, invalid("approval_source", "A problem report asks for no approval.")
	case provider != ServiceNow || m.Kind == ProblemReport: // a report's ticket is read for its state
		m.StateField = ""
	case m.StateField != "" && !nowTable.MatchString(m.StateField):
		return m, invalid("state_field", "Name the ServiceNow field, such as approval.")
	case m.StateField == "" && m.ApprovalSource != InIglu:
		return m, invalid("state_field", "Name the field that holds the decision, such as approval.")
	}
	if m.ApprovalSource == InIglu {
		return m, nil
	}
	if len(m.ApprovedStates) == 0 {
		return m, invalid("approved_states", "Name at least one state that means yes.")
	}
	if len(m.RejectedStates) == 0 {
		return m, invalid("rejected_states", "Name at least one state that means no.")
	}
	for _, yes := range m.ApprovedStates {
		if slices.ContainsFunc(m.RejectedStates, func(no string) bool { return strings.EqualFold(yes, no) }) {
			return m, invalid("rejected_states", yes+" cannot mean both yes and no.")
		}
	}
	return m, nil
}

func checkStates(field string, states []string) ([]string, error) {
	out := []string{}
	for _, st := range states {
		if st = strings.TrimSpace(st); st == "" || slices.Contains(out, st) {
			continue
		}
		if len(st) > 100 {
			return nil, invalid(field, "Keep each state to 100 characters.")
		}
		out = append(out, st)
	}
	if len(out) > 20 {
		return nil, invalid(field, "List up to 20 states.")
	}
	return out, nil
}

func checkFields(field, provider string, in map[string]string, closes bool) (map[string]string, error) {
	out := map[string]string{}
	if len(in) > 50 {
		return nil, invalid(field, "Map up to 50 fields.")
	}
	for _, name := range sortedKeys(in) {
		value := strings.TrimSpace(in[name])
		name = strings.TrimSpace(name)
		switch {
		case !fieldName.MatchString(name) || provider == ServiceNow && (!nowTable.MatchString(name) || strings.HasPrefix(name, "sys_")):
			return nil, invalid(field, fmt.Sprintf("%q is not the name of a field.", name))
		case slices.Contains(ownFields[provider], name) || closes && provider == ServiceNow && name == "state":
			return nil, invalid(field, "Iglu sets the field "+name+" itself.")
		case value == "":
			return nil, invalid(field, "Give the field "+name+" a value, or take it out.")
		case len(value) > templateLimit:
			return nil, invalid(field, fmt.Sprintf("Keep the template of %s to %d characters.", name, templateLimit))
		}
		for _, p := range placeholder.FindAllStringSubmatch(value, -1) {
			if placeholders[p[1]] == nil && (!closes || closing[p[1]] == nil) {
				return nil, invalid(field, fmt.Sprintf("The template of %s names %s, which Iglu does not know.", name, p[0]))
			}
		}
		out[name] = value
	}
	return out, nil
}

// fill gives every field its value for r. A template that is a JSON object or
// a list stays one, for fields such as Jira's {"name": "High"}.
func fill(fields map[string]string, r Request) map[string]any {
	out := map[string]any{}
	for name, template := range fields {
		var object any
		if (template[0] == '{' || template[0] == '[') && json.Unmarshal([]byte(template), &object) == nil {
			out[name] = fillLeaves(object, r)
			continue
		}
		text := expand(template, r)
		if n, ok := singleLine[name]; ok {
			text = clip(strings.Join(strings.Fields(text), " "), n)
		}
		out[name] = clip(text, valueLimit)
	}
	return out
}

func fillLeaves(v any, r Request) any {
	switch v := v.(type) {
	case string:
		return expand(v, r)
	case []any:
		for i := range v {
			v[i] = fillLeaves(v[i], r)
		}
	case map[string]any:
		for k := range v {
			v[k] = fillLeaves(v[k], r)
		}
	}
	return v
}

func expand(template string, r Request) string {
	return strings.TrimSpace(placeholder.ReplaceAllStringFunc(template, func(p string) string {
		name := p[1 : len(p)-1]
		if get := placeholders[name]; get != nil {
			return tagged.ReplaceAllString(get(r), "($1)")
		}
		if get := closing[name]; get != nil {
			return tagged.ReplaceAllString(get(r), "($1)")
		}
		return p
	}))
}

// Preview is the ticket that a sample request would become.
type Preview struct {
	Connection       Connection
	Target, Category string
	Fields           map[string]any
}

// Preview fills m's templates with the kind's sample request.
func (s *Service) Preview(ctx context.Context, m Mapping) (Preview, error) {
	m, err := s.checkMapping(ctx, m)
	if err != nil {
		return Preview{}, err
	}
	c, err := s.Connection(ctx, m.Connection)
	if err != nil {
		return Preview{}, err
	}
	k, _ := kindOf(m.Kind)
	r := k.Sample
	r.Kind, r.ID, r.Requester = k.ID, "00000000-0000-4000-8000-000000000000", sampleRequester
	r.Link = s.link(k, r.ID)
	return Preview{Connection: c, Target: m.Target, Category: m.Category, Fields: fill(m.Fields, r)}, nil
}

func mappingOf(r store.TicketMapping) (Mapping, error) {
	m := Mapping{Kind: r.Kind, CreateTicket: r.CreateTicket, Connection: r.IntegrationID, Target: r.Target, Category: r.Category,
		ApprovalSource: r.ApprovalSource, StateField: r.StateField, ApprovedStates: r.ApprovedStates, RejectedStates: r.RejectedStates,
		ClosedState: r.ClosedState, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
	if err := errors.Join(json.Unmarshal(r.Fields, &m.Fields), json.Unmarshal(r.CloseFields, &m.CloseFields)); err != nil {
		return m, fmt.Errorf("ticketing: the mapping of %s: %w", r.Kind, err)
	}
	return m, nil
}

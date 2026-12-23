package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// maxNote is how long the note on a closed alert may be.
const maxNote = 2000

// Viewer is someone looking at alerts, with what their role reaches (spec
// §4.1) and whom information barriers hide from them (spec §5.9). Nobody
// sees an alert about themselves.
type Viewer struct {
	ID                  string
	Everywhere          bool
	CostCentres, Groups []string
	// Barred are people a barrier keeps from them, Opened the igloos of
	// those that a crossing opens.
	Barred, Opened []string
}

// Filter narrows a list of alerts.
type Filter struct {
	Statuses, Severities        []string
	Rule, User, Igloo, Assignee string
	// Before is the alert the page before ended with.
	Before string
	Limit  int
}

// Ref names a person, igloo or team; the zero Ref is none.
type Ref struct{ ID, Name string }

// Seen is an alert as its viewers see it.
type Seen struct {
	ID, RuleID, RuleName, Severity, Status string
	StatusAt, FirstAt, LastAt              time.Time
	Person, StatusBy, Assignee, Team       Ref
	// Igloo keeps its name when the igloo is gone; Status is then empty.
	Igloo struct {
		Ref
		Status string
	}
	Count    int
	Note     string
	Evidence Evidence
	Actions  []Action
}

var (
	errNoAlert = &Problem{Code: "not_found", Message: "There is no such alert, or your role does not cover it."}
	errClosed  = &Problem{Code: "closed", Message: "This alert is already closed. If it happens again, Iglu raises a new one."}
)

// List returns alerts the viewer may see, newest first.
func (s *Service) List(ctx context.Context, v Viewer, f Filter) ([]Seen, error) {
	return s.list(ctx, v, store.ListAlertsParams{Statuses: append([]string{}, f.Statuses...), Severities: append([]string{}, f.Severities...),
		RuleID: pgtype.Text{String: f.Rule, Valid: f.Rule != ""}, UserID: uuid(f.User), IglooID: uuid(f.Igloo), AssigneeID: uuid(f.Assignee), Before: uuid(f.Before),
		MaxRows: int32(f.Limit)}) //nolint:gosec // G115: a page
}

func (s *Service) list(ctx context.Context, v Viewer, p store.ListAlertsParams) ([]Seen, error) {
	p.Viewer, p.Everywhere, p.CostCentres, p.Groups, p.Barred, p.Opened = uuid(v.ID), v.Everywhere, append([]string{}, v.CostCentres...), uuids(v.Groups), uuids(v.Barred), uuids(v.Opened)
	rows, err := store.New(s.pool).ListAlerts(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("alerts: list: %w", err)
	}
	out := make([]Seen, len(rows))
	for i, r := range rows {
		if out[i], err = seen(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func seen(r store.ListAlertsRow) (Seen, error) {
	a := r.Alert
	ref := func(id pgtype.UUID, name string) Ref {
		if !id.Valid {
			return Ref{}
		}
		return Ref{ID: id.String(), Name: name}
	}
	out := Seen{ID: a.ID.String(), RuleID: a.RuleID, RuleName: a.RuleName, Severity: a.Severity, Status: a.Status, StatusAt: a.StatusAt.Time, FirstAt: a.FirstAt.Time, LastAt: a.LastAt.Time,
		Person: ref(a.UserID, r.Person), StatusBy: ref(a.StatusBy, r.StatusByName), Assignee: ref(a.AssigneeID, r.Assignee), Count: int(a.Count), Note: a.ResolutionNote}
	var on Subject
	if err := errors.Join(json.Unmarshal(a.SubjectJson, &on), json.Unmarshal(a.EvidenceJson, &out.Evidence), json.Unmarshal(a.ActionsJson, &out.Actions)); err != nil {
		return Seen{}, fmt.Errorf("alerts: read %s: %w", out.ID, err)
	}
	out.Igloo.Ref, out.Igloo.Status = ref(a.IglooID, on.IglooName), r.IglooStatus
	if r.IglooName != "" {
		out.Igloo.Name = r.IglooName
	}
	if on.Group != "" {
		out.Team = Ref{ID: on.Group, Name: r.Team}
	}
	return out, nil
}

// Get returns one alert.
func (s *Service) Get(ctx context.Context, v Viewer, id string) (Seen, error) {
	rows, err := s.list(ctx, v, store.ListAlertsParams{ID: uuid(id), Statuses: []string{}, Severities: []string{}, MaxRows: 1})
	if err != nil {
		return Seen{}, err
	}
	if len(rows) == 0 || !uuid(id).Valid {
		return Seen{}, errNoAlert
	}
	return rows[0], nil
}

// Counts are alerts by severity.
type Counts struct {
	Low      int `json:"low"`
	Medium   int `json:"medium"`
	High     int `json:"high"`
	Critical int `json:"critical"`
}

// Total is how many there are.
func (c Counts) Total() int { return c.Low + c.Medium + c.High + c.Critical }

// Worst is the highest severity among them, empty for none.
func (c Counts) Worst() string {
	switch {
	case c.Critical > 0:
		return "critical"
	case c.High > 0:
		return "high"
	case c.Medium > 0:
		return "medium"
	case c.Low > 0:
		return "low"
	}
	return ""
}

func (c *Counts) add(severity string, n int) {
	switch severity {
	case "low":
		c.Low += n
	case "medium":
		c.Medium += n
	case "high":
		c.High += n
	case "critical":
		c.Critical += n
	}
}

// Unresolved counts the alerts that are not closed yet: all of them, and
// those about each igloo by its id.
type Unresolved struct {
	All    Counts
	Igloos map[string]Counts
}

// Open counts the alerts the viewer may see that are not closed yet.
func Open(ctx context.Context, q *store.Queries, v Viewer) (Unresolved, error) {
	rows, err := q.OpenAlertCounts(ctx, store.OpenAlertCountsParams{Viewer: uuid(v.ID), Everywhere: v.Everywhere, CostCentres: append([]string{}, v.CostCentres...),
		Groups: uuids(v.Groups), Barred: uuids(v.Barred), Opened: uuids(v.Opened)})
	if err != nil {
		return Unresolved{}, fmt.Errorf("alerts: count: %w", err)
	}
	out := Unresolved{Igloos: map[string]Counts{}}
	for _, r := range rows {
		out.All.add(r.Severity, int(r.N))
		if r.IglooID.Valid {
			c := out.Igloos[r.IglooID.String()]
			c.add(r.Severity, int(r.N))
			out.Igloos[r.IglooID.String()] = c
		}
	}
	return out, nil
}

// Open is Open on the service's database.
func (s *Service) Open(ctx context.Context, v Viewer) (Unresolved, error) {
	return Open(ctx, store.New(s.pool), v)
}

// SetStatus acknowledges an alert, or closes it as resolved, with a note, or
// as a false positive (spec §17.4).
func (s *Service) SetStatus(ctx context.Context, v Viewer, id, status, note string) (Seen, error) {
	note = strings.TrimSpace(note)
	switch {
	case status == "resolved" && note == "":
		return Seen{}, invalid("note", "Say what it was and what you did.")
	case utf8.RuneCountInString(note) > maxNote:
		return Seen{}, invalid("note", fmt.Sprintf("Use at most %d characters.", maxNote))
	}
	return s.change(ctx, v, id, func(q *store.Queries, a store.Alert) error {
		if a.Status == status {
			return &Problem{Code: "acknowledged", Message: "Someone has acknowledged this alert already."}
		}
		now := s.Now().UTC()
		p := store.SetAlertStatusParams{ID: a.ID, Status: status, At: at(now), By: uuid(v.ID), Note: note, ActionsJson: a.ActionsJson}
		if status != "acknowledged" {
			// What Iglu has not done yet is off: a person has decided.
			var actions []Action
			if err := json.Unmarshal(a.ActionsJson, &actions); err != nil {
				return err
			}
			for i, x := range actions {
				if x.Status == "waiting" || x.Status == "pending" {
					actions[i] = Action{Action: x.Action, Status: "cancelled", At: &now, Note: "Someone closed the alert first."}
				}
			}
			p.ActionsJson, _ = json.Marshal(actions)
		}
		return q.SetAlertStatus(ctx, p)
	})
}

// change does something to an open alert the viewer may see.
func (s *Service) change(ctx context.Context, v Viewer, id string, do func(*store.Queries, store.Alert) error) (Seen, error) {
	if _, err := s.Get(ctx, v, id); err != nil {
		return Seen{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		a, err := q.AlertForChange(ctx, uuid(id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoAlert
		}
		if err != nil {
			return err
		}
		if a.Status != "open" && a.Status != "acknowledged" {
			return errClosed
		}
		return do(q, a)
	})
	if err != nil {
		if p, ok := errors.AsType[*Problem](err); ok {
			return Seen{}, p
		}
		return Seen{}, fmt.Errorf("alerts: change %s: %w", id, err)
	}
	return s.Get(ctx, v, id)
}

// Assignees are the people an alert can be given to, by name: they may
// handle it, it is not about them, and no barrier hides its person from them.
func (s *Service) Assignees(ctx context.Context, v Viewer, id string) ([]Ref, error) {
	a, err := s.Get(ctx, v, id)
	if err != nil {
		return nil, err
	}
	return s.assignees(ctx, a)
}

func (s *Service) assignees(ctx context.Context, a Seen) ([]Ref, error) {
	may, err := s.Handlers(ctx, a.Person.ID, a.Team.ID)
	if err != nil {
		return nil, err
	}
	fit := []string{}
	for _, u := range may {
		if u == a.Person.ID {
			continue
		}
		if a.Person.ID != "" && s.Barred != nil {
			barred, err := s.Barred(ctx, u, a.Person.ID)
			if err != nil {
				return nil, err
			}
			if barred {
				continue
			}
		}
		fit = append(fit, u)
	}
	rows, err := store.New(s.pool).UserNames(ctx, uuids(fit))
	if err != nil {
		return nil, fmt.Errorf("alerts: assignees: %w", err)
	}
	out := make([]Ref, len(rows))
	for i, r := range rows {
		out[i] = Ref{ID: r.ID, Name: r.Name}
	}
	slices.SortFunc(out, func(a, b Ref) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// Assign gives an open alert to someone who may handle it, and tells them;
// to nobody with an empty person.
func (s *Service) Assign(ctx context.Context, v Viewer, id, person string) (Seen, error) {
	a, err := s.Get(ctx, v, id)
	if err != nil {
		return Seen{}, err
	}
	if person != "" {
		fit, err := s.assignees(ctx, a)
		if err != nil {
			return Seen{}, err
		}
		if !slices.ContainsFunc(fit, func(r Ref) bool { return r.ID == person }) {
			return Seen{}, invalid("user", "Choose someone who may handle this alert.")
		}
	}
	got, err := s.change(ctx, v, id, func(q *store.Queries, a store.Alert) error {
		return q.SetAlertAssignee(ctx, store.SetAlertAssigneeParams{ID: a.ID, AssigneeID: uuid(person)})
	})
	if err != nil || person == "" || person == v.ID || person == a.Assignee.ID {
		return got, err
	}
	_, err = s.Notices.Send(ctx, []string{person}, notify.Notice{Kind: notify.AlertRaised, Severity: "warning", Link: "/admin/alerts/" + id, Title: "An alert was given to you: " + a.RuleName,
		Body: strings.TrimSpace(about(a.Person.Name, a.Igloo.Name) + " " + a.Evidence.Summary)})
	return got, err
}

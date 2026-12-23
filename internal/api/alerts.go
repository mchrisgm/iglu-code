package api

import (
	"context"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// alertViewer is what the caller's permission lets them see of the alerts.
func (s *Server) alertViewer(ctx context.Context, session identity.Session, permission roles.Permission) (alerts.Viewer, error) {
	v := alerts.Viewer{ID: session.UserID}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return v, err
	}
	var scopes []roles.Scope
	v.Everywhere, v.CostCentres, scopes = held.Reach(permission)
	if v.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return v, err
	}
	people, err := s.barred(ctx, session)
	if err != nil || len(people) == 0 {
		return v, err
	}
	for id := range people {
		v.Barred = append(v.Barred, id)
	}
	opened, err := s.barriers.Opened(ctx, session.UserID)
	for r := range opened {
		if r.Kind == barriers.Igloo {
			v.Opened = append(v.Opened, r.ID)
		}
	}
	return v, err
}

// ListAlerts lists alerts, newest first (spec §17.4).
func (s *Server) ListAlerts(ctx context.Context, request ListAlertsRequestObject) (ListAlertsResponseObject, error) {
	session, _ := currentSession(ctx)
	v, err := s.alertViewer(ctx, session, "alerts.read")
	if err != nil {
		return nil, err
	}
	p := request.Params
	f := alerts.Filter{Statuses: enums[string](deref(p.Status)), Severities: enums[string](deref(p.Severity)), Rule: deref(p.Rule), Limit: 50}
	for id, into := range map[*openapi_types.UUID]*string{p.User: &f.User, p.Igloo: &f.Igloo, p.Assignee: &f.Assignee, p.Before: &f.Before} {
		if id != nil {
			*into = id.String()
		}
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	list, err := s.alerts.List(ctx, v, f)
	if err != nil {
		return nil, err
	}
	open, err := s.alerts.Open(ctx, v)
	if err != nil {
		return nil, err
	}
	out := ListAlerts200JSONResponse{Alerts: make([]Alert, len(list)), Unresolved: AlertCounts{Low: open.All.Low, Medium: open.All.Medium, High: open.All.High, Critical: open.All.Critical}}
	for i, a := range list {
		out.Alerts[i] = alertRow(a)
	}
	if len(list) == f.Limit {
		out.NextBefore = &out.Alerts[len(list)-1].Id
	}
	return out, nil
}

// GetAlert shows one alert with its evidence.
func (s *Server) GetAlert(ctx context.Context, request GetAlertRequestObject) (GetAlertResponseObject, error) {
	session, _ := currentSession(ctx)
	v, err := s.alertViewer(ctx, session, "alerts.read")
	if err != nil {
		return nil, err
	}
	a, err := s.alerts.Get(ctx, v, request.Alert.String())
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	return GetAlert200JSONResponse(alertDetail(a)), err
}

// ListAlertAssignees lists who an alert can be given to.
func (s *Server) ListAlertAssignees(ctx context.Context, request ListAlertAssigneesRequestObject) (ListAlertAssigneesResponseObject, error) {
	session, _ := currentSession(ctx)
	v, err := s.alertViewer(ctx, session, "alerts.manage")
	if err != nil {
		return nil, err
	}
	people, err := s.alerts.Assignees(ctx, v, request.Alert.String())
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	out := ListAlertAssignees200JSONResponse{People: make([]PersonRef, len(people))}
	for i, p := range people {
		out.People[i] = PersonRef{Id: uuidOf(p.ID), Name: p.Name}
	}
	return out, err
}

// handleAlert changes an alert and audits it.
func (s *Server) handleAlert(ctx context.Context, action string, id openapi_types.UUID, details map[string]any, do func(alerts.Viewer, string) (alerts.Seen, error)) (AlertDetail, *refused, error) {
	session, _ := currentSession(ctx)
	v, err := s.alertViewer(ctx, session, "alerts.manage")
	if err != nil {
		return AlertDetail{}, nil, err
	}
	a, err := do(v, id.String())
	if ref, ok := alertRefusal(err); ok {
		return AlertDetail{}, &ref, nil
	}
	if err != nil {
		return AlertDetail{}, nil, err
	}
	if details == nil {
		details = map[string]any{}
	}
	details["rule"], details["severity"] = a.RuleID, a.Severity
	s.record(ctx, audit.Event{Action: action, TargetType: "alert", TargetID: a.ID, Outcome: audit.Success, Details: details})
	return alertDetail(a), nil, nil
}

// AcknowledgeAlert says that the caller looks at an alert.
func (s *Server) AcknowledgeAlert(ctx context.Context, request AcknowledgeAlertRequestObject) (AcknowledgeAlertResponseObject, error) {
	a, ref, err := s.handleAlert(ctx, "alert.acknowledge", request.Alert, nil, func(v alerts.Viewer, id string) (alerts.Seen, error) {
		return s.alerts.SetStatus(ctx, v, id, "acknowledged", "")
	})
	if ref != nil {
		return ref, nil
	}
	return AcknowledgeAlert200JSONResponse(a), err
}

// AssignAlert gives an alert to someone, or to nobody.
func (s *Server) AssignAlert(ctx context.Context, request AssignAlertRequestObject) (AssignAlertResponseObject, error) {
	to, details := "", map[string]any{"assignee": nil}
	if request.Body.User != nil {
		to = request.Body.User.String()
		details["assignee"] = to
	}
	a, ref, err := s.handleAlert(ctx, "alert.assign", request.Alert, details, func(v alerts.Viewer, id string) (alerts.Seen, error) { return s.alerts.Assign(ctx, v, id, to) })
	if ref != nil {
		return ref, nil
	}
	return AssignAlert200JSONResponse(a), err
}

// ResolveAlert closes an alert with a note.
func (s *Server) ResolveAlert(ctx context.Context, request ResolveAlertRequestObject) (ResolveAlertResponseObject, error) {
	a, ref, err := s.handleAlert(ctx, "alert.resolve", request.Alert, map[string]any{"note": request.Body.Note}, func(v alerts.Viewer, id string) (alerts.Seen, error) {
		return s.alerts.SetStatus(ctx, v, id, "resolved", request.Body.Note)
	})
	if ref != nil {
		return ref, nil
	}
	return ResolveAlert200JSONResponse(a), err
}

// MarkAlertFalsePositive closes an alert that should not have been one.
func (s *Server) MarkAlertFalsePositive(ctx context.Context, request MarkAlertFalsePositiveRequestObject) (MarkAlertFalsePositiveResponseObject, error) {
	note := deref(request.Body.Note)
	a, ref, err := s.handleAlert(ctx, "alert.false_positive", request.Alert, map[string]any{"note": note}, func(v alerts.Viewer, id string) (alerts.Seen, error) {
		return s.alerts.SetStatus(ctx, v, id, "false_positive", note)
	})
	if ref != nil {
		return ref, nil
	}
	return MarkAlertFalsePositive200JSONResponse(a), err
}

func alertRow(a alerts.Seen) Alert {
	out := Alert{Id: uuidOf(a.ID), Severity: AlertSeverity(a.Severity), Status: AlertStatus(a.Status), StatusAt: a.StatusAt, Person: personRef(a.Person), Assignee: personRef(a.Assignee),
		Summary: a.Evidence.Summary, Count: a.Count, FirstAt: a.FirstAt, LastAt: a.LastAt}
	out.Rule.Id, out.Rule.Name = a.RuleID, a.RuleName
	if a.Igloo.ID != "" {
		out.Igloo = &AlertIgloo{Id: uuidOf(a.Igloo.ID), Name: a.Igloo.Name, Status: set(a.Igloo.Status)}
	}
	if a.Team.ID != "" {
		out.Team = &NamedRef{Id: uuidOf(a.Team.ID), Name: a.Team.Name}
	}
	return out
}

func personRef(r alerts.Ref) *PersonRef {
	if r.ID == "" {
		return nil
	}
	return &PersonRef{Id: uuidOf(r.ID), Name: r.Name}
}

func alertDetail(a alerts.Seen) AlertDetail {
	r, e := alertRow(a), a.Evidence
	out := AlertDetail{Id: r.Id, Rule: r.Rule, Severity: r.Severity, Status: r.Status, StatusAt: r.StatusAt, Person: r.Person, Igloo: r.Igloo, Team: r.Team, Summary: r.Summary,
		Count: r.Count, FirstAt: r.FirstAt, LastAt: r.LastAt, Assignee: r.Assignee, StatusBy: personRef(a.StatusBy), Note: a.Note, Actions: []AlertAction{}}
	out.Evidence = AlertEvidence{Signal: e.Signal, Label: e.Signal, Unit: AlertEvidenceUnit(e.Unit), Value: e.Value, Threshold: e.Threshold, Baseline: set(e.Baseline), WindowMinutes: e.WindowMinutes, StepMinutes: e.StepMinutes,
		Series: make([]AlertPoint, len(e.Series)), Lines: make([]AlertLine, len(e.Lines))}
	for _, sig := range alerts.Signals {
		if sig.ID == e.Signal {
			out.Evidence.Label = sig.Label
		}
	}
	for i, p := range e.Series {
		out.Evidence.Series[i] = AlertPoint(p)
	}
	for i, l := range e.Lines {
		out.Evidence.Lines[i] = AlertLine{At: l.At, What: l.What, Count: l.Count, Outcome: l.Outcome}
	}
	for _, x := range a.Actions {
		out.Actions = append(out.Actions, AlertAction{Action: AlertActionAction(x.Action), Status: AlertActionStatus(x.Status), DueAt: x.DueAt, At: x.At, Note: set(x.Note)})
	}
	return out
}

func (r refused) VisitGetAlertResponse(w http.ResponseWriter) error               { return r.write(w) }
func (r refused) VisitListAlertAssigneesResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitAcknowledgeAlertResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitAssignAlertResponse(w http.ResponseWriter) error            { return r.write(w) }
func (r refused) VisitResolveAlertResponse(w http.ResponseWriter) error           { return r.write(w) }
func (r refused) VisitMarkAlertFalsePositiveResponse(w http.ResponseWriter) error { return r.write(w) }

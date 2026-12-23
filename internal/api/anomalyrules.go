package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListAnomalyRules lists the anomaly rules (spec §17.2).
func (s *Server) ListAnomalyRules(ctx context.Context, _ ListAnomalyRulesRequestObject) (ListAnomalyRulesResponseObject, error) {
	all, err := s.alerts.Rules(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.anomalyRuleRows(ctx, all...)
	if err != nil {
		return nil, err
	}
	out := ListAnomalyRules200JSONResponse{Rules: rows, Signals: make([]AnomalySignal, len(alerts.Signals)), Suggestions: []ExemptionSuggestion{}}
	for i, sig := range alerts.Signals {
		out.Signals[i] = AnomalySignal{Id: sig.ID, Label: sig.Label, Unit: AnomalySignalUnit(sig.Unit), Fields: append([]string{}, sig.Fields...),
			Actions: sig.Actions, MaxWindowMinutes: sig.MaxWindow}
	}
	// They count alerts about people the caller's role may not reach.
	session, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil || !held.Authorize("alerts.read", roles.Resource{}).Allowed {
		return out, err
	}
	v, err := s.alertViewer(ctx, session, "alerts.read")
	if err != nil {
		return nil, err
	}
	suggested, err := s.alerts.Suggestions(ctx, v)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		for _, g := range suggested[r.ID] {
			out.Suggestions = append(out.Suggestions, ExemptionSuggestion{Rule: r.ID, Group: NamedRef{Id: uuidOf(g.Group), Name: g.Name}, FalseAlarms: g.FalseAlarms, Alerts: g.Alerts})
		}
	}
	return out, nil
}

// GetAnomalyRule returns one rule.
func (s *Server) GetAnomalyRule(ctx context.Context, request GetAnomalyRuleRequestObject) (GetAnomalyRuleResponseObject, error) {
	r, err := s.alerts.Rule(ctx, request.Rule)
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.anomalyRuleRows(ctx, r)
	if err != nil {
		return nil, err
	}
	return GetAnomalyRule200JSONResponse(rows[0]), nil
}

// CreateAnomalyRule adds a rule.
func (s *Server) CreateAnomalyRule(ctx context.Context, request CreateAnomalyRuleRequestObject) (CreateAnomalyRuleResponseObject, error) {
	b := request.Body
	d := ruleDraft(AnomalyRuleDraft{Name: b.Name, Description: b.Description, Condition: b.Condition, WindowMinutes: b.WindowMinutes, Threshold: b.Threshold, Severity: b.Severity,
		ScopeGroups: b.ScopeGroups, ExemptGroups: b.ExemptGroups, Actions: enums[AnomalyRuleDraftActions](b.Actions), CooldownMinutes: b.CooldownMinutes, Enabled: b.Enabled})
	d.Signal = b.Signal
	r, err := s.alerts.CreateRule(ctx, b.Id, d)
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, anomalyRuleEvent("anomaly_rule.create", r))
	rows, err := s.anomalyRuleRows(ctx, r)
	if err != nil {
		return nil, err
	}
	return CreateAnomalyRule201JSONResponse(rows[0]), nil
}

// ChangeAnomalyRule replaces a rule.
func (s *Server) ChangeAnomalyRule(ctx context.Context, request ChangeAnomalyRuleRequestObject) (ChangeAnomalyRuleResponseObject, error) {
	b := request.Body
	r, err := s.alerts.ChangeRule(ctx, request.Rule, b.Version, ruleDraft(AnomalyRuleDraft{Name: b.Name, Description: b.Description, Condition: b.Condition,
		WindowMinutes: b.WindowMinutes, Threshold: b.Threshold, Severity: b.Severity, ScopeGroups: b.ScopeGroups, ExemptGroups: b.ExemptGroups,
		Actions: enums[AnomalyRuleDraftActions](b.Actions), CooldownMinutes: b.CooldownMinutes, Enabled: b.Enabled}))
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, anomalyRuleEvent("anomaly_rule.change", r))
	rows, err := s.anomalyRuleRows(ctx, r)
	if err != nil {
		return nil, err
	}
	return ChangeAnomalyRule200JSONResponse(rows[0]), nil
}

// DeleteAnomalyRule removes a rule that did not come with Iglu.
func (s *Server) DeleteAnomalyRule(ctx context.Context, request DeleteAnomalyRuleRequestObject) (DeleteAnomalyRuleResponseObject, error) {
	err := s.alerts.DeleteRule(ctx, request.Rule)
	if ref, ok := alertRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "anomaly_rule.delete", TargetType: "anomaly_rule", TargetID: request.Rule, Outcome: audit.Success})
	return DeleteAnomalyRule204Response{}, nil
}

// ExportAnomalyRule exports a rule as YAML.
func (s *Server) ExportAnomalyRule(ctx context.Context, r ExportAnomalyRuleRequestObject) (ExportAnomalyRuleResponseObject, error) {
	return s.exportObject(ctx, "anomaly_rules", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportAnomalyRuleResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

func enums[To, From ~string](list []From) []To {
	out := make([]To, len(list))
	for i, v := range list {
		out[i] = To(v)
	}
	return out
}

func ruleDraft(b AnomalyRuleDraft) alerts.Draft {
	d := alerts.Draft{Name: b.Name, Description: deref(b.Description), WindowMinutes: b.WindowMinutes, Threshold: b.Threshold, Severity: string(b.Severity),
		Actions: enums[string](b.Actions), CooldownMinutes: b.CooldownMinutes, Enabled: b.Enabled}
	ids := func(list *[]openapi_types.UUID) (out []string) {
		for _, id := range deref(list) {
			out = append(out, id.String())
		}
		return out
	}
	d.Scope, d.Exempt = ids(b.ScopeGroups), ids(b.ExemptGroups)
	if c := b.Condition; c != nil {
		d.Condition = alerts.Condition{NoInteractive: deref(c.NoInteractive), NoJob: deref(c.NoJob), Hosts: deref(c.Hosts), BaselineFactor: deref(c.BaselineFactor),
			Classifications: enums[string](deref(c.Classifications)), ErrorPercent: deref(c.ErrorPercent), StopAfterMinutes: deref(c.StopAfterMinutes),
			NewPlace: deref(c.NewPlace), Patterns: deref(c.Patterns), Keywords: deref(c.Keywords), FromHour: c.FromHour, ToHour: c.ToHour}
	}
	return d
}

// anomalyRuleRows shows rules with their groups by name.
func (s *Server) anomalyRuleRows(ctx context.Context, all ...alerts.Rule) ([]AnomalyRule, error) {
	names, err := s.alerts.GroupNames(ctx, all...)
	if err != nil {
		return nil, err
	}
	groups := func(ids []string) []NamedRef {
		out := make([]NamedRef, len(ids))
		for i, id := range ids {
			out[i] = NamedRef{Id: uuidOf(id), Name: names[id]}
		}
		slices.SortFunc(out, func(a, b NamedRef) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
		return out
	}
	out := make([]AnomalyRule, len(all))
	for i, r := range all {
		out[i] = AnomalyRule{Id: r.ID, Name: r.Name, Description: r.Description, Signal: r.Signal, Condition: conditionRow(r.Condition), WindowMinutes: r.WindowMinutes,
			Threshold: r.Threshold, Severity: AlertSeverity(r.Severity), ScopeGroups: groups(r.Scope), ExemptGroups: groups(r.Exempt),
			Actions: enums[AnomalyRuleActions](r.Actions), CooldownMinutes: r.CooldownMinutes, Enabled: r.Enabled, Builtin: r.Builtin, Version: r.Version, UpdatedAt: r.UpdatedAt}
	}
	return out, nil
}

// conditionRow shows only the fields that are set.
func conditionRow(c alerts.Condition) AnomalyCondition {
	out := AnomalyCondition{FromHour: c.FromHour, ToHour: c.ToHour, NoInteractive: set(c.NoInteractive), NoJob: set(c.NoJob), NewPlace: set(c.NewPlace),
		StopAfterMinutes: set(c.StopAfterMinutes), BaselineFactor: set(c.BaselineFactor), ErrorPercent: set(c.ErrorPercent)}
	list := func(l []string) *[]string {
		if len(l) == 0 {
			return nil
		}
		return &l
	}
	out.Hosts, out.Patterns, out.Keywords = list(c.Hosts), list(c.Patterns), list(c.Keywords)
	if len(c.Classifications) > 0 {
		all := enums[AnomalyConditionClassifications](c.Classifications)
		out.Classifications = &all
	}
	return out
}

// set is v, or nil for its zero value.
func set[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

func anomalyRuleEvent(action string, r alerts.Rule) audit.Event {
	return audit.Event{Action: action, TargetType: "anomaly_rule", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"name": r.Name, "version": r.Version, "signal": r.Signal, "condition": r.Condition, "window_minutes": r.WindowMinutes, "threshold": r.Threshold,
			"severity": r.Severity, "scope_groups": r.Scope, "exempt_groups": r.Exempt, "actions": r.Actions, "cooldown_minutes": r.CooldownMinutes, "enabled": r.Enabled}}
}

var alertRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "id_taken": http.StatusConflict, "name_taken": http.StatusConflict,
	"builtin": http.StatusConflict, "acknowledged": http.StatusConflict, "closed": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
}

func alertRefusal(err error) (refused, bool) {
	p, ok := errors.AsType[*alerts.Problem](err)
	if !ok {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: alertRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetAnomalyRuleResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateAnomalyRuleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeAnomalyRuleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteAnomalyRuleResponse(w http.ResponseWriter) error { return r.write(w) }

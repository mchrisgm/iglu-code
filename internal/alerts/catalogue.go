package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	maxCooldown = 30 * 24 * 60
	// maxListed is how many hosts, keywords or groups a rule may name.
	maxListed = 500
	// A group is suggested for an exemption after this many false alarms in
	// this many days.
	suggestAfter = 2
	suggestDays  = 90
	suggestMost  = 3
)

// Problem is a refusal the caller can act on.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "alerts: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNoRule = &Problem{Code: "not_found", Message: "There is no anomaly rule with that id."}
	slug      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
)

// Rules returns every rule by name.
func (s *Service) Rules(ctx context.Context) ([]Rule, error) {
	rows, err := store.New(s.db).AnomalyRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerts: rules: %w", err)
	}
	out := make([]Rule, len(rows))
	for i, row := range rows {
		if out[i], err = ruleOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Rule returns one rule.
func (s *Service) Rule(ctx context.Context, id string) (Rule, error) {
	row, err := store.New(s.db).AnomalyRule(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rule{}, errNoRule
	}
	if err != nil {
		return Rule{}, fmt.Errorf("alerts: rule: %w", err)
	}
	return ruleOf(row)
}

// CreateRule stores a new rule under id.
func (s *Service) CreateRule(ctx context.Context, id string, d Draft) (Rule, error) {
	if !slug.MatchString(id) {
		return Rule{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as long-jobs.")
	}
	if id == "new" { // the admin page's own address
		return Rule{}, invalid("id", "The id new is taken by the admin pages. Choose another.")
	}
	q := store.New(s.db)
	d, err := checkDraft(ctx, q, d)
	if err != nil {
		return Rule{}, err
	}
	condition, _ := json.Marshal(d.Condition) // our own type
	if err := q.InsertAnomalyRule(ctx, store.InsertAnomalyRuleParams{ID: id, Name: d.Name, Description: d.Description, Signal: d.Signal, ConditionJson: condition,
		WindowMinutes: int32(d.WindowMinutes), Threshold: d.Threshold, Severity: d.Severity, ScopeGroupIds: uuids(d.Scope), ExemptGroupIds: uuids(d.Exempt), //nolint:gosec // G115: checked to be at most a week
		Actions: d.Actions, CooldownMinutes: int32(d.CooldownMinutes), Enabled: d.Enabled}); err != nil { //nolint:gosec // G115: checked to be at most a month
		return Rule{}, ruleWriteError(err, id, d.Name)
	}
	return s.Rule(ctx, id)
}

// ChangeRule replaces a rule with d, at the version the caller read. What a
// rule measures never changes: its alerts would no longer be about the same.
func (s *Service) ChangeRule(ctx context.Context, id string, version int, d Draft) (Rule, error) {
	was, err := s.Rule(ctx, id)
	if err != nil {
		return Rule{}, err
	}
	d.Signal = was.Signal
	q := store.New(s.db)
	if d, err = checkDraft(ctx, q, d); err != nil {
		return Rule{}, err
	}
	condition, _ := json.Marshal(d.Condition) // our own type
	n, err := q.UpdateAnomalyRule(ctx, store.UpdateAnomalyRuleParams{ID: id, Name: d.Name, Description: d.Description, ConditionJson: condition,
		WindowMinutes: int32(d.WindowMinutes), Threshold: d.Threshold, Severity: d.Severity, ScopeGroupIds: uuids(d.Scope), ExemptGroupIds: uuids(d.Exempt), //nolint:gosec // G115: checked to be at most a week
		Actions: d.Actions, CooldownMinutes: int32(d.CooldownMinutes), Enabled: d.Enabled, Version: int32(version)}) //nolint:gosec // G115: checked, and a version the caller read back
	if err != nil {
		return Rule{}, ruleWriteError(err, id, d.Name)
	}
	if n == 0 {
		return Rule{}, &Problem{Code: "conflict", Message: "Someone else changed this rule. Reload it and make your change again."}
	}
	return s.Rule(ctx, id)
}

// DeleteRule removes a rule that did not come with Iglu. Its alerts stay.
func (s *Service) DeleteRule(ctx context.Context, id string) error {
	r, err := s.Rule(ctx, id)
	if err != nil {
		return err
	}
	if r.Builtin {
		return &Problem{Code: "builtin", Message: "This rule came with Iglu. Turn it off instead."}
	}
	if _, err := store.New(s.db).DeleteAnomalyRule(ctx, id); err != nil {
		return fmt.Errorf("alerts: delete rule: %w", err)
	}
	return nil
}

func ruleWriteError(err error, id, name string) error {
	if pg, ok := errors.AsType[*pgconn.PgError](err); ok && pg.Code == "23505" {
		if pg.ConstraintName == "anomaly_rules_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a rule with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a rule named %q.", name), Field: "name"}
	}
	return fmt.Errorf("alerts: write rule: %w", err)
}

// checkDraft returns d tidied, or what is wrong with it.
func checkDraft(ctx context.Context, q *store.Queries, d Draft) (Draft, error) {
	d.Name, d.Description = strings.TrimSpace(d.Name), strings.TrimSpace(d.Description)
	sig, known := signalByID(d.Signal)
	most := sig.MaxWindow
	if most == 0 { // its window is not used
		most = week
	}
	switch {
	case d.Name == "" || len(d.Name) > 100:
		return d, invalid("name", "Give the rule a name of up to 100 characters.")
	case len(d.Description) > 500:
		return d, invalid("description", "Keep the description to 500 characters.")
	case !known:
		return d, invalid("signal", "Choose what the rule measures from the list.")
	case d.WindowMinutes < 1 || d.WindowMinutes > most:
		return d, invalid("window_minutes", "The time looked at must be from 1 minute to "+span(most)+".")
	case math.IsNaN(d.Threshold) || d.Threshold < 0 || d.Threshold > 1e9:
		return d, invalid("threshold", "The limit must be a number of 0 or more.")
	case sig.Unit == "percent" && d.Threshold >= 100:
		return d, invalid("threshold", "The limit must be under 100%, or the rule can never fire.")
	case d.Signal == "gpu_idle" && d.Threshold == 0:
		return d, invalid("threshold", "The limit must be over 0%, or the rule can never fire.")
	case !slices.Contains(Severities, d.Severity):
		return d, invalid("severity", "The severity must be low, medium, high or critical.")
	case d.CooldownMinutes < 1 || d.CooldownMinutes > maxCooldown:
		return d, invalid("cooldown_minutes", "The cooldown must be from 1 minute to "+span(maxCooldown)+".")
	}
	for _, a := range d.Actions {
		if !slices.Contains(sig.Actions, a) {
			return d, invalid("actions", fmt.Sprintf("A rule about this cannot do %q.", a))
		}
	}
	// In the one order, with the alert that every rule raises.
	asked := d.Actions
	d.Actions = slices.DeleteFunc(slices.Clone(sig.Actions), func(a string) bool { return a != ActAlert && !slices.Contains(asked, a) })
	if err := checkCondition(sig, &d); err != nil {
		return d, err
	}
	if missing, err := absent(d.Condition.Patterns, func(ids []string) ([]string, error) { return q.ExistingPatterns(ctx, ids) }); err != nil {
		return d, fmt.Errorf("alerts: patterns: %w", err)
	} else if missing != "" {
		return d, invalid(fieldPatterns, fmt.Sprintf("There is no DLP pattern with the id %q.", missing))
	}
	for field, groups := range map[string]*[]string{"scope_groups": &d.Scope, "exempt_groups": &d.Exempt} {
		*groups = unique(*groups)
		if len(*groups) > maxListed {
			return d, invalid(field, fmt.Sprintf("Name at most %d groups.", maxListed))
		}
		if len(uuids(*groups)) < len(*groups) {
			return d, invalid(field, "One of the groups is not a group id.")
		}
		missing, err := absent(*groups, func(ids []string) ([]string, error) { return q.ExistingGroups(ctx, uuids(ids)) })
		if err != nil {
			return d, fmt.Errorf("alerts: groups: %w", err)
		}
		if missing != "" {
			return d, invalid(field, "One of the groups no longer exists. Choose again.")
		}
	}
	return d, nil
}

// checkCondition holds a condition to what its signal can take.
func checkCondition(sig Signal, d *Draft) error {
	c := &d.Condition
	c.Keywords, c.Patterns, c.Classifications = unique(c.Keywords), unique(c.Patterns), unique(c.Classifications)
	for i, h := range c.Hosts {
		c.Hosts[i] = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(h)), "*")
	}
	c.Hosts = unique(c.Hosts)
	takes := func(field string) bool { return slices.Contains(sig.Fields, field) }
	for field, set := range map[string]bool{
		fieldInteractive: c.NoInteractive, fieldJob: c.NoJob, fieldHosts: len(c.Hosts) > 0, fieldFactor: c.BaselineFactor != 0,
		fieldClassifications: len(c.Classifications) > 0, fieldErrors: c.ErrorPercent != 0, fieldStopAfter: c.StopAfterMinutes != 0,
		fieldNewPlace: c.NewPlace, fieldPatterns: len(c.Patterns) > 0, fieldKeywords: len(c.Keywords) > 0, fieldHours: c.FromHour != nil || c.ToHour != nil,
	} {
		if set && !takes(field) {
			return invalid(field, "A rule about this has no such condition.")
		}
	}
	badHost := func(h string) bool { return !registry.ValidDomain(strings.TrimPrefix(h, ".")) }
	badHour := func(h *int) bool { return h == nil || *h < 0 || *h > 23 }
	switch {
	case takes(fieldHosts) && (len(c.Hosts) == 0 || len(c.Hosts) > maxListed || slices.ContainsFunc(c.Hosts, badHost)):
		return invalid(fieldHosts, fmt.Sprintf("Name 1 to %d hosts, such as pool.example, or .pool.example with every host below it.", maxListed))
	case takes(fieldKeywords) && (len(c.Keywords) == 0 || len(c.Keywords) > maxListed || slices.ContainsFunc(c.Keywords, func(k string) bool { return len(k) > 200 })):
		return invalid(fieldKeywords, fmt.Sprintf("Name 1 to %d keywords of up to 200 characters.", maxListed))
	case takes(fieldClassifications) && (len(c.Classifications) == 0 || slices.ContainsFunc(c.Classifications, func(x string) bool { return !slices.Contains(datasources.Classifications, x) })):
		return invalid(fieldClassifications, "Choose at least one of "+strings.Join(datasources.Classifications, ", ")+".")
	case math.IsNaN(c.BaselineFactor) || c.BaselineFactor != 0 && (c.BaselineFactor < 1 || c.BaselineFactor > 1000):
		return invalid(fieldFactor, "How many times the usual must be from 1 to 1,000, or 0 to leave it out.")
	case math.IsNaN(c.ErrorPercent) || c.ErrorPercent < 0 || c.ErrorPercent >= 100:
		return invalid(fieldErrors, "The share of errors must be under 100%, or 0 to leave it out.")
	case c.StopAfterMinutes < 0 || c.StopAfterMinutes > week:
		return invalid(fieldStopAfter, "The wait before the stop must be at most "+span(week)+".")
	case c.StopAfterMinutes > 0 && !slices.Contains(d.Actions, ActStop):
		return invalid(fieldStopAfter, "The rule does not stop igloos, so it cannot wait before one.")
	case len(c.Patterns) > maxListed:
		return invalid(fieldPatterns, fmt.Sprintf("Name at most %d patterns.", maxListed))
	case takes(fieldHours) && (badHour(c.FromHour) || badHour(c.ToHour) || *c.FromHour == *c.ToHour):
		return invalid(fieldHours, "Give two different hours from 0 to 23.")
	}
	return nil
}

// unique is list without blanks and repeats, trimmed, in its order.
func unique(list []string) []string {
	out := []string{}
	for _, v := range list {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// absent is the first of ids that find does not know.
func absent(ids []string, find func([]string) ([]string, error)) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	have, err := find(ids)
	if err != nil {
		return "", err
	}
	if i := slices.IndexFunc(ids, func(id string) bool { return !slices.Contains(have, id) }); i >= 0 {
		return ids[i], nil
	}
	return "", nil
}

// Suggestion is a group a rule keeps raising false alarms about (spec §17.4).
type Suggestion struct {
	Group, Name         string
	FalseAlarms, Alerts int
}

// Suggestions lists, by rule, the groups to think of exempting: their own
// members' alerts were marked as false positives, and no exemption covers
// them yet.
func (s *Service) Suggestions(ctx context.Context, v Viewer) (map[string][]Suggestion, error) {
	q := store.New(s.db)
	rows, err := q.FalseAlarmsByGroup(ctx, store.FalseAlarmsByGroupParams{Since: at(s.Now().UTC().AddDate(0, 0, -suggestDays)), Least: suggestAfter,
		Viewer: uuid(v.ID), Everywhere: v.Everywhere, CostCentres: append([]string{}, v.CostCentres...), Groups: uuids(v.Groups), Barred: uuids(v.Barred), Opened: uuids(v.Opened)})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	rules, err := s.Rules(ctx)
	if err != nil {
		return nil, err
	}
	covered := map[string][]string{}
	for _, r := range rules {
		if len(r.Exempt) > 0 {
			if covered[r.ID], err = q.GroupsBelow(ctx, uuids(r.Exempt)); err != nil {
				return nil, fmt.Errorf("alerts: exemptions: %w", err)
			}
		}
	}
	out := map[string][]Suggestion{}
	for _, row := range rows {
		id := row.GroupID.String()
		if len(out[row.RuleID]) < suggestMost && !slices.Contains(covered[row.RuleID], id) {
			out[row.RuleID] = append(out[row.RuleID], Suggestion{Group: id, Name: row.Name, FalseAlarms: int(row.FalseAlarms), Alerts: int(row.Alerts)})
		}
	}
	return out, nil
}

// GroupNames names the groups rules are about, by id.
func (s *Service) GroupNames(ctx context.Context, rules ...Rule) (map[string]string, error) {
	var ids []string
	for _, r := range rules {
		ids = append(append(ids, r.Scope...), r.Exempt...)
	}
	names := map[string]string{}
	if len(ids) == 0 {
		return names, nil
	}
	rows, err := store.New(s.db).GroupNames(ctx, uuids(ids))
	if err != nil {
		return nil, fmt.Errorf("alerts: groups: %w", err)
	}
	for _, r := range rows {
		names[r.ID] = r.Name
	}
	return names, nil
}

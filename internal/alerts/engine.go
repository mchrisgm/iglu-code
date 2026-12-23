package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// passKey names the advisory lock that lets one Iglu instance check at a
// time: "igluanom" in ASCII.
const passKey int64 = 0x69676c75616e6f6d

// How far back what is normal looks (spec §17.2), and how long the signals
// only this package records are kept.
const (
	baselineDays     = 14
	siteBaselineDays = 7
	keepSignIns      = 90 * 24 * time.Hour
	keepHours        = 30 * 24 * time.Hour
)

// Notifier tells people inside Iglu.
type Notifier interface {
	Send(ctx context.Context, users []string, n notify.Notice) (int, error)
	SendOnce(ctx context.Context, key string, users []string, n notify.Notice) (bool, error)
}

// Settings reads the settings registry.
type Settings interface {
	Decode(key string, into any) error
}

// Point is one step of a series.
type Point struct {
	At    time.Time `json:"at"`
	Value float64   `json:"value"`
}

// Line is something recorded behind an alert, such as a host and how often.
type Line struct {
	At      time.Time `json:"at"`
	What    string    `json:"what"`
	Count   int64     `json:"count,omitempty"`
	Outcome string    `json:"outcome,omitempty"`
}

// Evidence is why an alert was raised, as of the last time it fired.
type Evidence struct {
	Signal string `json:"signal"`
	Unit   string `json:"unit"`
	// Summary says what happened, naming no person.
	Summary       string  `json:"summary"`
	Value         float64 `json:"value"`
	Threshold     float64 `json:"threshold"`
	Baseline      float64 `json:"baseline,omitempty"`
	WindowMinutes int     `json:"window_minutes"`
	StepMinutes   int     `json:"step_minutes,omitempty"`
	Series        []Point `json:"series,omitempty"`
	Lines         []Line  `json:"lines,omitempty"`
}

// Subject is what an alert is about, besides its person and igloo.
type Subject struct {
	// IglooName is kept for when the igloo is gone.
	IglooName string `json:"igloo_name,omitempty"`
	Group     string `json:"group_id,omitempty"`
	Thing     string `json:"thing,omitempty"`
}

// Action is one thing a rule does about an alert, and how far it got.
type Action struct {
	Action string `json:"action"`
	// Status is waiting (until DueAt, while the rule keeps firing), pending,
	// done, failed or cancelled.
	Status string     `json:"status"`
	DueAt  *time.Time `json:"due_at,omitempty"`
	At     *time.Time `json:"at,omitempty"`
	Note   string     `json:"note,omitempty"`
}

// Service runs the rules and keeps their alerts.
type Service struct {
	pool *pgxpool.Pool
	// db is the pool, or a change approval's transaction.
	db       *store.DB
	settings Settings
	// Now is time.Now, or a test's clock.
	Now   func() time.Time
	Audit *audit.Log

	// What a rule may do. Each says why in its own records.
	Stop       func(ctx context.Context, igloo, why string) error
	Quarantine func(ctx context.Context, igloo, why string) error
	FreezeUser func(ctx context.Context, user, why string) error
	// Pools lists the pooled quotas that stayed over a share of their limit
	// for the whole window before now.
	Pools func(ctx context.Context, now time.Time, window time.Duration, share float64) ([]quotas.HotPool, error)

	Notices Notifier
	// Holders lists who holds one of the named roles over a person, or over
	// everyone with none named; Compliance, who looks after information
	// barriers over them.
	Holders    func(ctx context.Context, names []string, person string) ([]string, error)
	Compliance func(ctx context.Context, person string) ([]string, error)
	// Handlers lists who may handle an alert about a person, or a team.
	Handlers func(ctx context.Context, person, group string) ([]string, error)
	// Barred says whether an information barrier keeps viewer from person.
	Barred func(ctx context.Context, viewer, person string) (bool, error)

	// WebhookSecret signs what the alert webhook gets, Client sends it, and
	// BaseURL begins the link to the alert.
	WebhookSecret, BaseURL string
	Client                 *http.Client

	// Country looks up an address's country, with a GeoIP file.
	Country func(netip.Addr) string

	// baselined is the day this process last worked out what is normal.
	baselined string
}

// New returns the service; the rest is set before the first Pass.
func New(pool *pgxpool.Pool, settings Settings) *Service {
	return &Service{pool: pool, db: store.Route(pool), settings: settings, Now: time.Now,
		// A redirect is not followed: it could go anywhere the server can.
		Client: &http.Client{Timeout: webhookWait, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Pass runs every rule that is on and tells of the alerts they raise (spec
// §17.3, §17.4). One instance at a time checks; any may tell. What can take
// minutes has workers of its own: Act, and Send for the webhook.
func (s *Service) Pass(ctx context.Context) error {
	return errors.Join(s.check(ctx), s.tell(ctx))
}

func (s *Service) check(ctx context.Context) error {
	now := s.Now().UTC()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", passKey).Scan(&mine); err != nil || !mine {
			return err
		}
		q := store.New(tx)
		rows, err := q.AnomalyRules(ctx)
		if err != nil {
			return fmt.Errorf("alerts: rules: %w", err)
		}
		waits, err := waiting(ctx, q)
		if err != nil {
			return err
		}
		if err := s.prepare(ctx, q, now); err != nil {
			return err
		}
		for _, row := range rows {
			rule, err := ruleOf(row)
			if err != nil {
				return err
			}
			if !rule.Enabled {
				err = s.settle(ctx, q, waits[rule.ID], nil, now, "The rule was turned off.")
			} else {
				// A rule that cannot be read holds up no other.
				err = pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error { return s.run(ctx, sp, rule, waits[rule.ID], now) })
			}
			delete(waits, rule.ID)
			if err != nil {
				if ctx.Err() != nil {
					return err
				}
				slog.ErrorContext(ctx, "an anomaly rule could not be checked", "event", "alerts.rule_failed", "rule", rule.ID, "error", err.Error())
			}
		}
		for _, w := range waits {
			if err := s.settle(ctx, q, w, nil, now, "The rule was deleted."); err != nil {
				return err
			}
		}
		return nil
	})
}

// prepare works out what is normal once a day.
func (s *Service) prepare(ctx context.Context, q *store.Queries, now time.Time) error {
	today := now.Format(time.DateOnly)
	if s.baselined == today {
		return nil
	}
	if err := q.PruneSignals(ctx, store.PruneSignalsParams{SignInsBefore: at(now.Add(-keepSignIns)), HoursBefore: at(now.Add(-keepHours))}); err != nil {
		return fmt.Errorf("alerts: prune: %w", err)
	}
	if err := q.ComputeBaselines(ctx, store.ComputeBaselinesParams{Now: at(now), MinDays: minDays,
		Since: at(now.AddDate(0, 0, -baselineDays)), SitesSince: at(now.AddDate(0, 0, -siteBaselineDays))}); err != nil {
		return fmt.Errorf("alerts: baselines: %w", err)
	}
	s.baselined = today
	return nil
}

// run checks one rule and raises what it finds.
func (s *Service) run(ctx context.Context, tx pgx.Tx, rule Rule, waits []store.AlertsWaitingToActRow, now time.Time) error {
	sig, ok := signalByID(rule.Signal)
	if !ok {
		return fmt.Errorf("alerts: rule %s measures %q, which Iglu does not know", rule.ID, rule.Signal)
	}
	q := store.New(tx)
	found, err := sig.read(ctx, &reading{s: s, q: q, rule: rule, now: now})
	if err != nil {
		return err
	}
	if found, err = inScope(ctx, q, rule, found); err != nil {
		return err
	}
	for _, f := range found {
		if err := s.raise(ctx, tx, rule, sig, f, now); err != nil {
			return err
		}
	}
	return s.settle(ctx, q, waits, found, now, "It no longer applies.")
}

// inScope keeps the findings the rule is for: in one of its groups, if it
// names any, and in none that is exempt. Groups count with those below them.
// What is about no person or group is in scope of a rule for everyone only.
func inScope(ctx context.Context, q *store.Queries, rule Rule, found []finding) ([]finding, error) {
	if len(found) == 0 || len(rule.Scope)+len(rule.Exempt) == 0 {
		return found, nil
	}
	in := func(groups []string) (func(finding) bool, error) {
		if len(groups) == 0 {
			return func(finding) bool { return false }, nil
		}
		below, err := q.GroupsBelow(ctx, uuids(groups))
		if err != nil {
			return nil, err
		}
		people := make([]string, 0, len(found))
		for _, f := range found {
			people = append(people, f.user)
		}
		ids, err := q.PeopleInGroups(ctx, store.PeopleInGroupsParams{People: uuids(people), Groups: uuids(below)})
		if err != nil {
			return nil, err
		}
		members := texts(ids)
		return func(f finding) bool { return slices.Contains(members, f.user) || slices.Contains(below, f.group) }, nil
	}
	scoped, err := in(rule.Scope)
	if err != nil {
		return nil, fmt.Errorf("alerts: scope: %w", err)
	}
	exempt, err := in(rule.Exempt)
	if err != nil {
		return nil, fmt.Errorf("alerts: exemptions: %w", err)
	}
	return slices.DeleteFunc(found, func(f finding) bool { return exempt(f) || len(rule.Scope) > 0 && !scoped(f) }), nil
}

// raise records a finding: as a new alert, or as one more of an alert about
// the same thing that is within its cooldown.
func (s *Service) raise(ctx context.Context, tx pgx.Tx, rule Rule, sig Signal, f finding, now time.Time) error {
	q := store.New(tx)
	was, err := q.LatestAlert(ctx, store.LatestAlertParams{RuleID: rule.ID, SubjectKey: f.key})
	known := err == nil
	switch {
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("alerts: latest: %w", err)
	case known && !f.last.After(was.EvidenceAt.Time):
		return nil // counted before
	}
	evidence, err := s.evidence(ctx, q, rule, sig, f, now)
	if err != nil {
		return err
	}
	if known {
		quiet := was.LastAt.Time // open: since it last fired; closed: since then
		if was.Status == "resolved" || was.Status == "false_positive" {
			quiet = was.StatusAt.Time
		}
		if now.Before(quiet.Add(rule.cooldown())) {
			return s.again(ctx, q, rule, was, evidence, f, now)
		}
	}
	subject := Subject{Group: f.group, Thing: f.thing}
	if f.igloo != "" {
		if subject.IglooName, err = q.IglooNameByID(ctx, uuid(f.igloo)); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("alerts: igloo: %w", err)
		}
	}
	about, _ := json.Marshal(subject)
	actions, _ := json.Marshal(plan(rule, f, now))
	p := store.InsertAlertParams{RuleID: rule.ID, RuleName: rule.Name, Severity: rule.Severity, UserID: uuid(f.user), IglooID: uuid(f.igloo), SubjectKey: f.key,
		SubjectJson: about, EvidenceJson: evidence, EvidenceAt: at(f.last), At: at(now), ActionsJson: actions}
	url, err := s.webhook(rule.Severity)
	if err != nil {
		return err
	}
	if url != "" {
		p.WebhookDueAt = at(now)
	}
	a, err := q.InsertAlert(ctx, p)
	if err != nil {
		return fmt.Errorf("alerts: raise: %w", err)
	}
	details := map[string]any{"rule": rule.ID, "severity": rule.Severity, "value": f.value, "threshold": rule.Threshold}
	for k, v := range map[string]string{"user_id": f.user, "igloo_id": f.igloo, "group_id": f.group} {
		if v != "" {
			details[k] = v
		}
	}
	return s.Audit.Record(ctx, tx, audit.Event{Action: "alert.raise", TargetType: "alert", TargetID: a.ID.String(), Outcome: audit.Success, Details: details})
}

// again counts a finding on an alert that is still in its cooldown.
func (s *Service) again(ctx context.Context, q *store.Queries, rule Rule, was store.Alert, evidence []byte, f finding, now time.Time) error {
	actions := was.ActionsJson
	if was.Status == "open" || was.Status == "acknowledged" {
		var before []Action
		if err := json.Unmarshal(actions, &before); err != nil {
			return fmt.Errorf("alerts: actions of %s: %w", was.ID, err)
		}
		actions, _ = json.Marshal(replan(rule, before, f, now))
	}
	if err := q.MergeAlert(ctx, store.MergeAlertParams{ID: was.ID, At: at(now), EvidenceAt: at(f.last), EvidenceJson: evidence, ActionsJson: actions}); err != nil {
		return fmt.Errorf("alerts: count: %w", err)
	}
	return nil
}

// plan is what a new alert has to do. A stop can wait, as long as the rule
// keeps firing (spec §17.2: an idle GPU's igloo is stopped two hours after
// its owner was told).
func plan(rule Rule, f finding, now time.Time) []Action {
	out := []Action{}
	for _, name := range rule.Actions {
		a := Action{Action: name, Status: "pending"}
		switch {
		case name == ActAlert,
			(name == ActStop || name == ActQuarantine) && f.igloo == "",
			name == ActFreezeUser && f.user == "",
			name == ActNotifyOwner && f.user == "" && f.group == "":
			continue
		case name == ActStop && rule.Condition.StopAfterMinutes > 0:
			due := now.Add(time.Duration(rule.Condition.StopAfterMinutes) * time.Minute)
			a.Status, a.DueAt = "waiting", &due
		}
		out = append(out, a)
	}
	return out
}

// replan does again what was done a cooldown ago, since the rule still
// fires, and starts again a wait that ended when it had stopped firing. The
// owner was told when that one would end, so they are told again.
func replan(rule Rule, before []Action, f finding, now time.Time) []Action {
	waits := false
	for _, next := range plan(rule, f, now) {
		i := slices.IndexFunc(before, func(a Action) bool { return a.Action == next.Action })
		if i < 0 { // the rule was given it since
			before = append(before, next)
			continue
		}
		ended := before[i].At != nil && !now.Before(before[i].At.Add(rule.cooldown()))
		if before[i].Status == "cancelled" || ended {
			before[i] = next
			waits = waits || next.Status == "waiting"
		}
	}
	if i := slices.IndexFunc(before, func(a Action) bool { return a.Action == ActNotifyOwner }); waits && i >= 0 {
		before[i] = Action{Action: ActNotifyOwner, Status: "pending"}
	}
	return before
}

func waiting(ctx context.Context, q *store.Queries) (map[string][]store.AlertsWaitingToActRow, error) {
	rows, err := q.AlertsWaitingToAct(ctx)
	if err != nil {
		return nil, fmt.Errorf("alerts: waiting actions: %w", err)
	}
	out := map[string][]store.AlertsWaitingToActRow{}
	for _, r := range rows {
		out[r.RuleID] = append(out[r.RuleID], r)
	}
	return out, nil
}

// settle ends the wait of actions: they are due, or what they waited on is over.
func (s *Service) settle(ctx context.Context, q *store.Queries, waits []store.AlertsWaitingToActRow, found []finding, now time.Time, over string) error {
	for _, w := range waits {
		var actions []Action
		if err := json.Unmarshal(w.ActionsJson, &actions); err != nil {
			return fmt.Errorf("alerts: actions of %s: %w", w.ID, err)
		}
		fires := slices.ContainsFunc(found, func(f finding) bool { return f.key == w.SubjectKey })
		for _, a := range actions {
			next := a
			switch {
			case a.Status != "waiting":
				continue
			case !fires:
				next = Action{Action: a.Action, Status: "cancelled", At: &now, Note: over}
			case a.DueAt == nil || !now.Before(*a.DueAt):
				next.Status = "pending"
			default:
				continue
			}
			if err := move(ctx, q, w.ID, next, a.Status); err != nil {
				return err
			}
		}
	}
	return nil
}

// move changes one action of an alert, unless it is no longer in one of the
// statuses from.
func move(ctx context.Context, q *store.Queries, alert pgtype.UUID, next Action, from ...string) error {
	b, _ := json.Marshal(next)
	if err := q.SetAlertAction(ctx, store.SetAlertActionParams{ID: alert, Action: next.Action, Was: from, Becomes: b}); err != nil {
		return fmt.Errorf("alerts: actions of %s: %w", alert, err)
	}
	return nil
}

// evidence is what the alert shows: the numbers behind it over the window,
// or a day for what is counted by the hour, and what was recorded.
func (s *Service) evidence(ctx context.Context, q *store.Queries, rule Rule, sig Signal, f finding, now time.Time) ([]byte, error) {
	e := Evidence{Signal: sig.ID, Unit: sig.Unit, Summary: f.summary, Value: f.value, Threshold: rule.Threshold, Baseline: f.baseline, Series: f.series, Lines: f.lines}
	if sig.MaxWindow > 0 {
		e.WindowMinutes = rule.WindowMinutes
	}
	if sig.MaxWindow > 0 && f.series == nil {
		from, step := now.Add(-rule.window()), f.step
		if step > 0 {
			from = now.Add(-max(rule.window(), 24*time.Hour)).Truncate(step)
		} else {
			step = time.Duration(math.Ceil(float64(rule.WindowMinutes)/60)) * time.Minute
			from = from.Truncate(time.Minute)
		}
		e.StepMinutes = int(step.Minutes())
		rows, err := q.AlertSeries(ctx, store.AlertSeriesParams{Signal: sig.ID, UserID: uuid(f.user), IglooID: uuid(f.igloo), ThingID: uuid(f.thingID), Since: at(from), StepMinutes: int32(e.StepMinutes)}) //nolint:gosec // G115: at most a week
		if err != nil {
			return nil, fmt.Errorf("alerts: series: %w", err)
		}
		for _, r := range rows {
			e.Series = append(e.Series, Point{At: r.At.Time.UTC(), Value: r.Value})
		}
		names, suffixes := hosts(rule.Condition.Hosts)
		network := ""
		if f.user == "" {
			network = f.thing
		}
		lines, err := q.AlertLines(ctx, store.AlertLinesParams{Signal: sig.ID, UserID: uuid(f.user), IglooID: uuid(f.igloo), Network: network, Since: at(now.Add(-rule.window())), Hosts: names, Suffixes: suffixes})
		if err != nil {
			return nil, fmt.Errorf("alerts: lines: %w", err)
		}
		for _, l := range lines {
			e.Lines = append(e.Lines, Line{At: l.At.Time.UTC(), What: l.What, Count: l.N, Outcome: l.Outcome})
		}
	}
	return json.Marshal(e)
}

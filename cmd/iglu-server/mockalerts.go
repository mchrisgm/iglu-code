package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// mockAlert is an alert the anomaly rules could have raised about a made-up
// igloo of the demo, which is deleted by now.
type mockAlert struct {
	rule, person, igloo, group string
	// ago is when it last fired, for how long before that, and how often.
	ago, lasted time.Duration
	count       int
	status, by  string
	note        string
	assignee    string
	evidence    alerts.Evidence
	// values are the series, the last one step before the alert.
	values  []float64
	actions []alerts.Action
}

// mockAlerts has one of each state, and enough false alarms about Developers
// for Iglu to suggest an exemption (spec §17.4).
var mockAlerts = []mockAlert{
	{rule: "mining-pool-access", person: "hugo", igloo: "vendor-portal", ago: 25 * time.Minute, lasted: 6 * time.Minute, count: 3, status: "open",
		evidence: alerts.Evidence{Signal: "egress_host", Unit: "count", Value: 14, Threshold: 0, WindowMinutes: 10, StepMinutes: 1, Summary: "Asked for a host on the rule's list 14 times in 10 minutes.",
			Lines: []alerts.Line{{What: "pool.supportxmr.com:443", Count: 11, Outcome: "not_allowed"}, {What: "xmr.nanopool.org:14433", Count: 3, Outcome: "not_allowed"}}},
		values: []float64{0, 0, 2, 0, 3, 3, 1, 0, 2, 3}, actions: []alerts.Action{{Action: alerts.ActQuarantine, Status: "done"}}},
	{rule: "crypto-mining", person: "hugo", igloo: "vendor-portal", ago: 20 * time.Minute, lasted: 35 * time.Minute, count: 36, status: "acknowledged", by: "harry", assignee: "harry",
		evidence: alerts.Evidence{Signal: "cpu", Unit: "percent", Value: 98.2, Threshold: 90, WindowMinutes: 30, StepMinutes: 1, Summary: "Used 98.2% of its CPU on average for 30 minutes while nobody used it and no job ran."},
		values:   []float64{97, 98, 99, 98, 98, 97, 99, 99, 98, 98, 97, 98, 99, 98, 98, 99, 98, 97, 98, 98, 99, 99, 98, 98, 98, 97, 99, 98, 98, 99}},
	{rule: "egress-spike", person: "alice", igloo: "risk-dashboard", ago: 3 * time.Hour, count: 1, status: "open",
		evidence: alerts.Evidence{Signal: "egress_bytes", Unit: "gb", Value: 6.4, Threshold: 5, Baseline: 0.4, WindowMinutes: 60, StepMinutes: 1,
			Summary: "Moved 6.4 GB to and from the outside in 1 hour. A busy time for this person is 0.4 GB. Most of it went through this igloo.",
			Lines:   []alerts.Line{{What: "files.pythonhosted.org", Count: 5890, Outcome: "mb"}, {What: "github.com", Count: 660, Outcome: "mb"}}},
		values: []float64{0.1, 0.9, 1.2, 1.1, 1.2, 1.0, 0.9}},
	{rule: "login-anomalies", person: "maya", ago: 9 * time.Hour, count: 1, status: "open",
		evidence: alerts.Evidence{Signal: "sign_ins", Unit: "count", Value: 1, Threshold: 5, WindowMinutes: 15, Summary: "Signed in from PT (203.0.0.0/16), where this person never signed in from before.",
			Lines: []alerts.Line{{What: "203.0.0.0/16 (PT)", Count: 1, Outcome: "microsoft success"}}}},
	{rule: "gpu-idle", person: "kim", igloo: "factor-training", ago: 26 * time.Hour, lasted: 90 * time.Minute, count: 91, status: "resolved", by: "carol", note: "Kim had forgotten it over lunch and stopped it.",
		evidence: alerts.Evidence{Signal: "gpu_idle", Unit: "percent", Value: 1.4, Threshold: 5, WindowMinutes: 60, StepMinutes: 1, Summary: "Used only 1.4% of its GPUs on average for 1 hour."},
		values:   []float64{2, 1, 1, 2, 1, 1, 2, 1, 2, 1, 1, 2},
		actions:  []alerts.Action{{Action: alerts.ActNotifyOwner, Status: "done"}, {Action: alerts.ActStop, Status: "cancelled", Note: "The rule stopped firing."}}},
	{rule: "credential-spike", person: "bob", igloo: "vol-surface", ago: 50 * time.Hour, count: 2, status: "false_positive", by: "harry", note: "The nightly backtest clones every strategy.",
		evidence: alerts.Evidence{Signal: "git_credentials", Unit: "count", Value: 44, Threshold: 30, WindowMinutes: 10, StepMinutes: 1, Summary: "Asked for Git credentials 44 times in 10 minutes."},
		values:   []float64{1, 5, 9, 11, 8, 6, 3, 1}},
	{rule: "credential-spike", person: "kim", igloo: "factor-notebooks", ago: 98 * time.Hour, count: 1, status: "false_positive", by: "harry",
		evidence: alerts.Evidence{Signal: "git_credentials", Unit: "count", Value: 38, Threshold: 30, WindowMinutes: 10, StepMinutes: 1, Summary: "Asked for Git credentials 38 times in 10 minutes."},
		values:   []float64{2, 4, 9, 10, 7, 4, 2}},
	{rule: "team-quota-pressure", group: "Developers", ago: 6 * 24 * time.Hour, count: 1, status: "false_positive", by: "carol", note: "The team fills its quota before each release.",
		evidence: alerts.Evidence{Signal: "quota_pressure", Unit: "percent", Value: 94, Threshold: 90, WindowMinutes: 60, StepMinutes: 5, Summary: "Developers used 94% or more of its running cores for 1 hour."},
		values:   []float64{94, 94, 95, 95, 97, 97, 97, 96, 95, 95, 94, 94}, actions: []alerts.Action{{Action: alerts.ActNotifyOwner, Status: "done"}}},
	{rule: "team-quota-pressure", group: "Developers", ago: 27 * 24 * time.Hour, count: 2, status: "false_positive", by: "carol",
		evidence: alerts.Evidence{Signal: "quota_pressure", Unit: "percent", Value: 91, Threshold: 90, WindowMinutes: 60, StepMinutes: 5, Summary: "Developers used 91% or more of its running cores for 1 hour."},
		values:   []float64{91, 91, 92, 93, 93, 92, 92, 91, 91, 92, 91, 91}, actions: []alerts.Action{{Action: alerts.ActNotifyOwner, Status: "done"}}},
}

// seedMockAlerts writes the demo's alerts once. Nobody is told of them again:
// they are history.
func seedMockAlerts(ctx context.Context, pool *pgxpool.Pool, groupIDs map[string]string) error {
	first, err := store.New(pool).MarkImported(ctx, "mock_alerts")
	if err != nil || first == 0 {
		return err
	}
	now := time.Now().UTC().Truncate(time.Minute)
	person := func(code string) (*string, error) {
		if code == "" {
			return nil, nil
		}
		id, err := mockPerson(ctx, pool, code)
		return &id, err
	}
	for i, m := range mockAlerts {
		if m.group != "" && groupIDs[m.group] == "" {
			continue // the admin has reshaped the seed organisation
		}
		var who [3]*string
		for j, code := range []string{m.person, m.by, m.assignee} {
			if who[j], err = person(code); err != nil {
				return err
			}
		}
		last := now.Add(-m.ago)
		e := m.evidence
		for j, v := range m.values {
			e.Series = append(e.Series, alerts.Point{At: last.Add(time.Duration(j+1-len(m.values)) * time.Duration(e.StepMinutes) * time.Minute), Value: v})
		}
		for j := range e.Lines {
			e.Lines[j].At = last.Add(time.Duration(-j) * time.Minute)
		}
		actions := []alerts.Action{}
		for _, a := range m.actions {
			a.At = &last
			actions = append(actions, a)
		}
		var igloo *string
		if m.igloo != "" {
			id := fmt.Sprintf("00000000-0000-4000-8000-0000000017%02d", i)
			igloo = &id
		}
		evidence, _ := json.Marshal(e)
		subject, _ := json.Marshal(alerts.Subject{IglooName: m.igloo, Group: groupIDs[m.group]})
		does, _ := json.Marshal(actions)
		if _, err := pool.Exec(ctx, `
			INSERT INTO alerts (rule_id, rule_name, severity, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status, status_at, status_by, assignee_id,
				count, first_at, last_at, resolution_note, actions_json, told_at)
			SELECT id, name, severity, $2, $3, 'mock:' || $4::int, $5, $6, $7, $8, $7, $9, $10, $11, $12, $7, $13, $14, $7 FROM anomaly_rules WHERE id = $1`,
			m.rule, who[0], igloo, i, subject, evidence, last, m.status, who[1], who[2], m.count, last.Add(-m.lasted), m.note, does); err != nil {
			return fmt.Errorf("mock alert %s: %w", m.rule, err)
		}
	}
	return nil
}

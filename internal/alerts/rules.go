// Package alerts is anomaly detection (spec §17): the rules, the check that
// runs them every minute, the alerts they raise and what a rule then does.
package alerts

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Severities are what an alert can weigh, mildest first.
var Severities = []string{"low", "medium", "high", "critical"}

// What a rule can do besides raising the alert, which it always does.
const (
	ActAlert       = "alert"
	ActNotifyOwner = "notify_owner"
	ActStop        = "stop"
	ActQuarantine  = "quarantine"
	ActFreezeUser  = "freeze_user"
)

// Condition is what a rule asks beyond its threshold. Each signal takes only
// its own fields.
type Condition struct {
	// NoInteractive and NoJob: nobody used the igloo in the window, and no
	// job ran in it.
	NoInteractive bool `json:"no_interactive,omitempty" yaml:"no_interactive,omitempty"`
	NoJob         bool `json:"no_job,omitempty" yaml:"no_job,omitempty"`
	// Hosts are names, or suffixes such as .example.com.
	Hosts []string `json:"hosts,omitempty" yaml:"hosts,omitempty"`
	// BaselineFactor also fires at this many times what is normal; 0 is off.
	BaselineFactor  float64  `json:"baseline_factor,omitempty" yaml:"baseline_factor,omitempty"`
	Classifications []string `json:"classifications,omitempty" yaml:"classifications,omitempty"`
	// ErrorPercent also fires when more of a site's answers are 5xx; 0 is off.
	ErrorPercent float64 `json:"error_percent,omitempty" yaml:"error_percent,omitempty"`
	// StopAfterMinutes delays the stop action while the rule keeps firing.
	StopAfterMinutes int `json:"stop_after_minutes,omitempty" yaml:"stop_after_minutes,omitempty"`
	// NewPlace also fires at a sign-in from somewhere new for that person.
	NewPlace bool `json:"new_place,omitempty" yaml:"new_place,omitempty"`
	// Patterns are DLP patterns of which one hit is enough.
	Patterns []string `json:"patterns,omitempty" yaml:"patterns,omitempty"`
	Keywords []string `json:"keywords,omitempty" yaml:"keywords,omitempty"`
	// FromHour up to ToHour, in the zone Iglu shows times in, may pass midnight.
	FromHour *int `json:"from_hour,omitempty" yaml:"from_hour,omitempty"`
	ToHour   *int `json:"to_hour,omitempty" yaml:"to_hour,omitempty"`
}

// Draft is a rule as someone wants it to be.
type Draft struct {
	Name, Description string
	// Signal is fixed once the rule exists.
	Signal          string
	Condition       Condition
	WindowMinutes   int
	Threshold       float64
	Severity        string
	Scope, Exempt   []string
	Actions         []string
	CooldownMinutes int
	Enabled         bool
}

// Rule is an anomaly rule (spec §17.2).
type Rule struct {
	ID string
	Draft
	// Builtin rules came with Iglu: they can be turned off, not deleted.
	Builtin   bool
	Version   int
	UpdatedAt time.Time
}

func (r Rule) window() time.Duration   { return time.Duration(r.WindowMinutes) * time.Minute }
func (r Rule) cooldown() time.Duration { return time.Duration(r.CooldownMinutes) * time.Minute }

// Has says whether the rule has the action.
func (r Rule) Has(action string) bool { return slices.Contains(r.Actions, action) }

func ruleOf(row store.AnomalyRule) (Rule, error) {
	r := Rule{ID: row.ID, Builtin: row.Builtin, Version: int(row.Version), UpdatedAt: row.UpdatedAt.Time, Draft: Draft{
		Name: row.Name, Description: row.Description, Signal: row.Signal, WindowMinutes: int(row.WindowMinutes), Threshold: row.Threshold,
		Severity: row.Severity, Scope: texts(row.ScopeGroupIds), Exempt: texts(row.ExemptGroupIds), Actions: row.Actions,
		CooldownMinutes: int(row.CooldownMinutes), Enabled: row.Enabled,
	}}
	if err := json.Unmarshal(row.ConditionJson, &r.Condition); err != nil {
		return r, fmt.Errorf("alerts: rule %s: %w", row.ID, err)
	}
	return r, nil
}

func texts(ids []pgtype.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

func uuids(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		if u := uuid(id); u.Valid {
			out = append(out, u)
		}
	}
	return out
}

func uuid(id string) (u pgtype.UUID) {
	_ = u.Scan(id) // one that does not parse is null
	return u
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

package alerts

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func hour(h int) *int { return &h }

// jobs is a rule that is fine as it is.
func jobs() Draft {
	return Draft{Name: "Long jobs", Description: "A job runs all day.", Signal: "job_runtime", WindowMinutes: 60, Threshold: 24, Severity: "low",
		Actions: []string{ActNotifyOwner}, CooldownMinutes: 1440, Enabled: true}
}

func TestARuleIsMadeChangedAndDeleted(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	team := f.row(t, `INSERT INTO groups (name) VALUES ('Rates') RETURNING id::text`)
	d := jobs()
	d.Name, d.Scope = "  Long jobs ", []string{team, team}
	r, err := f.svc.CreateRule(ctx, "long-jobs", d)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "Long jobs" || r.Version != 1 || r.Builtin || !slices.Equal(r.Scope, []string{team}) || !slices.Equal(r.Actions, []string{ActAlert, ActNotifyOwner}) {
		t.Errorf("made %+v: want a trimmed name, one group and the alert itself among the actions", r)
	}
	for _, clash := range []struct{ id, name, code string }{{"long-jobs", "Another", "id_taken"}, {"longer-jobs", "LONG JOBS", "name_taken"}, {"new", "Another", "invalid"}, {"No Spaces", "Another", "invalid"}} {
		d := jobs()
		d.Name = clash.name
		if _, err := f.svc.CreateRule(ctx, clash.id, d); problem(err).Code != clash.code {
			t.Errorf("create %s %q = %v, want %s", clash.id, clash.name, err, clash.code)
		}
	}

	d = r.Draft
	d.Threshold, d.Signal = 12, ""
	if r, err = f.svc.ChangeRule(ctx, "long-jobs", 1, d); err != nil || r.Threshold != 12 || r.Version != 2 || r.Signal != "job_runtime" {
		t.Fatalf("changed %+v, %v", r, err)
	}
	if _, err := f.svc.ChangeRule(ctx, "long-jobs", 1, d); problem(err).Code != "conflict" {
		t.Errorf("change of an old version = %v", err)
	}
	if _, err := f.svc.ChangeRule(ctx, "nothing", 1, d); problem(err).Code != "not_found" {
		t.Errorf("change of no rule = %v", err)
	}
	if err := f.svc.DeleteRule(ctx, "crypto-mining"); problem(err).Code != "builtin" {
		t.Errorf("delete of a built-in rule = %v", err)
	}
	if err := f.svc.DeleteRule(ctx, "long-jobs"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteRule(ctx, "long-jobs"); problem(err).Code != "not_found" {
		t.Errorf("delete twice = %v", err)
	}
}

// Whatever Iglu came with can be saved again as it is.
func TestTheBuiltInRulesAreValid(t *testing.T) {
	f := newFixture(t)
	all, err := f.svc.Rules(t.Context())
	if err != nil || len(all) != 19 {
		t.Fatalf("%d rules, %v; the spec has 17, and the alerts of a failed restore drill and a paused rollout", len(all), err)
	}
	for _, r := range all {
		if !r.Builtin {
			t.Errorf("%s is not marked as built in", r.ID)
		}
		if again, err := f.svc.ChangeRule(t.Context(), r.ID, r.Version, r.Draft); err != nil || again.Version != 2 {
			t.Errorf("%s: %+v, %v", r.ID, again, err)
		}
	}
}

func TestARuleThatCannotWorkIsRefused(t *testing.T) {
	f := newFixture(t)
	for name, c := range map[string]struct {
		change func(*Draft)
		field  string
	}{
		"no name":               {func(d *Draft) { d.Name = " " }, "name"},
		"long description":      {func(d *Draft) { d.Description = strings.Repeat("x", 501) }, "description"},
		"unknown signal":        {func(d *Draft) { d.Signal = "moon" }, "signal"},
		"no window":             {func(d *Draft) { d.WindowMinutes = 0 }, "window_minutes"},
		"window over the data":  {func(d *Draft) { d.Signal, d.WindowMinutes = "git_credentials", 61 }, "window_minutes"},
		"no number":             {func(d *Draft) { d.Threshold = math.NaN() }, "threshold"},
		"negative":              {func(d *Draft) { d.Threshold = -1 }, "threshold"},
		"over all there is":     {func(d *Draft) { d.Signal, d.Threshold = "cpu", 100 }, "threshold"},
		"idle below nothing":    {func(d *Draft) { d.Signal, d.Threshold = "gpu_idle", 0 }, "threshold"},
		"severity":              {func(d *Draft) { d.Severity = "worst" }, "severity"},
		"cooldown":              {func(d *Draft) { d.CooldownMinutes = 0 }, "cooldown_minutes"},
		"no such group":         {func(d *Draft) { d.Exempt = []string{"6abb262b-b23e-484f-ac7b-8680ab6760b7"} }, "exempt_groups"},
		"a group with no id":    {func(d *Draft) { d.Scope = []string{"Rates"} }, "scope_groups"},
		"unknown action":        {func(d *Draft) { d.Actions = []string{"shout"} }, "actions"},
		"stopping a team":       {func(d *Draft) { d.Signal, d.Actions = "quota_pressure", []string{ActStop} }, "actions"},
		"a field of another":    {func(d *Draft) { d.Condition.Keywords = []string{"xmrig"} }, "keywords"},
		"a wait with no stop":   {func(d *Draft) { d.Signal, d.Condition.StopAfterMinutes = "cpu", 30 }, "stop_after_minutes"},
		"no hosts":              {func(d *Draft) { d.Signal = "egress_host" }, "hosts"},
		"a host with a path":    {func(d *Draft) { d.Signal, d.Condition.Hosts = "egress_host", []string{"pool.example/x"} }, "hosts"},
		"no keywords":           {func(d *Draft) { d.Signal, d.Condition.Keywords = "commands", []string{" "} }, "keywords"},
		"no classification":     {func(d *Draft) { d.Signal = "data_bytes" }, "classifications"},
		"unknown one":           {func(d *Draft) { d.Signal, d.Condition.Classifications = "data_bytes", []string{"secret"} }, "classifications"},
		"less than usual":       {func(d *Draft) { d.Signal, d.Condition.BaselineFactor = "egress_bytes", 0.5 }, "baseline_factor"},
		"more than all answers": {func(d *Draft) { d.Signal, d.Condition.ErrorPercent = "site_traffic", 100 }, "error_percent"},
		"unknown pattern":       {func(d *Draft) { d.Signal, d.Condition.Patterns = "downloads", []string{"no-such"} }, "patterns"},
		"no hours":              {func(d *Draft) { d.Signal, d.Condition.FromHour = "out_of_hours", hour(1) }, "hours"},
		"hours of nothing":      {func(d *Draft) { d.Signal, d.Condition.FromHour, d.Condition.ToHour = "out_of_hours", hour(5), hour(5) }, "hours"},
		"the 24th hour":         {func(d *Draft) { d.Signal, d.Condition.FromHour, d.Condition.ToHour = "out_of_hours", hour(0), hour(24) }, "hours"},
	} {
		d := jobs()
		c.change(&d)
		_, err := f.svc.CreateRule(t.Context(), "tried", d)
		if p := problem(err); p.Code != "invalid" || p.Field != c.field {
			t.Errorf("%s = %v (field %q), want invalid %s", name, err, p.Field, c.field)
		}
	}
	d := jobs()
	d.Signal, d.Condition.Hosts = "egress_host", []string{" .Pool.Example", "*.mine.example", "one.example", "one.example"}
	r, err := f.svc.CreateRule(t.Context(), "hosts", d)
	if want := []string{".pool.example", ".mine.example", "one.example"}; err != nil || !slices.Equal(r.Condition.Hosts, want) {
		t.Errorf("hosts = %q, %v, want %q", r.Condition.Hosts, err, want)
	}
}

func problem(err error) *Problem {
	if p, ok := errors.AsType[*Problem](err); ok {
		return p
	}
	return &Problem{}
}

func TestFalseAlarmsSuggestAnExemption(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	rates := f.row(t, `INSERT INTO groups (name) VALUES ('Rates') RETURNING id::text`)
	below := f.row(t, `INSERT INTO groups (name) VALUES ('Rates research') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, below, rates)
	bob := f.row(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) SELECT id, $1 FROM groups WHERE name = 'Everyone' OR id = $2`, f.owner, below)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, rates, bob)
	alert := func(user, status string, days int) {
		f.exec(t, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, subject_key, subject_json, evidence_json, evidence_at, status, status_at, first_at, last_at)
			VALUES ('crypto-mining', 'x', 'high', $1, 'k', '{}', '{}', $3, $2, $3, $3, $3)`, user, status, f.now.AddDate(0, 0, -days))
	}
	everyone := Viewer{ID: f.person(t, "Harry", ""), Everywhere: true}
	alert(f.owner, "false_positive", 1)
	alert(f.owner, "false_positive", 100) // too long ago to count
	if got, err := f.svc.Suggestions(ctx, everyone); err != nil || len(got) != 0 {
		t.Fatalf("one false alarm suggests %+v, %v", got, err)
	}
	alert(f.owner, "false_positive", 2)
	alert(f.owner, "resolved", 2)
	alert(bob, "false_positive", 3)
	got, err := f.svc.Suggestions(ctx, everyone)
	if want := []Suggestion{{Group: below, Name: "Rates research", FalseAlarms: 2, Alerts: 3}}; err != nil || !slices.Equal(got["crypto-mining"], want) {
		t.Fatalf("suggestions = %+v, %v, want %+v", got, err, want)
	}
	// Nobody learns here of alerts about themselves, or across a barrier.
	if got, err := f.svc.Suggestions(ctx, Viewer{ID: f.owner, Everywhere: true}); err != nil || len(got) != 0 {
		t.Errorf("the person they are about sees %+v, %v", got, err)
	}
	if got, err := f.svc.Suggestions(ctx, Viewer{ID: everyone.ID, Everywhere: true, Barred: []string{f.owner}}); err != nil || len(got) != 0 {
		t.Errorf("across a barrier = %+v, %v", got, err)
	}
	// Exempting a group above it settles the suggestion.
	r, err := f.svc.Rule(ctx, "crypto-mining")
	if err != nil {
		t.Fatal(err)
	}
	r.Exempt = []string{rates}
	if _, err := f.svc.ChangeRule(ctx, r.ID, r.Version, r.Draft); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.Suggestions(ctx, everyone); err != nil || len(got["crypto-mining"]) != 0 {
		t.Errorf("suggestions of an exempt group = %+v, %v", got, err)
	}
}

package alerts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Below these an hour's p95 says nothing, so a quiet person's first real
// download, or a site's tenth request, is not many times what is normal.
const (
	floorGB       = 0.1
	floorRequests = 10
	// minRequests is how many requests a share of errors needs.
	minRequests = 20
	// minDays is how many days what is normal must cover.
	minDays      = 3
	minNightDays = 7
)

// The fields of a condition, as the rules page names them.
const (
	fieldInteractive     = "no_interactive"
	fieldJob             = "no_job"
	fieldHosts           = "hosts"
	fieldFactor          = "baseline_factor"
	fieldClassifications = "classifications"
	fieldErrors          = "error_percent"
	fieldStopAfter       = "stop_after_minutes"
	fieldNewPlace        = "new_place"
	fieldPatterns        = "patterns"
	fieldKeywords        = "keywords"
	fieldHours           = "hours"
)

// finding is one thing over a rule's threshold.
type finding struct {
	// key names the subject within the rule: what a cooldown compares. It has
	// the igloo wherever there is one, so that what is done to one igloo does
	// not count for the person's next.
	key string
	// Each is empty when the finding is not about one.
	user, igloo, group string
	// thing is a site, a data source, a network range, a quota or a job, and
	// thingID its id where it has one.
	thing, thingID string
	value          float64
	baseline       float64
	// last is the newest thing counted.
	last time.Time
	// summary says what happened, naming no person.
	summary string
	lines   []Line
	// series is set where the reading has it; the rest is read when it fires.
	series []Point
	// step is the width of a point of the series; 0 is worked out from the window.
	step time.Duration
}

// Signal is something a rule can measure (spec §17.1).
type Signal struct {
	ID, Label string
	// Unit is what the threshold counts: percent, gb, count, times or hours.
	Unit string
	// Fields are what a condition may set.
	Fields []string
	// Actions are what a rule can do about it: some name no igloo or person.
	Actions []string
	// MaxWindow is as far back as what it reads goes, in minutes. 0 is a
	// signal that looks at now, whose rules' window is not used.
	MaxWindow int
	// To is who hears of its alerts.
	To   string
	read func(context.Context, *reading) ([]finding, error)
}

// Who hears of an alert.
const (
	toSecurity   = "security"
	toCompliance = "compliance"
	toAdmins     = "admins"
	// toOwners is nobody else: a team's owners hear by the rule's action.
	toOwners = "owners"
)

const week = 7 * 24 * 60

var (
	aboutIgloo = []string{ActAlert, ActNotifyOwner, ActStop, ActQuarantine, ActFreezeUser}
	aboutUser  = []string{ActAlert, ActNotifyOwner, ActFreezeUser}
	aboutGroup = []string{ActAlert, ActNotifyOwner}
)

// Signals lists what rules can measure, in the order the rules page shows.
var Signals = []Signal{
	{"cpu", "CPU used by an igloo", "percent", []string{fieldInteractive, fieldJob, fieldStopAfter}, aboutIgloo, week, toSecurity, level("cpu", "Used %s%% of its CPU on average for %s")},
	{"memory", "Memory used by an igloo", "percent", []string{fieldInteractive, fieldJob, fieldStopAfter}, aboutIgloo, week, toSecurity, level("memory", "Used %s%% of its memory on average for %s")},
	{"gpu_idle", "Low GPU use of an igloo", "percent", []string{fieldInteractive, fieldJob, fieldStopAfter}, aboutIgloo, week, toSecurity, level("gpu", "Used only %s%% of its GPUs on average for %s")},
	{"egress_bytes", "Data to and from the outside, by person", "gb", []string{fieldFactor}, aboutIgloo, week, toSecurity, egressBytes},
	{"egress_denied", "Connections the network refused an igloo", "count", nil, aboutIgloo, week, toSecurity, egressDenied},
	{"egress_host", "Connections of an igloo to listed hosts", "count", []string{fieldHosts}, aboutIgloo, week, toSecurity, egressHosts},
	{"data_bytes", "Data to and from a data source, by person", "gb", []string{fieldFactor, fieldClassifications}, aboutIgloo, week, toSecurity, dataBytes},
	{"data_credentials", "Data source credentials an igloo asked for", "count", nil, aboutIgloo, week, toSecurity, dataCredentials},
	{"git_credentials", "Git credentials an igloo asked for", "count", nil, aboutIgloo, 60, toSecurity, gitCredentials},
	{"site_traffic", "Requests to a hosted site, against its usual", "times", []string{fieldErrors}, aboutIgloo, week, toSecurity, siteTraffic},
	{"sign_ins", "Failed sign-ins", "count", []string{fieldNewPlace}, []string{ActAlert, ActFreezeUser}, week, toSecurity, signIns},
	{"downloads", "Download requests, by person", "count", []string{fieldPatterns}, aboutIgloo, week, toSecurity, downloadRequests},
	{"secret_scan", "Commits secret scanning stopped in an igloo", "count", nil, aboutIgloo, week, toSecurity, secretScans},
	{"commands", "Recorded commands with a keyword", "count", []string{fieldKeywords}, aboutIgloo, week, toSecurity, commands},
	{"barrier_attempts", "Attempts information barriers stopped, by person", "count", nil, aboutUser, week, toCompliance, barrierAttempts},
	{"out_of_hours", "Hours worked at night by someone who never does", "count", []string{fieldHours}, aboutUser, week, toSecurity, outOfHours},
	{"quota_pressure", "Use of a team's pooled quota", "percent", nil, aboutGroup, week, toOwners, quotaPressure},
	{"backup_gap", "Time an igloo went without a backup", "hours", nil, aboutIgloo, 0, toAdmins, backupGaps},
	{"restore_drill", "Backups that failed the last restore drill", "count", nil, []string{ActAlert}, 0, toAdmins, failedDrills},
	{"agent_rollout", "Igloos without a working new agent, once the rollout paused", "count", nil, []string{ActAlert}, 0, toAdmins, pausedRollouts},
	{"job_runtime", "Time a job has been running", "hours", nil, aboutIgloo, 0, toSecurity, longJobs},
}

func signalByID(id string) (Signal, bool) {
	i := slices.IndexFunc(Signals, func(s Signal) bool { return s.ID == id })
	if i < 0 {
		return Signal{}, false
	}
	return Signals[i], true
}

// reading is one rule's look at the database.
type reading struct {
	s    *Service
	q    *store.Queries
	rule Rule
	now  time.Time
}

func (r *reading) since() time.Time { return r.now.Add(-r.rule.window()) }

// hours is the window in hours, as what is normal is per hour.
func (r *reading) hours() float64 { return r.rule.window().Hours() }

func num(v float64) string {
	if v >= 100 {
		return strconv.FormatFloat(math.Round(v), 'f', -1, 64)
	}
	return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64)
}

// span is a duration of whole minutes in words.
func span(minutes int) string {
	n, unit := minutes, "minute"
	switch {
	case minutes%1440 == 0:
		n, unit = minutes/1440, "day"
	case minutes%60 == 0:
		n, unit = minutes/60, "hour"
	}
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

func (r *reading) within() string { return " in " + span(r.rule.WindowMinutes) }

// level reads what igloos use on average, minute by minute.
func level(metric, says string) func(context.Context, *reading) ([]finding, error) {
	return func(ctx context.Context, r *reading) ([]finding, error) {
		c := r.rule.Condition
		// A minute may be missing, such as over a server restart.
		samples := int32(math.Ceil(0.9 * float64(r.rule.WindowMinutes))) //nolint:gosec // G115: at most a week
		rows, err := r.q.BusyIgloos(ctx, store.BusyIgloosParams{Metric: metric, Since: at(r.since()), Samples: samples, Below: metric == "gpu",
			NoInteractive: c.NoInteractive, NoJob: c.NoJob, Threshold: r.rule.Threshold})
		out := make([]finding, len(rows))
		for i, x := range rows {
			summary := fmt.Sprintf(says, num(x.Value), span(r.rule.WindowMinutes))
			switch {
			case c.NoInteractive && c.NoJob:
				summary += " while nobody used it and no job ran"
			case c.NoInteractive:
				summary += " while nobody used it"
			case c.NoJob:
				summary += " while no job ran"
			}
			out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time, summary: summary + "."}
		}
		return out, err
	}
}

// moved words an amount of data against what is normal.
func (r *reading) moved(gb, baseline float64, where string) string {
	s := "Moved " + num(gb) + " GB to and from " + where + r.within() + "."
	if usual := baseline * r.hours(); usual > 0 {
		s += " A busy time for this person is " + num(usual) + " GB."
	}
	return s
}

func egressBytes(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.EgressByPerson(ctx, store.EgressByPersonParams{Threshold: r.rule.Threshold, Factor: r.rule.Condition.BaselineFactor, Hours: r.hours(), Floor: floorGB, Since: at(r.since())})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "user:" + x.UserID.String() + "/igloo:" + x.IglooID.String(), user: x.UserID.String(), igloo: x.IglooID.String(), value: x.Value, baseline: x.Baseline, last: x.Last.Time,
			summary: r.moved(x.Value, x.Baseline, "the outside") + " Most of it went through this igloo."}
	}
	return out, err
}

func egressDenied(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.EgressDenied(ctx, store.EgressDeniedParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "The network refused " + num(x.Value) + " of its connections" + r.within() + "."}
	}
	return out, err
}

// hosts splits names from suffixes, which start with a dot. A suffix covers
// its bare name too.
func hosts(all []string) (names, suffixes []string) {
	names, suffixes = []string{}, []string{}
	for _, h := range all {
		if strings.HasPrefix(h, ".") {
			suffixes = append(suffixes, h)
			h = h[1:]
		}
		names = append(names, h)
	}
	return names, suffixes
}

func egressHosts(ctx context.Context, r *reading) ([]finding, error) {
	names, suffixes := hosts(r.rule.Condition.Hosts)
	rows, err := r.q.EgressToHosts(ctx, store.EgressToHostsParams{Since: at(r.since()), Hosts: names, Suffixes: suffixes, Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "Asked for a host on the rule's list " + times(x.Value) + r.within() + "."}
	}
	return out, err
}

func times(v float64) string {
	if v == 1 {
		return "once"
	}
	return num(v) + " times"
}

func dataBytes(ctx context.Context, r *reading) ([]finding, error) {
	c := r.rule.Condition
	rows, err := r.q.DataByPerson(ctx, store.DataByPersonParams{Now: at(r.now), Since: at(r.since()), Threshold: r.rule.Threshold, Factor: c.BaselineFactor, Hours: r.hours(), Floor: floorGB, Classifications: c.Classifications})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "user:" + x.UserID.String() + "/igloo:" + x.IglooID.String() + "/source:" + x.SourceID.String(), user: x.UserID.String(), igloo: x.IglooID.String(), thing: x.SourceName, thingID: x.SourceID.String(),
			value: x.Value, baseline: x.Baseline, last: x.Last.Time, step: time.Hour,
			summary: r.moved(x.Value, x.Baseline, "the data source "+x.SourceName)}
	}
	return out, err
}

func dataCredentials(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.DataCredentialBursts(ctx, store.DataCredentialBurstsParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "Asked for data source credentials " + times(x.Value) + r.within() + "."}
	}
	return out, err
}

func gitCredentials(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.GitCredentialBursts(ctx, store.GitCredentialBurstsParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "Asked for Git credentials " + times(x.Value) + r.within() + "."}
	}
	return out, err
}

func siteTraffic(ctx context.Context, r *reading) ([]finding, error) {
	percent := r.rule.Condition.ErrorPercent
	rows, err := r.q.SiteTraffic(ctx, store.SiteTrafficParams{Now: at(r.now), Since: at(r.since()), Threshold: r.rule.Threshold, Hours: r.hours(), Floor: floorRequests, ErrorPercent: percent, MinRequests: minRequests})
	out := make([]finding, len(rows))
	for i, x := range rows {
		f := finding{key: "site:" + x.SiteID.String(), user: x.UserID.String(), igloo: x.IglooID.String(), thing: x.SiteName, thingID: x.SiteID.String(), baseline: x.Baseline, last: x.Last.Time, step: time.Hour}
		usual := max(x.Baseline, floorRequests) * r.hours()
		f.value = x.Value / usual
		var said []string
		if x.Baseline > 0 && f.value > r.rule.Threshold {
			said = append(said, fmt.Sprintf("got %s requests%s, %s times a busy time for it", num(x.Value), r.within(), num(f.value)))
		}
		if share := 100 * x.Errors / x.Value; percent > 0 && x.Value >= minRequests && share > percent {
			said = append(said, fmt.Sprintf("answered %s%% of %s requests%s with an error", num(share), num(x.Value), r.within()))
		}
		f.summary = "The hosted site " + x.SiteName + " " + strings.Join(said, " and ") + "."
		out[i] = f
	}
	return out, err
}

func signIns(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.FailedSignIns(ctx, store.FailedSignInsParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	if err != nil {
		return nil, err
	}
	var out []finding
	for _, x := range rows {
		f := finding{key: "network:" + x.Network, thing: x.Network, value: x.Value, last: x.Last.Time, summary: num(x.Value) + " sign-ins failed" + r.within() + " from " + from(x.Network, x.Country) + "."}
		if x.UserID.Valid {
			f.key, f.user, f.thing = "user:"+x.UserID.String(), x.UserID.String(), ""
			f.summary = num(x.Value) + " sign-ins of this person were refused" + r.within() + "."
		}
		out = append(out, f)
	}
	if !r.rule.Condition.NewPlace {
		return out, nil
	}
	places, err := r.q.NewSignInPlaces(ctx, at(r.since()))
	for _, x := range places {
		out = append(out, finding{key: "user:" + x.UserID.String() + "/place", user: x.UserID.String(), thing: x.Network, value: 1, last: x.Last.Time,
			summary: "Signed in from " + from(x.Network, x.Country) + ", where this person never signed in from before."})
	}
	return out, err
}

func from(network, country string) string {
	if country == "" {
		return network
	}
	return country + " (" + network + ")"
}

func downloadRequests(ctx context.Context, r *reading) ([]finding, error) {
	rules := make([]string, len(r.rule.Condition.Patterns))
	for i, p := range r.rule.Condition.Patterns {
		rules[i] = "pattern:" + p
	}
	rows, err := r.q.DownloadPressure(ctx, store.DownloadPressureParams{Since: at(r.since()), Rules: rules, Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "user:" + x.UserID.String() + "/igloo:" + x.IglooID.String(), user: x.UserID.String(), igloo: x.IglooID.String(), value: x.Value, last: x.Last.Time,
			summary: "Asked for downloads " + times(x.Value) + r.within() + "."}
		if x.Hits > 0 {
			out[i].summary = "Asked for downloads " + times(x.Value) + r.within() + ". Files of " + num(float64(x.Hits)) + " of them held something a listed DLP pattern looks for."
		}
	}
	return out, err
}

func secretScans(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.SecretScanBlocks(ctx, store.SecretScanBlocksParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "Secret scanning stopped a commit " + times(x.Value) + r.within() + "."}
	}
	return out, err
}

var (
	spaces = regexp.MustCompile(`\s+`)
	pipes  = regexp.MustCompile(` ?\| ?`)
	starts = regexp.MustCompile(`^[a-z0-9_]`)
	ends   = regexp.MustCompile(`[ |].*[a-z0-9_]$`)
)

// keyword is the expression that finds a keyword in a command, whatever the
// case and the spacing. It must start a word: rsync -e is not nc -e. One of
// several parts must end one too: | sha256sum is not | sh. A single word also
// finds the longer ones it begins, such as xmrigDaemon.
func keyword(s string) string {
	s = pipes.ReplaceAllString(spaces.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), " "), "|")
	out := regexp.QuoteMeta(s)
	if starts.MatchString(s) {
		out = `(^|[^a-z0-9_])` + out
	}
	if ends.MatchString(s) {
		out += `($|[^a-z0-9_])`
	}
	return out
}

func commands(ctx context.Context, r *reading) ([]finding, error) {
	words := map[string]string{} // as compared: as written
	keys := make([]string, len(r.rule.Condition.Keywords))
	for i, k := range r.rule.Condition.Keywords {
		keys[i] = keyword(k)
		words[keys[i]] = k
	}
	rows, err := r.q.SuspiciousCommands(ctx, store.SuspiciousCommandsParams{Since: at(r.since()), Keywords: keys, Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		f := finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time}
		for _, k := range x.Keywords {
			f.lines = append(f.lines, Line{At: x.Last.Time, What: words[k]})
		}
		f.summary = "A keyword of the rule was in " + num(x.Value) + " recorded commands" + r.within() + ". A command auditor can read them."
		if x.Value == 1 {
			f.summary = "A keyword of the rule was in a recorded command. A command auditor can read it."
		}
		out[i] = f
	}
	return out, err
}

func barrierAttempts(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.BarrierAttempts(ctx, store.BarrierAttemptsParams{Since: at(r.since()), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "user:" + x.UserID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: "Information barriers stopped this person " + times(x.Value) + r.within() + "."}
	}
	return out, err
}

func outOfHours(ctx context.Context, r *reading) ([]finding, error) {
	zone := "UTC"
	if err := r.s.settings.Decode("system.display_tz", &zone); err != nil {
		return nil, err
	}
	c := r.rule.Condition
	if c.FromHour == nil || c.ToHour == nil {
		return nil, fmt.Errorf("alerts: rule %s has no hours", r.rule.ID)
	}
	rows, err := r.q.NightWork(ctx, store.NightWorkParams{Zone: zone, FromHour: int32(*c.FromHour), ToHour: int32(*c.ToHour), //nolint:gosec // G115: hours
		Since: at(r.since()), MinDays: minNightDays, Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "user:" + x.UserID.String(), user: x.UserID.String(), value: x.Value, last: x.Last.Time,
			summary: fmt.Sprintf("Used an igloo between %02d:00 and %02d:00, as this person never did in the last weeks.", *c.FromHour, *c.ToHour)}
	}
	return out, err
}

func backupGaps(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.BackupGaps(ctx, store.BackupGapsParams{Now: at(r.now), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "igloo:" + x.IglooID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), value: x.Value, last: r.now,
			summary: "Has had no new backup for " + num(math.Floor(x.Value)) + " hours, though it should be backed up."}
	}
	return out, err
}

// failedDrills finds the last restore drill while it is a failed one (spec
// §15.3): one alert each, however long it stays the last.
func failedDrills(ctx context.Context, r *reading) ([]finding, error) {
	d, err := r.q.FailedDrill(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	// One that had nothing to restore counts as one backup that failed.
	failed := max(1, float64(d.Failed))
	if err != nil || failed <= r.rule.Threshold {
		return nil, err
	}
	summary := "The last restore drill failed. " + d.Detail
	if d.Tried > 0 {
		summary = fmt.Sprintf("%d of %d backups did not come back in the last restore drill.", d.Failed, d.Tried)
	}
	return []finding{{key: "drill:" + d.ID.String(), value: failed, last: d.FinishedAt.Time, summary: summary}}, nil
}

// pausedRollouts finds the agent rollout that Iglu paused (spec §15.4): one
// alert each time it does.
func pausedRollouts(ctx context.Context, r *reading) ([]finding, error) {
	ro, err := r.q.StoppedRollout(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || float64(ro.Failed) <= r.rule.Threshold {
		return nil, err
	}
	return []finding{{key: "rollout:" + ro.Version + ro.PausedAt.Time.Format(time.RFC3339), value: float64(ro.Failed), last: ro.PausedAt.Time,
		summary: "The rollout of the agent " + ro.Version + " is paused. " + ro.PausedReason}}, nil
}

func longJobs(ctx context.Context, r *reading) ([]finding, error) {
	rows, err := r.q.LongJobs(ctx, store.LongJobsParams{Now: at(r.now), Threshold: r.rule.Threshold})
	out := make([]finding, len(rows))
	for i, x := range rows {
		out[i] = finding{key: "run:" + x.RunID.String(), igloo: x.IglooID.String(), user: x.UserID.String(), thing: x.JobName, value: x.Value, last: r.now,
			summary: "The job " + x.JobName + " has been running for " + num(x.Value) + " hours."}
	}
	return out, err
}

func quotaPressure(ctx context.Context, r *reading) ([]finding, error) {
	if r.s.Pools == nil {
		return nil, nil
	}
	pools, err := r.s.Pools(ctx, r.now, r.rule.window(), r.rule.Threshold/100)
	out := make([]finding, len(pools))
	for i, p := range pools {
		out[i] = finding{key: "group:" + p.Group + "/" + p.Resource, group: p.Group, thing: p.Words, value: p.Used * 100, last: r.now,
			summary: fmt.Sprintf("%s used %s%% or more of its %s for %s.", p.GroupName, num(p.Used*100), p.Words, span(r.rule.WindowMinutes))}
		for _, x := range p.Shares {
			out[i].series = append(out[i].series, Point{At: x.At, Value: x.Used * 100})
		}
	}
	return out, err
}

// Package jobs runs commands and notebooks in igloos without anyone's
// browser open (spec §23): what a person asks for, when it is due, and the
// runs themselves, which the igloo's agent carries out and reports on.
package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Settings reads global settings.
type Settings interface {
	Decode(key string, into any) error
}

// Igloos is what jobs need of the igloos: to look, to start one through
// admission, to save and stop it, and to talk to its agent.
type Igloos interface {
	Get(ctx context.Context, id string) (store.Igloo, error)
	Start(ctx context.Context, id string, by audit.Event) (store.Igloo, error)
	CancelWait(ctx context.Context, id string, by audit.Event) (store.Igloo, error)
	Stop(ctx context.Context, id string, by audit.Event) (store.Igloo, error)
	ParkAs(ctx context.Context, id, why string, by audit.Event) (store.Igloo, error)
	Finish(ctx context.Context, id string, fin igloos.Finish, by audit.Event) (store.Igloo, error)
	AgentOf(ig store.Igloo) (igloos.Agent, error)
}

// Notice is something to tell a job's owner.
type Notice struct {
	Kind, Severity, Title, Body, Link string
	// Once, when set, names the notice: it is sent only the first time.
	Once string
}

// Service keeps jobs and runs them.
type Service struct {
	pool     *pgxpool.Pool
	Settings Settings
	// Entitlements are a person's merged policy values, by key.
	Entitlements func(ctx context.Context, userID string) (map[string]json.RawMessage, error)
	Igloos       Igloos
	// Frozen is the message of a freeze that covers a person's igloos from
	// template, or "" (spec §15.1); nil is never.
	Frozen func(ctx context.Context, owner pgtype.UUID, template string) (string, error)
	// Budget is why a used-up budget keeps a person's igloos billed to group
	// from starting, or "" (spec §14.4); nil never does.
	Budget func(ctx context.Context, owner, group pgtype.UUID) (string, error)
	Audit  *audit.Log
	// Notify tells a user something; nil tells nobody.
	Notify func(ctx context.Context, user string, n Notice)
	Now    func() time.Time
	wake   chan struct{}
	// began is when this server did: runs it could not hear of before are
	// not taken for lost.
	began time.Time
}

// New returns a Service over pool.
func New(pool *pgxpool.Pool, settings Settings, ig Igloos) *Service {
	return &Service{pool: pool, Settings: settings, Igloos: ig, Now: time.Now, wake: make(chan struct{}, 1), began: time.Now()}
}

// Woken receives when a pass is wanted now.
func (s *Service) Woken() <-chan struct{} { return s.wake }

// Wake runs a pass now, for a run asked for or ended.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// ErrNotFound means there is no such job or run.
var ErrNotFound = errors.New("jobs: no such job")

// Refusal is something the rules do not allow, in words for the person.
type Refusal struct{ Code, Message string }

func (r *Refusal) Error() string { return r.Message }

func refuse(code, format string, args ...any) error {
	return &Refusal{Code: code, Message: fmt.Sprintf(format, args...)}
}

// The kinds of job (spec §23.1).
const (
	RunNow    = "run_now"
	Scheduled = "scheduled"
	Notebook  = "notebook"
)

// Draft is a job as its owner wants it.
type Draft struct {
	Name string
	Type string
	// Argv is the program and its arguments; a notebook job has a Notebook
	// and Params (text, numbers and yes or no) instead.
	Argv     []string
	Notebook string
	Params   map[string]any
	// Workdir is the folder it runs in; empty is the work folder, or the
	// notebook's own.
	Workdir string
	Env     map[string]string
	// Cron, TZ and the two days are its schedule; an empty Cron is none.
	Cron, TZ       string
	Starts, Ends   pgtype.Date
	TimeoutMinutes int
	Concurrency    string
	AfterRun       string
	NotifyOn       []string
	// Outputs are patterns of the files its runs list, relative to Workdir.
	Outputs []string
	Enabled bool
}

// Job is a job with what it was saved with.
type Job struct {
	store.Job
	Argv   []string
	Params map[string]any
	Env    map[string]string
	// Last is its newest run, if it has one.
	Last *Last
	// IglooName and IglooStatus are set where jobs of several igloos are
	// listed.
	IglooName, IglooStatus string
}

// Last is how a job's newest run went or is going.
type Last struct {
	ID, Status, Reason string
	ExitCode           *int
	QueuedAt           time.Time
	EndedAt            *time.Time
}

// Limits are what the owner's policies and the igloo's own settings allow
// its jobs (spec §23.2).
type Limits struct {
	// Jobs is off, run_now or scheduled; Why says where off comes from.
	Jobs, Why string
	// Concurrent jobs, the hours one may run and the schedules a person may
	// keep switched on; Schedules is how many they have.
	MaxConcurrent, MaxHours, MaxSchedules, Schedules int
	// TZ is the zone a new schedule starts from.
	TZ string
}

// jobsLock is the first key of the advisory lock taken per owner.
const jobsLock = 0x1961_0023

var kinds = []string{"off", RunNow, Scheduled}

// limits reads what the owner of ig may run in it now. besides is a job not
// to count among their schedules: the one being changed.
func (s *Service) limits(ctx context.Context, q *store.Queries, ig store.Igloo, besides pgtype.UUID) (Limits, error) {
	ents, err := s.Entitlements(ctx, ig.OwnerID.String())
	if err != nil {
		return Limits{}, err
	}
	l := Limits{Jobs: "off"}
	read := func(key string, into any) {
		if raw, ok := ents[key]; ok {
			_ = json.Unmarshal(raw, into) // validated by the registry when stored
		}
	}
	read("jobs.jobs", &l.Jobs)
	read("jobs.max_concurrent_jobs", &l.MaxConcurrent)
	read("jobs.max_job_runtime_hours", &l.MaxHours)
	read("jobs.max_schedules", &l.MaxSchedules)
	if l.Jobs == "off" {
		l.Why = "Your policies do not allow jobs."
	}
	// The igloo's own Jobs setting narrows its owner's. One made before the
	// setting existed has none, and follows the policies.
	var own struct {
		Jobs *string `json:"jobs.jobs"`
	}
	_ = json.Unmarshal(ig.SettingsJson, &own) // an igloo without settings has none of its own
	if own.Jobs != nil && slices.Index(kinds, *own.Jobs) < slices.Index(kinds, l.Jobs) {
		l.Jobs = *own.Jobs
		if l.Jobs == "off" {
			l.Why = "Jobs are off in this igloo's settings."
		}
	}
	if ig.WorkspaceKind == entitlements.KindWindowsVM {
		l.Jobs, l.Why = "off", "Jobs run in Linux igloos only."
	}
	if l.Jobs != "off" && (l.MaxConcurrent < 1 || l.MaxHours < 1) {
		l.Jobs, l.Why = "off", "Your policies allow jobs, but none at once or for no time. Ask your administrator to raise Jobs at once and Longest job."
	}
	if err := s.Settings.Decode("system.display_tz", &l.TZ); err != nil {
		return Limits{}, err
	}
	if _, err := time.LoadLocation(l.TZ); err != nil || l.TZ == "" {
		l.TZ = "UTC"
	}
	n, err := q.CountSchedulesOf(ctx, store.CountSchedulesOfParams{OwnerID: ig.OwnerID, Besides: besides})
	l.Schedules = int(n)
	return l, err
}

// Of lists an igloo's jobs and what its owner may run there.
func (s *Service) Of(ctx context.Context, ig store.Igloo) ([]Job, Limits, error) {
	q := store.New(s.pool)
	l, err := s.limits(ctx, q, ig, pgtype.UUID{Valid: true})
	if err != nil {
		return nil, Limits{}, err
	}
	rows, err := q.JobsOfIgloo(ctx, ig.ID)
	out := make([]Job, 0, len(rows))
	for _, r := range rows {
		j := view(r.Job)
		j.Last = last(r.LastID, r.LastStatus, r.LastReason, r.LastExitCode, r.LastQueuedAt, r.LastEndedAt)
		out = append(out, j)
	}
	return out, l, err
}

// Mine lists every job of a person's igloos (spec §23.4, My jobs).
func (s *Service) Mine(ctx context.Context, owner string) ([]Job, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).JobsOfOwner(ctx, id)
	out := make([]Job, 0, len(rows))
	for _, r := range rows {
		j := view(r.Job)
		j.Last = last(r.LastID, r.LastStatus, r.LastReason, r.LastExitCode, r.LastQueuedAt, r.LastEndedAt)
		j.IglooName, j.IglooStatus = r.IglooName, r.IglooStatus
		out = append(out, j)
	}
	return out, err
}

// Shown says whether a person's pages show jobs: they may run some, or have
// some from when they could (spec §23.2, off hides them).
func (s *Service) Shown(ctx context.Context, user string) (bool, error) {
	ents, err := s.Entitlements(ctx, user)
	if err != nil {
		return false, err
	}
	if kind := strings.Trim(string(ents["jobs.jobs"]), `"`); kind == RunNow || kind == Scheduled {
		return true, nil
	}
	mine, err := s.Mine(ctx, user)
	return len(mine) > 0, err
}

// Get returns one job, its igloo and what may be run there.
func (s *Service) Get(ctx context.Context, id string) (Job, store.Igloo, Limits, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Job{}, store.Igloo{}, Limits{}, ErrNotFound
	}
	q := store.New(s.pool)
	row, err := q.JobByID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return Job{}, store.Igloo{}, Limits{}, err
	}
	ig, err := q.IglooByID(ctx, row.IglooID)
	if err != nil {
		return Job{}, store.Igloo{}, Limits{}, err
	}
	l, err := s.limits(ctx, q, ig, row.ID)
	return view(row), ig, l, err
}

func view(r store.Job) Job {
	j := Job{Job: r, Argv: []string{}, Params: map[string]any{}, Env: map[string]string{}}
	_ = json.Unmarshal(r.ArgvJson, &j.Argv) // all three written by this package
	_ = json.Unmarshal(r.EnvJson, &j.Env)
	j.Params, _ = params(r.ParamsJson)
	return j
}

// params reads saved parameters, whole numbers staying whole.
func params(raw []byte) (map[string]any, error) {
	out := map[string]any{}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&out)
	return out, err
}

func last(id pgtype.UUID, status, reason string, exit pgtype.Int4, queued, ended pgtype.Timestamptz) *Last {
	if !id.Valid {
		return nil
	}
	l := &Last{ID: id.String(), Status: status, Reason: reason, QueuedAt: queued.Time}
	if exit.Valid {
		l.ExitCode = new(int(exit.Int32))
	}
	if ended.Valid {
		l.EndedAt = &ended.Time
	}
	return l
}

// Create saves a new job in ig.
func (s *Service) Create(ctx context.Context, by audit.Actor, ig store.Igloo, d Draft) (Job, error) {
	var out Job
	err := s.owned(ctx, ig.OwnerID, func(q *store.Queries, tx pgx.Tx) error {
		l, err := s.limits(ctx, q, ig, pgtype.UUID{Valid: true})
		if err != nil {
			return err
		}
		row, err := s.check(l, d)
		if err != nil {
			return err
		}
		created, err := q.InsertJob(ctx, store.InsertJobParams{IglooID: ig.ID, OwnerID: ig.OwnerID, Name: row.Name, Type: row.Type, ArgvJson: row.ArgvJson,
			NotebookPath: row.NotebookPath, ParamsJson: row.ParamsJson, Workdir: row.Workdir, EnvJson: row.EnvJson, ScheduleCron: row.ScheduleCron, Tz: row.Tz,
			StartsOn: row.StartsOn, EndsOn: row.EndsOn, TimeoutMinutes: row.TimeoutMinutes, Concurrency: row.Concurrency, AfterRun: row.AfterRun,
			NotifyOn: row.NotifyOn, OutputFiles: row.OutputFiles, Enabled: row.Enabled, NextRunAt: row.NextRunAt})
		if err != nil {
			return named(err)
		}
		out = view(created)
		return s.record(ctx, tx, by, "job.create", created, details(created))
	})
	return out, err
}

// Update changes a job. A run already going keeps to what it was started with.
func (s *Service) Update(ctx context.Context, by audit.Actor, id pgtype.UUID, ig store.Igloo, d Draft) (Job, error) {
	var out Job
	err := s.owned(ctx, ig.OwnerID, func(q *store.Queries, tx pgx.Tx) error {
		old, err := q.JobByIDForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		l, err := s.limits(ctx, q, ig, id)
		if err != nil {
			return err
		}
		row, err := s.check(l, d)
		if err != nil {
			return err
		}
		updated, err := q.UpdateJob(ctx, store.UpdateJobParams{ID: old.ID, Name: row.Name, Type: row.Type, ArgvJson: row.ArgvJson,
			NotebookPath: row.NotebookPath, ParamsJson: row.ParamsJson, Workdir: row.Workdir, EnvJson: row.EnvJson, ScheduleCron: row.ScheduleCron, Tz: row.Tz,
			StartsOn: row.StartsOn, EndsOn: row.EndsOn, TimeoutMinutes: row.TimeoutMinutes, Concurrency: row.Concurrency, AfterRun: row.AfterRun,
			NotifyOn: row.NotifyOn, OutputFiles: row.OutputFiles, Enabled: row.Enabled, NextRunAt: row.NextRunAt})
		if err != nil {
			return named(err)
		}
		out = view(updated)
		before, after := details(old), details(updated)
		changed := map[string]any{}
		for k, v := range after {
			if fmt.Sprint(before[k]) != fmt.Sprint(v) {
				changed[k] = map[string]any{"before": before[k], "after": v}
			}
		}
		// Their values are not in the record, so say when only those changed.
		for k, edited := range map[string]bool{"arguments": !bytes.Equal(old.ArgvJson, updated.ArgvJson), "parameters": !bytes.Equal(old.ParamsJson, updated.ParamsJson),
			"variables": !bytes.Equal(old.EnvJson, updated.EnvJson), "outputs": !slices.Equal(old.OutputFiles, updated.OutputFiles)} {
			if _, counted := changed[k]; edited && !counted {
				changed[k] = "edited"
			}
		}
		if len(changed) == 0 {
			return nil
		}
		return s.record(ctx, tx, by, "job.change", updated, changed)
	})
	return out, err
}

// Delete removes a job and its history. One with a run going must be
// cancelled first, so nothing is left running that no page shows.
func (s *Service) Delete(ctx context.Context, by audit.Actor, id pgtype.UUID, owner pgtype.UUID) error {
	return s.owned(ctx, owner, func(q *store.Queries, tx pgx.Tx) error {
		old, err := q.JobByIDForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if open, err := q.OpenRunsOfJob(ctx, id); err != nil {
			return err
		} else if len(open) > 0 {
			return refuse("running", "%s has a run going. Cancel it first.", old.Name)
		}
		if n, err := q.DeleteJob(ctx, id); err != nil {
			return err
		} else if n == 0 {
			return refuse("legal_hold", "An igloo of yours is on legal hold, so your jobs and their history are kept. Switch %s off instead.", old.Name)
		}
		return s.record(ctx, tx, by, "job.delete", old, nil)
	})
}

// owned runs fn while no other change to the owner's jobs can: their
// schedules are counted one change at a time.
func (s *Service) owned(ctx context.Context, owner pgtype.UUID, fn func(q *store.Queries, tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", jobsLock, owner.String()); err != nil {
			return err
		}
		return fn(store.New(tx), tx)
	})
}

// named turns the index on names' refusal into words.
func named(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.ConstraintName == "jobs_name" {
		return refuse("name", "This igloo has a job of that name already.")
	}
	return err
}

// paramName is a name papermill can give a parameter: a Python one.
var paramName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// check holds a draft to the limits, and returns it as a row to save.
func (s *Service) check(l Limits, d Draft) (store.Job, error) {
	row := store.Job{Name: strings.TrimSpace(d.Name), Type: d.Type, ParamsJson: []byte("{}"), Enabled: d.Enabled, StartsOn: d.Starts, EndsOn: d.Ends,
		Concurrency: d.Concurrency, AfterRun: d.AfterRun, NotifyOn: d.NotifyOn, OutputFiles: d.Outputs, Workdir: d.Workdir, Tz: d.TZ}
	if l.Jobs == "off" {
		return row, refuse("not_allowed", "%s", l.Why)
	}
	if n := len([]rune(row.Name)); n < 1 || n > 80 || strings.ContainsFunc(row.Name, func(r rune) bool { return r < ' ' }) {
		return row, refuse("name", "Give the job a name of up to 80 characters.")
	}
	argv := d.Argv
	switch d.Type {
	case RunNow, Scheduled:
		if row.Workdir == "" {
			row.Workdir = agentapi.JobWork
		}
	case Notebook:
		if row.Workdir == "" {
			row.Workdir = path.Dir(d.Notebook)
		}
		if err := checkNotebook(d.Notebook, d.Params); err != nil {
			return row, err
		}
		row.NotebookPath = pgtype.Text{String: d.Notebook, Valid: true}
		raw, err := json.Marshal(d.Params)
		if err != nil {
			return row, err
		}
		if d.Params != nil {
			row.ParamsJson = raw
		}
		argv = papermill(d.Notebook, "out.ipynb", row.Workdir, d.Params)
		// What the run adds to the patterns has to pass the igloo's check too.
		if own := patternOf(notebookOutput(d.Notebook, s.Now()), row.Workdir); len(own) > 255 {
			return row, refuse("notebook", "The notebook's path is too long. Shorten its name, or make its folder the working folder.")
		} else if own != "" && len(d.Outputs) == 20 {
			return row, refuse("outputs", "A notebook job lists at most 19 patterns of output files: its own output is the first.")
		}
	default:
		return row, refuse("type", "A job is run now, scheduled or a notebook.")
	}
	if err := agentapi.CheckJobCommand(argv, row.Workdir, d.Env); err != nil {
		return row, refuse("command", "%s.", sentence(err))
	}
	for k, v := range d.Env {
		if strings.ContainsAny(v, "\r\n") { // the editor keeps one to a line
			return row, refuse("command", "The value of %s has a line break. Keep it on one line.", k)
		}
	}
	if err := agentapi.CheckJobOutputs(d.Outputs); err != nil {
		return row, refuse("outputs", "%s.", sentence(err))
	}
	if row.OutputFiles == nil {
		row.OutputFiles = []string{}
	}
	if d.Type != Notebook {
		row.ArgvJson, _ = json.Marshal(d.Argv) // strings
	}
	env := d.Env
	if env == nil {
		env = map[string]string{}
	}
	row.EnvJson, _ = json.Marshal(env) // strings
	if err := s.checkSchedule(l, d, &row); err != nil {
		return row, err
	}
	if d.TimeoutMinutes < 1 || d.TimeoutMinutes > l.MaxHours*60 {
		return row, refuse("timeout", "A job may run for 1 to %d minutes (%s).", l.MaxHours*60, hours(l.MaxHours))
	}
	row.TimeoutMinutes = int32(d.TimeoutMinutes) //nolint:gosec // within the limit
	if !slices.Contains([]string{"skip", "queue"}, d.Concurrency) || !slices.Contains([]string{"keep_running", "return_to_previous", "save_and_stop"}, d.AfterRun) ||
		slices.ContainsFunc(d.NotifyOn, func(n string) bool { return n != "success" && n != "failure" }) {
		return row, refuse("options", "One of the job's options is not one Iglu knows.")
	}
	if row.NotifyOn == nil {
		row.NotifyOn = []string{}
	}
	return row, nil
}

// checkSchedule holds a draft's schedule to the limits and works out when it
// runs next.
func (s *Service) checkSchedule(l Limits, d Draft, row *store.Job) error {
	row.ScheduleCron = strings.Join(strings.Fields(d.Cron), " ")
	if row.Tz == "" {
		row.Tz = l.TZ
	}
	switch {
	case d.Type == RunNow && row.ScheduleCron != "":
		return refuse("schedule", "A job with a schedule is a scheduled job.")
	case d.Type == Scheduled && row.ScheduleCron == "":
		return refuse("schedule", "Say when the job runs.")
	case row.ScheduleCron == "":
		row.StartsOn, row.EndsOn = pgtype.Date{}, pgtype.Date{}
		return nil
	case l.Jobs != Scheduled:
		return refuse("not_allowed", "Only jobs you start yourself are allowed here, not schedules.")
	case d.Enabled && l.Schedules >= l.MaxSchedules:
		return refuse("max_schedules", "You have %d of the %d schedules your policies allow. Switch one off to add another.", l.Schedules, l.MaxSchedules)
	}
	sch, err := ParseSchedule(row.ScheduleCron, row.Tz, d.Starts, d.Ends)
	if err != nil {
		return refuse("schedule", "%s.", sentence(err))
	}
	next, ok := sch.Next(s.Now())
	if !ok {
		return refuse("schedule", "This schedule never comes round again.")
	}
	if d.Enabled {
		row.NextRunAt = pgtype.Timestamptz{Time: next, Valid: true}
	}
	return nil
}

func checkNotebook(file string, params map[string]any) error {
	if path.Ext(file) != ".ipynb" || path.Clean(file) != file || !strings.HasPrefix(file, agentapi.JobWork+"/") {
		return refuse("notebook", "Pick a notebook (.ipynb) inside %s.", agentapi.JobWork)
	}
	if len(params) > 64 {
		return refuse("params", "A notebook takes at most 64 parameters.")
	}
	for k, v := range params {
		if !paramName.MatchString(k) {
			return refuse("params", "%q is not a name a parameter can have: use letters, digits and underscores.", k)
		}
		switch v := v.(type) {
		case string:
			if len(v) > 4096 {
				return refuse("params", "The value of %s is longer than 4,096 characters.", k)
			}
		case bool, float64, json.Number:
		default:
			return refuse("params", "The value of %s must be text, a number, or yes or no.", k)
		}
	}
	return nil
}

// papermill is the command that runs a notebook (spec §23.1; the options are
// papermill 2.7's own). Text goes by -r, so papermill never reads "1" or
// "None" in it as something else.
func papermill(notebook, output, workdir string, params map[string]any) []string {
	argv := []string{"papermill", notebook, output, "--cwd", workdir, "--log-output", "--no-progress-bar"}
	for _, k := range slices.Sorted(maps.Keys(params)) {
		switch v := params[k].(type) {
		case string:
			argv = append(argv, "-r", k, v)
		case bool:
			argv = append(argv, "-p", k, map[bool]string{true: "True", false: "False"}[v])
		default:
			argv = append(argv, "-p", k, fmt.Sprint(v))
		}
	}
	return argv
}

// Preview is a schedule's next times, for the editor, or why it is not one.
func Preview(line, tz string, starts, ends pgtype.Date, after time.Time) ([]time.Time, error) {
	s, err := ParseSchedule(line, tz, starts, ends)
	if err != nil {
		return nil, refuse("schedule", "%s.", sentence(err))
	}
	return s.Upcoming(after, 5), nil
}

func sentence(err error) string {
	msg, _, _ := strings.Cut(err.Error(), "\n") // the first of several
	return strings.ToUpper(msg[:1]) + msg[1:]
}

func hours(n int) string {
	if n == 1 {
		return "1 hour"
	}
	return fmt.Sprintf("%d hours", n)
}

// details are what the audit log keeps of a job. Arguments, parameters and
// variables may hold personal data (spec §21), so only their number does.
func details(j store.Job) map[string]any {
	v := view(j)
	d := map[string]any{"type": j.Type, "workdir": j.Workdir, "timeout_minutes": j.TimeoutMinutes, "concurrency": j.Concurrency, "after_run": j.AfterRun,
		"enabled": j.Enabled, "variables": len(v.Env), "notify_on": j.NotifyOn, "outputs": len(j.OutputFiles)}
	if len(v.Argv) > 0 {
		d["program"], d["arguments"] = v.Argv[0], len(v.Argv)-1
	}
	if j.NotebookPath.Valid {
		d["notebook"], d["parameters"] = j.NotebookPath.String, len(v.Params)
	}
	if j.ScheduleCron != "" {
		d["schedule"], d["tz"] = j.ScheduleCron, j.Tz
		if j.StartsOn.Valid {
			d["starts_on"] = j.StartsOn.Time.Format(time.DateOnly)
		}
		if j.EndsOn.Valid {
			d["ends_on"] = j.EndsOn.Time.Format(time.DateOnly)
		}
	}
	return d
}

func (s *Service) record(ctx context.Context, tx pgx.Tx, by audit.Actor, action string, j store.Job, d map[string]any) error {
	if s.Audit == nil {
		return nil
	}
	if d == nil {
		d = map[string]any{}
	}
	d["name"], d["igloo"], d["owner"] = j.Name, j.IglooID.String(), j.OwnerID.String()
	return s.Audit.Record(ctx, tx, audit.Event{Actor: by, Action: action, TargetType: "job", TargetID: j.ID.String(), Outcome: audit.Success, Details: d})
}

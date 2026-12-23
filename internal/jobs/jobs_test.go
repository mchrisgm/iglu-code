package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// values is a settings store for tests: JSON by key.
type values map[string]string

func (v values) Decode(key string, into any) error {
	raw, ok := v[key]
	if !ok {
		return errors.New("no setting " + key)
	}
	return json.Unmarshal([]byte(raw), into)
}

// agent records what it is asked; the rest is the mock's.
type agent struct {
	agentapi.Fake
	mu        sync.Mutex
	started   []agentapi.JobStart
	cancelled []string
	err       error
}

func (a *agent) StartJob(_ context.Context, j agentapi.JobStart) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.started = append(a.started, j)
	if a.err != nil {
		return a.err
	}
	return j.Check()
}

func (a *agent) CancelJob(_ context.Context, run string) error {
	a.cancelled = append(a.cancelled, run)
	return a.err
}

type fixture struct {
	pool   *pgxpool.Pool
	svc    *Service
	owner  string
	igloo  store.Igloo
	ents   map[string]json.RawMessage
	now    time.Time
	agent  *agent
	refuse error    // what Start answers
	full   bool     // Start waits for capacity
	did    []string // what was done to the igloo
	told   []Notice
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Parallel()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool, now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC), agent: &agent{}, ents: map[string]json.RawMessage{
		"jobs.jobs": json.RawMessage(`"scheduled"`), "jobs.max_concurrent_jobs": json.RawMessage(`2`),
		"jobs.max_job_runtime_hours": json.RawMessage(`4`), "jobs.max_schedules": json.RawMessage(`2`)}}
	f.owner = f.row(t, `INSERT INTO users (display_name) VALUES ('Alice') RETURNING id::text`)
	f.igloo.ID = f.newIgloo(t, "risk", "running")
	f.reload(t)
	f.svc = New(pool, values{"system.display_tz": `"Europe/London"`, "jobs.missed_run_grace_minutes": `60`, "jobs.log_retention_days": `30`}, f)
	f.svc.Now = func() time.Time { return f.now }
	f.svc.began = f.now
	f.svc.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) { return f.ents, nil }
	f.svc.Notify = func(_ context.Context, _ string, n Notice) { f.told = append(f.told, n) }
	return f
}

func (f *fixture) row(t *testing.T, sql string, args ...any) (id string) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) newIgloo(t *testing.T, name, status string) (id pgtype.UUID) {
	t.Helper()
	_ = id.Scan(f.row(t, `INSERT INTO igloos (owner_id, name, status, settings_json, last_active_at) VALUES ($1, $2, $3, '{"igloos.memory_mb": 4096}', $4) RETURNING id::text`,
		f.owner, name, status, f.now.Add(-time.Hour)))
	return id
}

func (f *fixture) reload(t *testing.T) store.Igloo {
	t.Helper()
	ig, err := store.New(f.pool).IglooByID(t.Context(), f.igloo.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.igloo = ig
	return ig
}

func (f *fixture) status(t *testing.T, status string) {
	t.Helper()
	f.exec(t, `UPDATE igloos SET status = $2, status_at = $3 WHERE id = $1`, f.igloo.ID, status, f.now)
	f.reload(t)
}

// The fixture is the igloos: each action moves the igloo at once.
func (f *fixture) Get(ctx context.Context, id string) (store.Igloo, error) {
	var uid pgtype.UUID
	_ = uid.Scan(id)
	return store.New(f.pool).IglooByID(ctx, uid)
}

func (f *fixture) act(ctx context.Context, did, id, status string) (store.Igloo, error) {
	f.did = append(f.did, did)
	_, err := f.pool.Exec(ctx, `UPDATE igloos SET status = $2, status_at = $3, wait_action = NULL, wait_since = NULL, wait_until = NULL, wait_reason = '', last_active_at = CASE WHEN $2 = 'running' THEN $3 ELSE last_active_at END WHERE id = $1`, id, status, f.now)
	if err != nil {
		return store.Igloo{}, err
	}
	return f.Get(ctx, id)
}

func (f *fixture) Start(ctx context.Context, id string, _ audit.Event) (store.Igloo, error) {
	if f.refuse != nil {
		return store.Igloo{}, f.refuse
	}
	if f.full {
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET wait_action = 'start', wait_reason = 'the cluster is full', wait_since = $2, wait_until = $2 WHERE id = $1`, id, f.now); err != nil {
			return store.Igloo{}, err
		}
		return f.Get(ctx, id)
	}
	return f.act(ctx, "start", id, "running")
}

func (f *fixture) CancelWait(ctx context.Context, id string, _ audit.Event) (store.Igloo, error) {
	ig, err := f.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	return f.act(ctx, "cancel wait", id, ig.Status)
}

func (f *fixture) Stop(ctx context.Context, id string, _ audit.Event) (store.Igloo, error) {
	return f.act(ctx, "stop", id, "stopped")
}

func (f *fixture) ParkAs(ctx context.Context, id, _ string, _ audit.Event) (store.Igloo, error) {
	return f.act(ctx, "park", id, "saved")
}

func (f *fixture) Finish(ctx context.Context, id string, fin igloos.Finish, _ audit.Event) (store.Igloo, error) {
	return f.act(ctx, "finish "+fin.Note, id, "saved")
}

func (f *fixture) AgentOf(store.Igloo) (igloos.Agent, error) { return f.agent, nil }

func code(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

var by = audit.Actor{UserID: "alice"}

func program(name string) Draft {
	return Draft{Name: name, Type: RunNow, Argv: []string{"python", "train.py"}, TimeoutMinutes: 60, Concurrency: "skip", AfterRun: "return_to_previous",
		NotifyOn: []string{"success", "failure"}, Enabled: true}
}

func scheduled(name, cron string) Draft {
	d := program(name)
	d.Type, d.Cron = Scheduled, cron
	return d
}

func (f *fixture) create(t *testing.T, d Draft) Job {
	t.Helper()
	j, err := f.svc.Create(t.Context(), by, f.igloo, d)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (f *fixture) start(t *testing.T, j Job) Run {
	t.Helper()
	r, err := f.svc.Start(t.Context(), by, j.Job, f.reload(t), "manual")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (f *fixture) pass(t *testing.T) {
	t.Helper()
	if err := f.svc.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) report(t *testing.T, r Run, e agentapi.JobEvent) {
	t.Helper()
	e.Run = r.ID.String()
	if err := f.svc.Report(t.Context(), f.igloo.ID.String(), e); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) want(t *testing.T, r Run, status, reason string) Run {
	t.Helper()
	now, _, _, err := f.svc.RunOf(t.Context(), r.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if now.Status != status || !strings.Contains(now.Reason, reason) {
		t.Fatalf("the run is %s (%q), want %s (%q)", now.Status, now.Reason, status, reason)
	}
	return now
}

func TestAJobIsHeldToThePoliciesAndToItsForm(t *testing.T) {
	f := newFixture(t)
	change := func(fn func(*Draft)) Draft {
		d := scheduled("nightly", "0 7 * * 1-5")
		fn(&d)
		return d
	}
	notebook := func(fn func(*Draft)) Draft {
		return change(func(d *Draft) {
			d.Type, d.Argv, d.Notebook = Notebook, nil, "/home/dev/work/reports/daily.ipynb"
			fn(d)
		})
	}
	for _, c := range []struct {
		name string
		d    Draft
		want string
	}{
		{"no name", change(func(d *Draft) { d.Name = "  " }), "name"},
		{"no kind", change(func(d *Draft) { d.Type = "shell" }), "type"},
		{"no program", change(func(d *Draft) { d.Argv = nil }), "command"},
		{"an option for a program", change(func(d *Draft) { d.Argv = []string{"-i"} }), "command"},
		{"a variable for a program", change(func(d *Draft) { d.Argv = []string{"A=b", "sh"} }), "command"},
		{"a folder outside work", change(func(d *Draft) { d.Workdir = "/etc" }), "command"},
		{"a folder that climbs out", change(func(d *Draft) { d.Workdir = "/home/dev/work/../.ssh" }), "command"},
		{"a variable over two lines", change(func(d *Draft) { d.Env = map[string]string{"A": "1\n2"} }), "command"},
		{"a variable's name", change(func(d *Draft) { d.Env = map[string]string{"A B": "1"} }), "command"},
		{"an output outside", change(func(d *Draft) { d.Outputs = []string{"../../.ssh/*"} }), "outputs"},
		{"an absolute output", change(func(d *Draft) { d.Outputs = []string{"/etc/*"} }), "outputs"},
		{"a broken pattern", change(func(d *Draft) { d.Outputs = []string{"[a"} }), "outputs"},
		{"no schedule", change(func(d *Draft) { d.Cron = "" }), "schedule"},
		{"a schedule on a job run by hand", change(func(d *Draft) { d.Type = RunNow }), "schedule"},
		{"not a schedule", change(func(d *Draft) { d.Cron = "every day" }), "schedule"},
		{"a schedule that is over", change(func(d *Draft) { d.Ends = date("2026-12-01") }), "schedule"},
		{"longer than allowed", change(func(d *Draft) { d.TimeoutMinutes = 241 }), "timeout"},
		{"an unknown after-run", change(func(d *Draft) { d.AfterRun = "delete" }), "options"},
		{"an unknown notice", change(func(d *Draft) { d.NotifyOn = []string{"always"} }), "options"},
		{"not a notebook", notebook(func(d *Draft) { d.Notebook = "/home/dev/work/a.py" }), "notebook"},
		{"a notebook outside work", notebook(func(d *Draft) { d.Notebook = "/home/dev/work/../x.ipynb" }), "notebook"},
		{"a parameter's name", notebook(func(d *Draft) { d.Params = map[string]any{"-f": "x"} }), "params"},
		{"a parameter that is a list", notebook(func(d *Draft) { d.Params = map[string]any{"a": []any{1}} }), "params"},
	} {
		if _, err := f.svc.Create(t.Context(), by, f.igloo, c.d); code(err) != c.want {
			t.Errorf("%s: got %v, want %s", c.name, err, c.want)
		}
	}

	j := f.create(t, scheduled("nightly", " 0  7 * * 1-5 "))
	if j.Workdir != "/home/dev/work" || j.Tz != "Europe/London" || j.ScheduleCron != "0 7 * * 1-5" || !j.NextRunAt.Time.Equal(time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("saved as %+v", j.Job)
	}
	if _, err := f.svc.Create(t.Context(), by, f.igloo, program("NIGHTLY")); code(err) != "name" {
		t.Errorf("the same name again: %v", err)
	}
	f.create(t, notebook(func(d *Draft) { d.Name = "report" }))
	if _, err := f.svc.Create(t.Context(), by, f.igloo, scheduled("third", "0 8 * * *")); code(err) != "max_schedules" {
		t.Errorf("a third schedule: %v", err)
	}
	// One switched off is kept and not counted, and one changed is not counted twice.
	off := scheduled("third", "0 8 * * *")
	off.Enabled = false
	if third := f.create(t, off); third.NextRunAt.Valid {
		t.Error("a job switched off is due")
	}
	if _, err := f.svc.Update(t.Context(), by, j.ID, f.igloo, scheduled("nightly", "0 6 * * *")); err != nil {
		t.Error(err)
	}

	for _, c := range []struct {
		name, ent, igloo string
		d                Draft
		want             string
	}{
		{"jobs off by policy", `"off"`, `{}`, program("x"), "not_allowed"},
		{"jobs off in the igloo", `"scheduled"`, `{"jobs.jobs": "off"}`, program("x"), "not_allowed"},
		{"schedules off in the igloo", `"scheduled"`, `{"jobs.jobs": "run_now"}`, scheduled("x", "0 8 * * *"), "not_allowed"},
		{"schedules off by policy", `"run_now"`, `{"jobs.jobs": "scheduled"}`, scheduled("x", "0 8 * * *"), "not_allowed"},
		{"run now with schedules off", `"run_now"`, `{}`, program("x"), ""},
	} {
		f.ents["jobs.jobs"] = json.RawMessage(c.ent)
		ig := f.igloo
		ig.SettingsJson = []byte(c.igloo)
		if _, err := f.svc.Create(t.Context(), by, ig, c.d); code(err) != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
}

// Spec §33: a policy of off hides jobs, until some are left to look at.
func TestJobsAreShownToWhoMayRunThemOrHasSome(t *testing.T) {
	f := newFixture(t)
	shown := func() bool {
		t.Helper()
		got, err := f.svc.Shown(t.Context(), f.owner)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !shown() {
		t.Error("not shown to someone who may run jobs")
	}
	f.ents["jobs.jobs"] = json.RawMessage(`"off"`)
	if shown() {
		t.Error("shown to someone with no jobs whose policies turn them off")
	}
	f.exec(t, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, tz, timeout_minutes) VALUES ($1, $2, 'old', 'run_now', '["true"]', '/home/dev/work', 'UTC', 5)`, f.igloo.ID, f.owner)
	if !shown() {
		t.Error("the jobs someone has from before are hidden")
	}
}

func TestRunNowRecordsHowTheProgramEnded(t *testing.T) {
	f := newFixture(t)
	d := program("train")
	d.Env, d.Outputs = map[string]string{"DESK": "rates"}, []string{"out/*.csv"}
	j := f.create(t, d)
	r := f.start(t, j)
	f.want(t, r, "queued", "")
	if _, err := f.svc.Start(t.Context(), by, j.Job, f.igloo, "manual"); code(err) != "running" {
		t.Errorf("a second run while one goes: %v", err)
	}
	f.pass(t)
	f.want(t, r, "running", "")
	if len(f.agent.started) != 1 {
		t.Fatalf("the agent was asked %d times", len(f.agent.started))
	}
	sent := f.agent.started[0]
	if !slices.Equal(sent.Argv, d.Argv) || sent.Workdir != "/home/dev/work" || sent.Env["DESK"] != "rates" || sent.TimeoutSeconds != 3600 ||
		sent.MemoryBytes != (4096<<20)/10*9 || sent.ID != r.ID.String() || sent.KeepLogDays != 30 || !slices.Equal(sent.Outputs, d.Outputs) {
		t.Errorf("sent %+v", sent)
	}
	f.now = f.now.Add(20 * time.Second)
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobHeartbeat})
	if err := f.svc.Report(t.Context(), f.newIgloo(t, "other", "running").String(), agentapi.JobEvent{Run: r.ID.String(), Event: agentapi.JobEnded, Result: "succeeded"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("another igloo ended the run: %v", err)
	}
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "failed", ExitCode: new(3), Outputs: []agentapi.JobFile{{Path: "out/a.csv", Bytes: 12}}})
	got := f.want(t, r, "failed", "exit code 3")
	if got.ExitCode.Int32 != 3 || len(got.Outputs) != 1 || got.LogRef != "/home/dev/.iglu/jobs/"+r.ID.String()+".log" {
		t.Errorf("recorded %+v", got)
	}
	if len(f.told) != 1 || f.told[0].Title != "train failed" || f.told[0].Kind != NoticeFailed {
		t.Errorf("told %+v", f.told)
	}
	// The same end again changes nothing, and a run that is over is told so.
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.want(t, r, "failed", "")
	if err := f.svc.Report(t.Context(), f.igloo.ID.String(), agentapi.JobEvent{Run: r.ID.String(), Event: agentapi.JobHeartbeat}); !errors.Is(err, ErrOver) {
		t.Errorf("a beat after the end: %v", err)
	}
	f.pass(t)
	if len(f.did) != 0 {
		t.Errorf("an igloo that was running was touched: %v", f.did)
	}
	if ig := f.reload(t); !ig.LastActiveAt.Time.Equal(f.now) {
		t.Errorf("the job's end is not the igloo's last use: %v", ig.LastActiveAt.Time)
	}
}

func TestASavedIglooIsStartedForAJobAndSavedAgain(t *testing.T) {
	for _, c := range []struct {
		name, was, after string
		used             bool
		want             []string
	}{
		{"saved", "saved", "return_to_previous", false, []string{"start", "park"}},
		{"stopped", "stopped", "return_to_previous", false, []string{"start", "stop"}},
		{"kept running", "saved", "keep_running", false, []string{"start"}},
		{"someone opened it meanwhile", "saved", "return_to_previous", true, []string{"start"}},
		{"always saved after", "running", "save_and_stop", true, []string{"park"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.status(t, c.was)
			d := scheduled("nightly", "30 9 * * *")
			d.AfterRun = c.after
			j := f.create(t, d)
			f.pass(t)
			if runs, _ := f.svc.History(t.Context(), j.ID); len(runs) != 0 {
				t.Fatalf("it ran before it was due: %+v", runs)
			}
			f.now = f.now.Add(30*time.Minute + 5*time.Second)
			f.pass(t) // enqueues it and starts the igloo
			runs, err := f.svc.History(t.Context(), j.ID)
			if err != nil || len(runs) != 1 || runs[0].Trigger != "schedule" || !runs[0].DueAt.Time.Equal(time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)) {
				t.Fatalf("runs %+v, %v", runs, err)
			}
			f.pass(t) // the igloo runs: the job starts
			f.want(t, runs[0], "running", "")
			f.now = f.now.Add(10 * time.Minute)
			if c.used {
				f.exec(t, `UPDATE igloos SET last_active_at = $2 WHERE id = $1`, f.igloo.ID, f.now)
			}
			f.report(t, runs[0], agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
			f.pass(t)
			f.pass(t)
			if !slices.Equal(f.did, c.want) {
				t.Errorf("did %v, want %v", f.did, c.want)
			}
			if got, _, _, _ := f.svc.Get(t.Context(), j.ID.String()); !got.NextRunAt.Time.Equal(time.Date(2026, 12, 23, 9, 30, 0, 0, time.UTC)) {
				t.Errorf("next is %v", got.NextRunAt.Time)
			}
		})
	}
}

// Two jobs overlap in an igloo that was saved: it is saved again only when
// the last has ended.
func TestTheLastRunDecidesWhatHappensToTheIgloo(t *testing.T) {
	f := newFixture(t)
	f.status(t, "saved")
	a, b := f.create(t, program("a")), f.create(t, program("b"))
	ra := f.start(t, a)
	f.pass(t)
	f.pass(t)
	f.now = f.now.Add(time.Minute)
	rb := f.start(t, b)
	f.pass(t)
	f.want(t, rb, "running", "")
	f.report(t, ra, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	if !slices.Equal(f.did, []string{"start"}) {
		t.Fatalf("with a job still going: %v", f.did)
	}
	f.report(t, rb, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	if !slices.Equal(f.did, []string{"start", "park"}) {
		t.Errorf("did %v", f.did)
	}
}

func TestAMissedRunRunsOnceWithinTheGraceAndIsSkippedAfterIt(t *testing.T) {
	f := newFixture(t)
	j := f.create(t, scheduled("quarterly", "*/15 * * * *"))
	f.now = f.now.Add(50 * time.Minute) // Iglu was down at 09:15, 09:30 and 09:45
	f.pass(t)
	runs, _ := f.svc.History(t.Context(), j.ID)
	if len(runs) != 1 || runs[0].Status != "running" || !runs[0].DueAt.Time.Equal(f.now.Add(-5*time.Minute)) {
		t.Fatalf("runs %+v", runs)
	}
	f.report(t, runs[0], agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	d := scheduled("daily", "0 10 * * *")
	day := f.create(t, d)
	f.now = f.now.Add(3 * time.Hour)
	f.pass(t)
	runs, _ = f.svc.History(t.Context(), day.ID)
	if len(runs) != 1 || runs[0].Status != "skipped" || !strings.Contains(runs[0].Reason, "not running when it was due") {
		t.Fatalf("runs %+v", runs)
	}
	if n := f.told[len(f.told)-1]; n.Title != "daily did not run" || n.Once == "" {
		t.Errorf("told %+v", n)
	}
}

func TestARunWhileOneGoesIsSkippedOrQueued(t *testing.T) {
	f := newFixture(t)
	skip, queue := scheduled("skips", "*/15 * * * *"), scheduled("queues", "*/15 * * * *")
	queue.Concurrency = "queue"
	s, q := f.create(t, skip), f.create(t, queue)
	f.now = f.now.Add(15 * time.Minute)
	f.pass(t)
	f.now = f.now.Add(15 * time.Minute)
	first, _ := f.svc.History(t.Context(), s.ID)
	firstQueued, _ := f.svc.History(t.Context(), q.ID)
	f.report(t, first[0], agentapi.JobEvent{Event: agentapi.JobHeartbeat})
	f.report(t, firstQueued[0], agentapi.JobEvent{Event: agentapi.JobHeartbeat})
	f.pass(t)
	runs, _ := f.svc.History(t.Context(), s.ID)
	// What is going comes first, however often it was skipped since.
	if len(runs) != 2 || runs[1].Status != "skipped" || runs[1].Reason != "skips was still running." || runs[0].Status != "running" {
		t.Errorf("skip: %+v", runs)
	}
	all, _, err := f.svc.Of(t.Context(), f.igloo)
	if err != nil || len(all) != 2 || all[0].Last.Status != "running" || all[1].Last.Status != "running" {
		t.Errorf("the igloo's jobs: %+v, %v", all, err)
	}
	runs, _ = f.svc.History(t.Context(), q.ID)
	if len(runs) != 2 || runs[0].Status != "queued" || !strings.Contains(runs[0].Reason, "run before it") {
		t.Fatalf("queue: %+v", runs)
	}
	f.report(t, runs[1], agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	f.want(t, runs[0], "running", "")
}

func TestOnlySoManyOfAPersonsJobsRunAtOnce(t *testing.T) {
	f := newFixture(t)
	f.ents["jobs.max_concurrent_jobs"] = json.RawMessage(`1`)
	a, b := f.start(t, f.create(t, program("a"))), f.start(t, f.create(t, program("b")))
	f.pass(t)
	f.want(t, a, "running", "")
	f.want(t, b, "queued", "allow 1 at once")
	f.report(t, a, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "timed_out"})
	f.want(t, a, "timed_out", "60 minutes")
	f.pass(t)
	f.want(t, b, "running", "")
}

func TestARunWaitsForCapacityAndIsSkippedWhenNoneComes(t *testing.T) {
	f := newFixture(t)
	f.status(t, "saved")
	f.full = true
	j := f.create(t, program("a"))
	r := f.start(t, j)
	f.pass(t)
	f.want(t, r, "queued", "the cluster is full")
	f.pass(t)
	f.want(t, r, "queued", "the cluster is full")
	f.exec(t, `UPDATE igloos SET wait_action = NULL, wait_since = NULL, wait_until = NULL, wait_reason = '', error = 'Waited too long for capacity.' WHERE id = $1`, f.igloo.ID) // the queue's timeout
	f.pass(t)
	f.want(t, r, "skipped", "Waited too long for capacity.")
	// Cancelled while it waits, the igloo leaves the queue too.
	r = f.start(t, j)
	f.pass(t)
	if _, err := f.svc.Cancel(t.Context(), by, r.ID.String(), ""); err != nil {
		t.Fatal(err)
	}
	f.want(t, r, "cancelled", "")
	if !slices.Equal(f.did, []string{"cancel wait"}) {
		t.Errorf("did %v", f.did)
	}
	// So does one whose run Iglu ends itself, once no other run needs it.
	r, b := f.start(t, j), f.start(t, f.create(t, program("b")))
	f.pass(t)
	f.want(t, b, "queued", "the cluster is full")
	if _, err := f.svc.Cancel(t.Context(), by, r.ID.String(), ""); err != nil {
		t.Fatal(err)
	}
	if len(f.did) != 1 {
		t.Errorf("with another run waiting for the igloo: %v", f.did)
	}
	f.ents["jobs.jobs"] = json.RawMessage(`"off"`)
	f.pass(t)
	f.want(t, b, "skipped", "policies")
	if !slices.Equal(f.did, []string{"cancel wait", "cancel wait"}) {
		t.Errorf("did %v", f.did)
	}
}

// Someone's own start is theirs: a run that waits along with it neither
// takes it back nor stops the igloo after.
func TestAnIglooSomeoneStartsIsTheirs(t *testing.T) {
	f := newFixture(t)
	f.status(t, "saved")
	f.full = true
	if _, err := f.Start(t.Context(), f.igloo.ID.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	a, b := f.create(t, program("a")), f.create(t, program("b"))
	r := f.start(t, a)
	f.pass(t)
	f.want(t, r, "queued", "the cluster is full")
	if _, err := f.svc.Cancel(t.Context(), by, r.ID.String(), ""); err != nil || len(f.did) != 0 {
		t.Fatalf("cancelling the run: %v, %v", f.did, err)
	}
	r = f.start(t, b)
	f.pass(t)
	if _, err := f.act(t.Context(), "admitted", f.igloo.ID.String(), "running"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Minute)
	f.pass(t)
	f.want(t, r, "running", "")
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	if !slices.Equal(f.did, []string{"admitted"}) {
		t.Errorf("did %v", f.did)
	}
}

// A run due while the igloo is being saved finds it saved, and leaves it so.
func TestAnIglooOnItsWayToSavedIsSavedAgain(t *testing.T) {
	f := newFixture(t)
	f.status(t, "saving")
	r := f.start(t, f.create(t, program("a")))
	f.pass(t)
	f.status(t, "saved")
	f.pass(t)
	f.pass(t)
	f.want(t, r, "running", "")
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	if !slices.Equal(f.did, []string{"start", "park"}) {
		t.Errorf("did %v", f.did)
	}
}

// Quarantine cuts the network first and freezes the jobs after: a run whose
// answer was lost is not sent again in between.
func TestNothingIsSentToAnIglooWhoseNetworkIsCut(t *testing.T) {
	f := newFixture(t)
	r := f.start(t, f.create(t, program("a")))
	f.agent.err = errors.New("no route")
	f.pass(t)
	f.want(t, r, "starting", "")
	f.agent.err = nil
	f.exec(t, `UPDATE igloos SET network_cut_at = now() WHERE id = $1`, f.igloo.ID)
	f.pass(t)
	if len(f.agent.started) != 1 {
		t.Errorf("it was sent %d times", len(f.agent.started))
	}
}

func TestALegalHoldKeepsTheLogsInAllItsOwnersIgloos(t *testing.T) {
	f := newFixture(t)
	other := f.newIgloo(t, "held", "stopped")
	r := f.start(t, f.create(t, program("a")))
	f.pass(t)
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.exec(t, `UPDATE igloos SET legal_hold = true WHERE id = $1`, other)
	f.start(t, f.create(t, program("b")))
	f.pass(t)
	if got := f.agent.started; len(got) != 2 || got[0].KeepLogDays != 30 || got[1].KeepLogDays != 0 {
		t.Errorf("sent %+v", got)
	}
}

func TestWhatKeepsAnIglooStoppedSkipsItsJobs(t *testing.T) {
	for _, c := range []struct {
		name, want string
		given      func(*testing.T, *fixture)
		reason     string
	}{
		{"under review", "skipped", func(t *testing.T, f *fixture) { f.status(t, "quarantined") }, "under review"},
		{"archived", "skipped", func(t *testing.T, f *fixture) { f.status(t, "archived") }, "is archived"},
		{"in error", "skipped", func(t *testing.T, f *fixture) { f.status(t, "error") }, "error"},
		{"a rule keeps it stopped", "skipped", func(t *testing.T, f *fixture) {
			f.status(t, "saved")
			f.refuse = &igloos.Refusal{Code: "template_blocked", Message: "This igloo's template version is blocked."}
		}, "blocked"},
		{"frozen", "skipped", func(_ *testing.T, f *fixture) {
			f.svc.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "maintenance", nil }
		}, "maintenance"},
		{"budget used up", "skipped", func(t *testing.T, f *fixture) {
			f.svc.Budget = func(_ context.Context, owner, group pgtype.UUID) (string, error) {
				if owner != f.igloo.OwnerID || group != f.igloo.BillingGroupID {
					t.Errorf("asked about %s and %s", owner, group)
				}
				return "Your team's budget for December is used up.", nil
			}
		}, "budget for December"},
		{"policy off", "skipped", func(_ *testing.T, f *fixture) { f.ents["jobs.jobs"] = json.RawMessage(`"off"`) }, "policies"},
		{"suspended", "skipped", func(t *testing.T, f *fixture) {
			f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual'`)
		}, "suspended"},
		{"being quarantined", "skipped", func(t *testing.T, f *fixture) {
			f.exec(t, `UPDATE igloos SET network_cut_at = now() WHERE id = $1`, f.igloo.ID)
		}, "network was cut"},
		{"busy", "queued", func(t *testing.T, f *fixture) { f.status(t, "stopping") }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			r := f.start(t, f.create(t, program("a")))
			c.given(t, f)
			f.pass(t)
			f.want(t, r, c.want, c.reason)
			if len(f.agent.started) > 0 {
				t.Error("it was sent to the igloo")
			}
		})
	}
}

func TestARunningJobIsCutShort(t *testing.T) {
	for _, c := range []struct {
		name, want, reason string
		given              func(*testing.T, *fixture)
		asked              bool
	}{
		{"its owner is suspended", "cancelled", "suspended", func(t *testing.T, f *fixture) {
			f.exec(t, `UPDATE users SET status = 'suspended', suspended_reason = 'manual'`)
		}, true},
		{"its igloo is quarantined", "cancelled", "under review", func(t *testing.T, f *fixture) { f.status(t, "quarantined") }, false}, // frozen as evidence, not stopped
		{"its igloo stops", "failed", "stopped before", func(t *testing.T, f *fixture) { f.status(t, "stopped") }, false},
		{"it is not heard of", "failed", "10 minutes", func(_ *testing.T, f *fixture) { f.now = f.now.Add(11 * time.Minute) }, true},
		{"a policy change does not", "running", "", func(_ *testing.T, f *fixture) { f.ents["jobs.jobs"] = json.RawMessage(`"off"`) }, false},
		{"an autosave does not", "running", "", func(t *testing.T, f *fixture) { f.status(t, "saving") }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			r := f.start(t, f.create(t, program("a")))
			f.pass(t)
			f.want(t, r, "running", "")
			c.given(t, f)
			f.pass(t)
			f.want(t, r, c.want, c.reason)
			if (len(f.agent.cancelled) > 0) != c.asked {
				t.Errorf("the agent was asked to stop %v", f.agent.cancelled)
			}
		})
	}
	t.Run("a server just started waits to hear", func(t *testing.T) {
		f := newFixture(t)
		r := f.start(t, f.create(t, program("a")))
		f.pass(t)
		f.now = f.now.Add(time.Hour)
		f.svc.began = f.now
		f.pass(t)
		f.want(t, r, "running", "")
	})
}

func TestAnAgentThatDoesNotAnswerIsAskedAgain(t *testing.T) {
	f := newFixture(t)
	r := f.start(t, f.create(t, program("a")))
	f.agent.err = errors.New("no route")
	f.pass(t)
	f.want(t, r, "starting", "")
	f.agent.err = nil
	f.now = f.now.Add(time.Minute)
	f.pass(t)
	f.want(t, r, "running", "")
	// Cancelled while the igloo is out of reach, it is over for Iglu, and its
	// next report is told so.
	f.agent.err = errors.New("no route")
	if got, err := f.svc.Cancel(t.Context(), by, r.ID.String(), ""); err != nil || got.Status != "cancelled" {
		t.Errorf("cancel: %s, %v", got.Status, err)
	}
	if err := f.svc.Report(t.Context(), f.igloo.ID.String(), agentapi.JobEvent{Run: r.ID.String(), Event: agentapi.JobHeartbeat}); !errors.Is(err, ErrOver) {
		t.Errorf("its next report: %v", err)
	}
	if _, err := f.svc.Cancel(t.Context(), by, r.ID.String(), ""); code(err) != "ended" {
		t.Errorf("cancelled again: %v", err)
	}
	r = f.start(t, f.create(t, program("b")))
	f.agent.err = errors.New("no route")
	f.pass(t)
	f.now = f.now.Add(11 * time.Minute)
	f.pass(t)
	f.want(t, r, "failed", "did not answer")
	r = f.start(t, f.create(t, program("c")))
	f.agent.err = &agentapi.Refused{Status: 400, Message: "no"}
	f.pass(t)
	f.want(t, r, "failed", "did not take the job: no")
}

func TestFinishWaitsForTheJobsWhenAsked(t *testing.T) {
	f := newFixture(t)
	r := f.start(t, f.create(t, program("a")))
	often := f.create(t, scheduled("often", "*/5 * * * *"))
	f.pass(t)
	f.exec(t, `UPDATE igloos SET finish_after_jobs = '{"note": "end of day", "keep": 3, "by": "x"}' WHERE id = $1`, f.igloo.ID)
	f.now = f.now.Add(5 * time.Minute)
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobHeartbeat})
	f.pass(t)
	if len(f.did) != 0 {
		t.Fatalf("with a job going: %v", f.did)
	}
	// A schedule does not put the Finish off for ever.
	if runs, _ := f.svc.History(t.Context(), often.ID); len(runs) != 1 || runs[0].Status != "skipped" || !strings.Contains(runs[0].Reason, "to be finished") {
		t.Errorf("runs due meanwhile: %+v", runs)
	}
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "succeeded", ExitCode: new(0)})
	f.pass(t)
	f.pass(t)
	if !slices.Equal(f.did, []string{"finish end of day"}) || f.reload(t).FinishAfterJobs != nil {
		t.Errorf("did %v, still to do %s", f.did, f.igloo.FinishAfterJobs)
	}
}

func TestANotebookRunsWithPapermill(t *testing.T) {
	f := newFixture(t)
	d := Draft{Name: "report", Type: Notebook, Notebook: "/home/dev/work/reports/daily [v2].ipynb", TimeoutMinutes: 30, Concurrency: "skip", AfterRun: "keep_running", Enabled: true,
		Params: map[string]any{"desk": "1", "rows": json.Number("500"), "full": true, "rate": 0.25}, Outputs: []string{"*.csv"}}
	j := f.create(t, d)
	if j.Workdir != "/home/dev/work/reports" || j.Params["rows"] != json.Number("500") {
		t.Errorf("saved as %+v", j)
	}
	r := f.start(t, j)
	f.exec(t, `UPDATE job_runs SET queued_at = '2026-12-22T09:00:00Z'`)
	f.pass(t)
	want := []string{"papermill", "/home/dev/work/reports/daily [v2].ipynb", "/home/dev/work/reports/daily [v2]-20261222-090000.ipynb", "--cwd", "/home/dev/work/reports",
		"--log-output", "--no-progress-bar", "-r", "desk", "1", "-p", "full", "True", "-p", "rate", "0.25", "-p", "rows", "500"}
	sent := f.agent.started[0]
	if !slices.Equal(sent.Argv, want) {
		t.Errorf("ran %q", sent.Argv)
	}
	if !slices.Equal(sent.Outputs, []string{`daily \[v2]-20261222-090000.ipynb`, "*.csv"}) {
		t.Errorf("lists %q", sent.Outputs)
	}
	f.report(t, r, agentapi.JobEvent{Event: agentapi.JobEnded, Result: "failed", ExitCode: new(127)})
	f.want(t, r, "failed", "Papermill is not installed")
	// Its own output takes one of the patterns an igloo accepts, and must fit one.
	d.Name, d.Outputs = "wide", slices.Repeat([]string{"*.csv"}, 20)
	if _, err := f.svc.Create(t.Context(), by, f.igloo, d); code(err) != "outputs" {
		t.Errorf("20 patterns: %v", err)
	}
	d.Name, d.Outputs = "wide", d.Outputs[:19]
	f.start(t, f.create(t, d))
	f.pass(t)
	if sent := f.agent.started[len(f.agent.started)-1]; len(sent.Outputs) != 20 || sent.Check() != nil {
		t.Errorf("19 patterns: %d sent, %v", len(sent.Outputs), sent.Check())
	}
	d.Name, d.Workdir, d.Notebook = "deep", agentapi.JobWork, agentapi.JobWork+"/"+strings.Repeat("a/", 60)+strings.Repeat("b", 120)+".ipynb"
	if _, err := f.svc.Create(t.Context(), by, f.igloo, d); code(err) != "notebook" {
		t.Errorf("a path too long to list: %v", err)
	}
}

func TestAJobWithARunGoingIsNotDeleted(t *testing.T) {
	f := newFixture(t)
	j := f.create(t, program("a"))
	r := f.start(t, j)
	if err := f.svc.Delete(t.Context(), by, j.ID, f.igloo.OwnerID); code(err) != "running" {
		t.Errorf("deleted with a run going: %v", err)
	}
	if err := f.svc.CancelAll(t.Context(), by, f.igloo.ID, "Cancelled to finish the igloo."); err != nil {
		t.Fatal(err)
	}
	f.want(t, r, "cancelled", "to finish")
	if err := f.svc.Delete(t.Context(), by, j.ID, f.igloo.OwnerID); err != nil {
		t.Error(err)
	}
}

func TestALegalHoldKeepsItsOwnersJobs(t *testing.T) {
	f := newFixture(t)
	j := f.create(t, program("a"))
	held := f.newIgloo(t, "held", "stopped")
	f.exec(t, `UPDATE igloos SET legal_hold = true WHERE id = $1`, held)
	if err := f.svc.Delete(t.Context(), by, j.ID, f.igloo.OwnerID); code(err) != "legal_hold" {
		t.Errorf("deleted while its owner has an igloo on hold: %v", err)
	}
	f.exec(t, `UPDATE igloos SET legal_hold = false WHERE id = $1`, held)
	if err := f.svc.Delete(t.Context(), by, j.ID, f.igloo.OwnerID); err != nil {
		t.Error(err)
	}
}

func TestOldRunsAreForgottenUnlessTheirOwnerIsOnLegalHold(t *testing.T) {
	f := newFixture(t)
	r := f.start(t, f.create(t, program("train")))
	f.exec(t, `UPDATE job_runs SET status = 'succeeded', ended_at = $2, settled_at = $2 WHERE id = $1`, r.ID, f.now.AddDate(0, 0, -31))
	left := func() (n int) {
		if err := f.svc.Prune(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM job_runs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	f.exec(t, `UPDATE igloos SET legal_hold = true WHERE id = $1`, f.igloo.ID)
	if left() != 1 {
		t.Error("a run on legal hold is gone")
	}
	f.exec(t, `UPDATE igloos SET legal_hold = false WHERE id = $1`, f.igloo.ID)
	if left() != 0 {
		t.Error("a run older than its retention is kept")
	}
}

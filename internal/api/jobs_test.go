package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
)

// jobIglooOf is Bob's running igloo with downloads at level, on a mock agent
// that runs jobs, in a server that keeps them.
func jobIglooOf(t *testing.T, s *Server, pool *pgxpool.Pool, level string) string {
	t.Helper()
	id, _ := downloadIgloo(t, s, pool, level, approvalRules)
	svc := jobs.New(pool, s.settings, s.igloos)
	svc.Audit = s.audit
	svc.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		return map[string]json.RawMessage{"jobs.jobs": json.RawMessage(`"scheduled"`), "jobs.max_concurrent_jobs": json.RawMessage(`2`),
			"jobs.max_job_runtime_hours": json.RawMessage(`2`), "jobs.max_schedules": json.RawMessage(`1`)}, nil
	}
	fake := agentapi.Fake{Jobs: &agentapi.FakeJobs{Report: func(e agentapi.JobEvent) error { return svc.Report(context.Background(), id, e) }}}
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return fake }
	s.jobs = svc
	return id
}

// runTo passes over the jobs until the newest run of job is status.
func runTo(t *testing.T, s *Server, job, status string, who *http.Cookie) JobRun {
	t.Helper()
	var last JobRun
	for range 200 {
		if err := s.jobs.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		last = decode[struct{ Runs []JobRun }](t, call(s, http.MethodGet, "/api/jobs/"+job+"/runs", who)).Runs[0]
		if last.Status == JobRunStatus(status) {
			return last
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("the run is %s (%s), want %s", last.Status, last.Reason, status)
	return last
}

func TestAPersonKeepsAndRunsJobsInTheirIgloo(t *testing.T) {
	s, pool := authServer(t)
	bob, dave := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "dave")
	id := jobIglooOf(t, s, pool, "on")
	base := "/api/igloos/" + id + "/jobs"

	got := decode[ListIglooJobs200JSONResponse](t, call(s, http.MethodGet, base, bob))
	if got.Jobs == nil || len(got.Jobs) != 0 || got.Limits.Jobs != "scheduled" || got.Limits.MaxHours != 2 || got.Limits.MaxSchedules != 1 {
		t.Fatalf("no jobs yet: %+v", got)
	}
	const draft = `{"name":"Report","type":"scheduled","argv":["python","report.py"],"cron":"0 2 * * *","tz":"Europe/London","timeout_minutes":30,
		"env":{"IGLU_MOCK_SECONDS":"0"},"output_files":["results/*.csv"]}`
	for _, c := range []struct {
		name, body string
		who        *http.Cookie
		want       int
		code       string
	}{
		{"someone else", draft, dave, http.StatusNotFound, "not_found"},
		{"a shell line's folder", strings.Replace(draft, `"argv"`, `"workdir":"/etc","argv"`, 1), bob, http.StatusConflict, "command"},
		{"a broken schedule", strings.Replace(draft, "0 2 * * *", "@daily", 1), bob, http.StatusConflict, "schedule"},
		{"longer than allowed", strings.Replace(draft, "30,", "121,", 1), bob, http.StatusConflict, "timeout"},
	} {
		rec := send(s, http.MethodPost, base, c.body, c.who)
		if e := decode[Error](t, rec); rec.Code != c.want || e.Error != c.code {
			t.Errorf("%s = %d %s, want %d %s", c.name, rec.Code, rec.Body, c.want, c.code)
		}
	}
	rec := send(s, http.MethodPost, base, draft, bob)
	job := decode[Job](t, rec)
	if rec.Code != http.StatusCreated || job.NextRunAt == nil || job.AfterRun != "return_to_previous" || job.NotifyOn[0] != "failure" || !job.Enabled {
		t.Fatalf("created = %d %s", rec.Code, rec.Body)
	}
	one := "/api/jobs/" + job.Id.String()
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, one, ""}, {http.MethodPatch, one, draft}, {http.MethodDelete, one, ""}, {http.MethodPost, one + "/run", ""},
		{http.MethodPost, one + "/cancel", "{}"}, {http.MethodGet, one + "/runs", ""}, {http.MethodGet, "/api/igloos/" + id + "/notebooks", ""},
	} {
		if rec := send(s, c.method, c.path, c.body, dave); rec.Code != http.StatusNotFound {
			t.Errorf("%s %s by someone else = %d %s", c.method, c.path, rec.Code, rec.Body)
		}
		if rec := send(s, c.method, c.path, c.body); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out = %d", c.method, c.path, rec.Code)
		}
	}

	if rec := send(s, http.MethodPost, one+"/run", "", bob); rec.Code != http.StatusAccepted || decode[JobRun](t, rec).Status != "queued" {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, one+"/run", "", bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "running" {
		t.Errorf("run again while it runs = %d %s", rec.Code, rec.Body)
	}
	run := runTo(t, s, job.Id.String(), "succeeded", bob)
	if run.ExitCode == nil || *run.ExitCode != 0 || len(run.Outputs) != 1 || run.Outputs[0].Path != "results/summary.csv" || run.Trigger != "manual" {
		t.Errorf("the run %+v", run)
	}
	log := "/api/job-runs/" + run.Id.String() + "/log"
	if rec := call(s, http.MethodGet, log, bob); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "$ python report.py") ||
		rec.Header().Get("Content-Type") != "text/plain; charset=utf-8" || rec.Header().Get("Content-Disposition") != "" {
		t.Errorf("log = %d %q %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := call(s, http.MethodGet, log+"?download=true", bob); rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Disposition"), "job-"+run.Id.String()+".log") {
		t.Errorf("saved log = %d %q", rec.Code, rec.Header())
	}
	if rec := call(s, http.MethodGet, log+"/stream", bob); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" || !strings.Contains(rec.Body.String(), "Done") {
		t.Errorf("followed log = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{log, log + "/stream"} {
		if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusNotFound {
			t.Errorf("%s for someone else = %d", path, rec.Code)
		}
	}
	mine := decode[ListMyJobs200JSONResponse](t, call(s, http.MethodGet, "/api/jobs", bob))
	if len(mine.Jobs) != 1 || mine.Jobs[0].IglooName == nil || *mine.Jobs[0].IglooName != "bobs-on" || mine.Jobs[0].LastRun == nil || mine.Jobs[0].LastRun.Status != "succeeded" {
		t.Errorf("my jobs %+v", mine)
	}
	if other := decode[ListMyJobs200JSONResponse](t, call(s, http.MethodGet, "/api/jobs", dave)); len(other.Jobs) != 0 {
		t.Errorf("someone else's jobs %+v", other)
	}

	if rec := send(s, http.MethodPatch, one, strings.Replace(draft, `"Report"`, `"Report","enabled":false`, 1), bob); rec.Code != http.StatusOK || decode[Job](t, rec).NextRunAt != nil {
		t.Errorf("switched off = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, one, "", bob); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, one, bob); rec.Code != http.StatusNotFound {
		t.Errorf("after the delete = %d", rec.Code)
	}
}

func TestAJobsLogIsOnlySavedWhereFilesMayLeave(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "approval")
	job := decode[Job](t, send(s, http.MethodPost, "/api/igloos/"+id+"/jobs", `{"name":"Load","type":"run_now","argv":["python"],"timeout_minutes":5,"env":{"IGLU_MOCK_EXIT":"3","IGLU_MOCK_SECONDS":"0"}}`, bob))
	if rec := send(s, http.MethodPost, "/api/jobs/"+job.Id.String()+"/run", "", bob); rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	run := runTo(t, s, job.Id.String(), "failed", bob)
	if run.ExitCode == nil || *run.ExitCode != 3 {
		t.Errorf("exit code %v", run.ExitCode)
	}
	log := "/api/job-runs/" + run.Id.String() + "/log"
	if rec := call(s, http.MethodGet, log, bob); rec.Code != http.StatusOK {
		t.Errorf("read = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, log+"?download=true", bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "download_off" {
		t.Errorf("save = %d %s", rec.Code, rec.Body)
	}
}

func TestAnAdminCancelsAJobButDoesNotRunOrReadIt(t *testing.T) {
	s, pool := authServer(t)
	bob, harry := signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "harry")
	id := jobIglooOf(t, s, pool, "on")
	job := decode[Job](t, send(s, http.MethodPost, "/api/igloos/"+id+"/jobs", `{"name":"Train","type":"run_now","argv":["python"],"timeout_minutes":5,"env":{"IGLU_MOCK_SECONDS":"120"}}`, bob))
	one := "/api/jobs/" + job.Id.String()
	if rec := send(s, http.MethodPost, one+"/run", "", bob); rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	run := runTo(t, s, job.Id.String(), "running", bob)
	if ig := decode[Igloo](t, call(s, http.MethodGet, "/api/igloos/"+id, bob)); ig.JobsRunning == nil || *ig.JobsRunning != 1 {
		t.Errorf("the card counts %v jobs", ig.JobsRunning)
	}
	if rec := call(s, http.MethodGet, one, harry); rec.Code != http.StatusOK {
		t.Errorf("an admin looks = %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{one + "/run"} {
		if rec := send(s, http.MethodPost, path, "", harry); rec.Code != http.StatusNotFound {
			t.Errorf("an admin's %s = %d", path, rec.Code)
		}
	}
	if rec := call(s, http.MethodGet, "/api/job-runs/"+run.Id.String()+"/log", harry); rec.Code != http.StatusNotFound {
		t.Errorf("an admin reads the output = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, one+"/cancel", "{}", harry); decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, one+"/cancel", `{"run":"00000000-0000-4000-8000-000000000001"}`, harry); rec.Code != http.StatusNotFound {
		t.Errorf("a run of another job = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, one+"/cancel", "{}", harry)
	if got := decode[struct{ Runs []JobRun }](t, rec); rec.Code != http.StatusOK || got.Runs[0].Status != "cancelled" {
		t.Errorf("cancel = %d %s", rec.Code, rec.Body)
	}
}

func TestFinishAsksWhatToDoWithRunningJobs(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "on")
	job := decode[Job](t, send(s, http.MethodPost, "/api/igloos/"+id+"/jobs", `{"name":"Train","type":"run_now","argv":["python"],"timeout_minutes":5,"env":{"IGLU_MOCK_SECONDS":"120"}}`, bob))
	if rec := send(s, http.MethodPost, "/api/jobs/"+job.Id.String()+"/run", "", bob); rec.Code != http.StatusAccepted {
		t.Fatalf("run = %d %s", rec.Code, rec.Body)
	}
	runTo(t, s, job.Id.String(), "running", bob)
	finish := "/api/igloos/" + id + "/finish"
	rec := send(s, http.MethodPost, finish, `{"save_anyway":true}`, bob)
	if e := decode[Error](t, rec); rec.Code != http.StatusConflict || e.Error != "jobs_running" || !strings.Contains(rec.Body.String(), `"name":"Train"`) {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, finish, `{"jobs":"later"}`, bob); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown answer = %d", rec.Code)
	}
	rec = send(s, http.MethodPost, finish, `{"save_anyway":true,"jobs":"wait"}`, bob)
	if ig := decode[Igloo](t, rec); ig.Status != "running" || ig.FinishAfterJobs == nil || !*ig.FinishAfterJobs {
		t.Fatalf("finish once done = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodDelete, "/api/igloos/"+id+"/finish-after-jobs", "", bob)
	if ig := decode[Igloo](t, rec); ig.FinishAfterJobs != nil && *ig.FinishAfterJobs {
		t.Errorf("keep running = %d %s", rec.Code, rec.Body)
	}
}

func TestAScheduleIsPreviewedInItsZone(t *testing.T) {
	s, _ := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	got := decode[PreviewJobSchedule200JSONResponse](t, call(s, http.MethodGet, "/api/jobs/schedule-preview?cron=30+2+*+*+1-5&tz=Asia/Tokyo", bob))
	if len(got.Times) != 5 || got.Problem != nil || got.Times[0].UTC().Format("15:04") != "17:30" {
		t.Errorf("preview %+v", got)
	}
	got = decode[PreviewJobSchedule200JSONResponse](t, call(s, http.MethodGet, "/api/jobs/schedule-preview?cron=61+*+*+*+*&tz=UTC", bob))
	if got.Problem == nil || len(got.Times) != 0 {
		t.Errorf("a broken schedule %+v", got)
	}
}

func TestTheNotebookPickerShowsFoldersAndNotebooksOnly(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "off")
	base := "/api/igloos/" + id + "/notebooks"
	top := decode[ListIglooNotebooks200JSONResponse](t, call(s, http.MethodGet, base, bob))
	for _, e := range top.Entries {
		if !e.Folder {
			t.Errorf("the picker names %s", e.Name)
		}
	}
	in := decode[ListIglooNotebooks200JSONResponse](t, call(s, http.MethodGet, base+"?path=notebooks", bob))
	if len(in.Entries) != 1 || in.Entries[0].Name != "analysis.ipynb" {
		t.Errorf("notebooks %+v", in)
	}
}

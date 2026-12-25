package agent

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

const jobID = "0b7d8f0a-3f0e-4c1b-9a55-6f1f2c3d4e5f"

// jobHost is a machine with one job's unit on it: it goes on until end.
type jobHost struct {
	mu     sync.Mutex
	args   []string
	log    *os.File
	show   string // what systemctl show says once it has ended
	exit   error  // what systemd-run says
	over   chan struct{}
	once   sync.Once
	called []string
	events []agentapi.JobEvent
	answer func(agentapi.JobEvent) int
}

const (
	goingOn = "LoadState=loaded\nActiveState=active\nResult=success\nExecMainCode=0\nExecMainStatus=0\n"
	gone    = "LoadState=not-found\nActiveState=inactive\nResult=success\nExecMainCode=0\nExecMainStatus=0\n"
)

func (m *jobHost) end(show string, exit error) {
	m.once.Do(func() {
		m.mu.Lock()
		m.show, m.exit = show, exit
		m.mu.Unlock()
		close(m.over)
	})
}

func (m *jobHost) calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.called)
}

func (m *jobHost) heard() []agentapi.JobEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.events)
}

// testJobs is Jobs on a scratch file system with dev's home and work folder.
func testJobs(t *testing.T, root string) (*Jobs, *jobHost) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, "home/dev/work/out"), 0o750); err != nil {
		t.Fatal(err)
	}
	m := &jobHost{over: make(chan struct{}), show: goingOn}
	j := &Jobs{Root: root, State: filepath.Join(root, "jobs.json"), Tmpfs: func(string) error { return nil },
		Poll: 5 * time.Millisecond, Beat: 20 * time.Millisecond, Retry: 5 * time.Millisecond,
		Launch: func(ctx context.Context, args []string, log *os.File) error {
			m.mu.Lock()
			m.args, m.log = args, log
			m.mu.Unlock()
			select {
			case <-m.over:
			case <-ctx.Done():
				return ctx.Err()
			}
			return m.exit
		},
		Systemctl: func(_ context.Context, args ...string) ([]byte, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if args[0] == "show" {
				select {
				case <-m.over:
					return []byte(m.show), nil
				default:
					return []byte(goingOn), nil
				}
			}
			m.called = append(m.called, strings.Join(args, " "))
			return nil, nil
		},
		Report: func(_ context.Context, e agentapi.JobEvent) (int, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.events = append(m.events, e)
			if m.answer != nil {
				return m.answer(e), nil
			}
			return http.StatusNoContent, nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	j.Restore(ctx)
	return j, m
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

// ended waits for the end of the run to be reported, and taken.
func ended(t *testing.T, j *Jobs, m *jobHost) agentapi.JobEvent {
	t.Helper()
	until(t, "the end is taken", func() bool {
		j.mu.Lock()
		defer j.mu.Unlock()
		return len(j.runs) == 0
	})
	events := m.heard()
	return events[len(events)-1]
}

func jobClient(t *testing.T, s *Server) *agentapi.Client {
	t.Helper()
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.Iglu, s.ControlHash, s.Now = mustLoopback(), agentapi.Hash(control), time.Now
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
}

func request() agentapi.JobStart {
	return agentapi.JobStart{ID: jobID, Argv: []string{"python", "report.py", "$HOME; rm -rf /"}, Workdir: agentapi.JobWork, Env: map[string]string{"DESK": "fx's\n$desk"},
		TimeoutSeconds: 90, MemoryBytes: 1 << 30, Outputs: []string{"out/*.csv", "out/a*", "gone/*"}, KeepLogDays: 30}
}

func TestAJobRunsAsDevInItsOwnUnitAndItsEndIsReported(t *testing.T) {
	root := t.TempDir()
	j, m := testJobs(t, root)
	s := &Server{Jobs: j}
	s.Files.Root = root
	c, ctx := jobClient(t, s), context.Background()
	old := filepath.Join(root, "home/dev/work/out/old.csv")
	if err := os.WriteFile(old, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(root, agentapi.SecretsFile)
	if err := errors.Join(os.MkdirAll(filepath.Dir(secrets), 0o700), os.WriteFile(secrets, []byte("export API_TOKEN='s3cr3t-value'\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond) // file times are coarser than the clock, so a second is allowed for

	if err := c.StartJob(ctx, request()); err != nil {
		t.Fatal(err)
	}
	if err := c.StartJob(ctx, request()); err != nil {
		t.Errorf("asked again: %v", err)
	}
	until(t, "the run is told", func() bool { return len(m.heard()) >= 2 })
	want := []string{"--quiet", "--pipe", "--service-type=exec", "--uid=dev", "--gid=dev", "--unit=iglu-job-" + jobID, "--description=Iglu job run " + jobID,
		"--working-directory=/home/dev/work", "--property=RuntimeMaxSec=90", "--property=MemoryMax=1073741824", "--property=TimeoutStopSec=10",
		"--", "/bin/bash", "-lc", `. "$$1" && shift && exec -- "$$@"`, "job", "/run/iglu/jobs/" + jobID + ".env", "python", "report.py", "$$HOME; rm -rf /"}
	if !slices.Equal(m.args, want) {
		t.Errorf("systemd-run\n %q, want\n %q", m.args, want)
	}
	env := filepath.Join(root, "run/iglu/jobs", jobID+".env")
	if raw, err := os.ReadFile(env); err != nil || string(raw) != "export DESK='fx'\\''s\n$desk'\n" { //nolint:gosec // the test's folder
		t.Errorf("variables %q, %v", raw, err)
	}
	if info, err := os.Stat(env); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the variables' file is %v, %v", info, err)
	}
	if got := s.Jobs.going(); len(got) != 1 || got[0].ID != jobID {
		t.Errorf("going on: %+v", got)
	}

	var lines []string
	followed := make(chan error, 1)
	go func() {
		followed <- c.LogStream(ctx, agentapi.JobUnit(jobID), time.Time{}, true, func(l agentapi.LogLine) error {
			lines = append(lines, l.Msg)
			return nil
		})
	}()
	for _, text := range []string{"loading\n", "10%\r50%\r100%\r\n", "token s3cr3t-value\n", "no line end"} {
		if _, err := m.log.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"a.csv": "1,2", "b.txt": "no pattern names it"} {
		if err := os.WriteFile(filepath.Join(root, "home/dev/work/out", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.end(gone, nil)
	e := ended(t, j, m)
	if e.Run != jobID || e.Event != agentapi.JobEnded || e.Result != "succeeded" || e.ExitCode == nil || *e.ExitCode != 0 {
		t.Errorf("the end %+v", e)
	}
	if len(e.Outputs) != 1 || e.Outputs[0] != (agentapi.JobFile{Path: "out/a.csv", Bytes: 3}) {
		t.Errorf("outputs %+v", e.Outputs)
	}
	if first := m.heard()[0]; first.Event != agentapi.JobStarted {
		t.Errorf("first event %+v", first)
	}
	if err := <-followed; err != nil || strings.Join(lines, "|") != "loading|100%|token [masked]|no line end" {
		t.Errorf("followed %q, %v", lines, err)
	}
	log, err := c.JobLog(ctx, jobID)
	if err != nil || string(log) != "loading\n10%\r50%\r100%\r\ntoken [masked]\nno line end" {
		t.Errorf("log %q, %v", log, err)
	}
	if _, err := os.Stat(env); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the variables stay: %v", err)
	}
	// It ran, so it is not run again.
	if err := c.StartJob(ctx, request()); err != nil || len(j.going()) != 0 {
		t.Errorf("asked after the end: %v, %+v", err, j.going())
	}
	var no *agentapi.Refused
	if _, err := c.JobLog(ctx, "11111111-3f0e-4c1b-9a55-6f1f2c3d4e5f"); !errors.As(err, &no) || no.Status != http.StatusNotFound {
		t.Errorf("a run without a log = %v", err)
	}
}

func TestHowAJobsUnitEndedIsReadFromSystemd(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, show string
		exit       error
		result     string
		code       int // -1 for none
		reason     string
	}{
		{"a program's exit code", "LoadState=loaded\nActiveState=failed\nResult=exit-code\nExecMainCode=1\nExecMainStatus=3\n", errors.New("exit status 3"), "failed", 3, ""},
		{"a signal", "LoadState=loaded\nActiveState=failed\nResult=signal\nExecMainCode=2\nExecMainStatus=11\n", errors.New("exit status 255"), "failed", 139, ""},
		{"out of memory", "LoadState=loaded\nActiveState=failed\nResult=oom-kill\nExecMainCode=2\nExecMainStatus=9\n", errors.New("exit status 255"), "failed", 137, ""},
		{"out of time", "LoadState=loaded\nActiveState=failed\nResult=timeout\nExecMainCode=2\nExecMainStatus=15\n", errors.New("exit status 255"), "timed_out", -1, ""},
		{"never started", gone, errors.New("exit status 1"), "failed", -1, "It could not be started. Its log says why."},
	} {
		j, m := testJobs(t, t.TempDir())
		if err := j.start(request()); err != nil {
			t.Fatal(err)
		}
		m.end(c.show, c.exit)
		e := ended(t, j, m)
		if e.Result != c.result || (e.ExitCode == nil) != (c.code < 0) || e.ExitCode != nil && *e.ExitCode != c.code || e.Reason != c.reason {
			t.Errorf("%s = %+v", c.name, e)
		}
		if !slices.Contains(m.calls(), "reset-failed iglu-job-"+jobID+".service") {
			t.Errorf("%s: the unit was not unloaded: %q", c.name, m.calls())
		}
	}
}

func TestAJobIsStoppedWhenCancelledOrWhenIgluSaysItIsOver(t *testing.T) {
	t.Parallel()
	const stop = "stop --no-block iglu-job-" + jobID + ".service"
	j, m := testJobs(t, t.TempDir())
	if err := j.start(request()); err != nil {
		t.Fatal(err)
	}
	j.cancel("11111111-3f0e-4c1b-9a55-6f1f2c3d4e5f") // not here: nothing happens
	j.cancel(jobID)
	until(t, "the unit is stopped, and again while it goes on", func() bool { c := m.calls(); return len(c) > 1 && c[0] == stop && c[1] == stop })
	m.end(gone, nil)
	if e := ended(t, j, m); e.Result != "cancelled" || e.ExitCode != nil {
		t.Errorf("cancelled = %+v", e)
	}

	j, m = testJobs(t, t.TempDir())
	m.answer = func(e agentapi.JobEvent) int {
		if e.Event == agentapi.JobHeartbeat {
			return http.StatusGone
		}
		return http.StatusNoContent
	}
	if err := j.start(request()); err != nil {
		t.Fatal(err)
	}
	until(t, "a run that is over for Iglu is stopped", func() bool { return slices.Contains(m.calls(), stop) })
	m.end(gone, nil)
	ended(t, j, m)
}

func TestJobsOutliveTheAgentButNotTheIgloo(t *testing.T) {
	t.Parallel()
	restart := func(root string) (*Jobs, *jobHost) { return testJobs(t, root) }
	begin := func() string {
		root := t.TempDir()
		j, m := testJobs(t, root)
		ctx, stop := context.WithCancel(context.Background())
		j.Restore(ctx)
		if err := j.start(request()); err != nil {
			t.Fatal(err)
		}
		until(t, "it is launched", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return m.args != nil })
		stop()
		return root
	}

	j, m := restart(begin())
	if len(j.going()) != 1 {
		t.Fatalf("after the agent restarted: %+v", j.going())
	}
	m.end(gone, nil)
	if e := ended(t, j, m); e.Result != "succeeded" {
		t.Errorf("it went on and ended well: %+v", e)
	}
	if m.args != nil {
		t.Error("it was launched again")
	}

	root := begin()
	if err := os.RemoveAll(filepath.Join(root, "run")); err != nil { // tmpfs, empty after a restart
		t.Fatal(err)
	}
	j, m = restart(root)
	m.end(gone, nil)
	if e := ended(t, j, m); e.Result != "failed" || e.ExitCode != nil || !strings.Contains(e.Reason, "restarted") {
		t.Errorf("the igloo restarted: %+v", e)
	}
}

func TestTheEndOfAJobIsSentUntilIgluHasIt(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	j, m := testJobs(t, root)
	sent := 0
	m.answer = func(e agentapi.JobEvent) int {
		if e.Event != agentapi.JobEnded {
			return http.StatusNoContent
		}
		if sent++; sent < 4 {
			return http.StatusServiceUnavailable
		}
		return http.StatusNoContent
	}
	if err := j.start(request()); err != nil {
		t.Fatal(err)
	}
	m.end(gone, nil)
	ended(t, j, m)
	if sent != 4 {
		t.Errorf("sent %d times", sent)
	}
	if raw, err := os.ReadFile(j.State); err != nil || string(raw) != "{}" {
		t.Errorf("kept %s, %v", raw, err)
	}

	// An end that was not taken is sent by the next start of the agent.
	raw, _ := json.Marshal(map[string]jobRun{jobID: {ID: jobID, Ended: &agentapi.JobEvent{Run: jobID, Event: agentapi.JobEnded, Result: "failed"}}})
	if err := os.WriteFile(j.State, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	j, m = testJobs(t, root)
	if e := ended(t, j, m); e.Result != "failed" || len(m.heard()) != 1 {
		t.Errorf("after the restart %+v", m.heard())
	}
}

func TestAJobIsRefusedWhereItCannotRun(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	j, m := testJobs(t, root)
	c, ctx := jobClient(t, &Server{Jobs: j}), context.Background()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "home/dev/work/away")); err != nil {
		t.Fatal(err)
	}
	for name, c2 := range map[string]struct {
		change func(*agentapi.JobStart)
		status int
	}{
		"no such folder":            {func(r *agentapi.JobStart) { r.Workdir += "/nothing" }, http.StatusConflict},
		"a folder that leads out":   {func(r *agentapi.JobStart) { r.Workdir += "/away" }, http.StatusConflict},
		"a folder outside the work": {func(r *agentapi.JobStart) { r.Workdir = "/etc" }, http.StatusBadRequest},
		"no usable id":              {func(r *agentapi.JobStart) { r.ID = "../../x" }, http.StatusBadRequest},
	} {
		req := request()
		c2.change(&req)
		var no *agentapi.Refused
		if err := c.StartJob(ctx, req); !errors.As(err, &no) || no.Status != c2.status {
			t.Errorf("%s = %v", name, err)
		}
	}
	// A log folder that is a link out of the home is not written through.
	if err := os.Symlink(outside, filepath.Join(root, "home/dev/.iglu")); err != nil {
		t.Fatal(err)
	}
	if err := c.StartJob(ctx, request()); err == nil {
		t.Error("a job started with its log led elsewhere")
	}
	if left, _ := os.ReadDir(outside); len(left) != 0 || m.args != nil {
		t.Errorf("written outside: %v", left)
	}
}

func TestJobsAreFrozenWhereTheyStand(t *testing.T) {
	t.Parallel()
	j, m := testJobs(t, t.TempDir())
	c, ctx := jobClient(t, &Server{Jobs: j}), context.Background()
	if err := c.FreezeJobs(ctx); err != nil || len(m.calls()) != 0 {
		t.Errorf("no job: %v, %q", err, m.calls())
	}
	if err := c.StartJob(ctx, request()); err != nil {
		t.Fatal(err)
	}
	if err := c.FreezeJobs(ctx); err != nil || !slices.Equal(m.calls(), []string{"kill --signal=SIGSTOP iglu-job-" + jobID + ".service"}) {
		t.Errorf("frozen: %v, %q", err, m.calls())
	}
	if err := c.CancelJob(ctx, jobID); err != nil {
		t.Error(err)
	}
}

func TestOldJobLogsGoWhenAJobStarts(t *testing.T) {
	t.Parallel()
	const old, recent = "11111111-3f0e-4c1b-9a55-6f1f2c3d4e5f.log", "22222222-3f0e-4c1b-9a55-6f1f2c3d4e5f.log"
	for days, oldKept := range map[int]bool{30: false, 0: true} { // 0 is an igloo on legal hold
		root := t.TempDir()
		j, m := testJobs(t, root)
		logs := filepath.Join(root, "home/dev/.iglu/jobs")
		if err := os.MkdirAll(logs, 0o750); err != nil {
			t.Fatal(err)
		}
		for name, age := range map[string]int{old: 31, recent: 29, "notes.log": 400} {
			at := time.Now().AddDate(0, 0, -age)
			if err := errors.Join(os.WriteFile(filepath.Join(logs, name), nil, 0o600), os.Chtimes(filepath.Join(logs, name), at, at)); err != nil {
				t.Fatal(err)
			}
		}
		req := request()
		req.KeepLogDays = days
		if err := j.start(req); err != nil {
			t.Fatal(err)
		}
		for name, kept := range map[string]bool{old: oldKept, recent: true, "notes.log": true, jobID + ".log": true} {
			if _, err := os.Stat(filepath.Join(logs, name)); (err == nil) != kept {
				t.Errorf("kept %d days: %s: %v", days, name, err)
			}
		}
		m.end(gone, nil)
		ended(t, j, m)
	}
}

func TestALongLogIsCutAtItsStart(t *testing.T) {
	t.Parallel()
	f, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("first\nsecond\nthird\n"); err != nil {
		t.Fatal(err)
	}
	if text, cut, err := lastOf(f, 0, 10); err != nil || text != "third\n" || cut != 13 {
		t.Errorf("the end %q after %d bytes, %v", text, cut, err)
	}
	if text, cut, err := lastOf(f, 0, 100); err != nil || text != "first\nsecond\nthird\n" || cut != 0 {
		t.Errorf("all of it %q after %d bytes, %v", text, cut, err)
	}
}

// Spec §12.18, §23.3: the agent looks after a Windows igloo's jobs itself.
func TestAJobRunsInAWindowsIgloo(t *testing.T) {
	m := &fakeMachine{sessions: []uint32{0}, units: map[string]Unit{}, ends: map[string]*UnitEnd{}}
	j, host := testJobs(t, t.TempDir())
	j.Machine, j.Launch, j.Systemctl, j.Tmpfs = m, nil, nil, nil
	const unit = "iglu-job-" + jobID
	run := func(end func()) agentapi.JobEvent {
		t.Helper()
		_ = j.removeLog(jobID)
		req := request()
		req.Argv = append(req.Argv, agentapi.JobWork+"/a.ipynb")
		if err := j.start(req); err != nil {
			t.Fatal(err)
		}
		until(t, "it runs", func() bool { on, _ := m.UnitState(unit); return on })
		if u := m.units[unit]; !slices.Equal(u.Args, append(request().Argv, filepath.Join(j.Root, agentapi.JobWork, "a.ipynb"))) || u.Dir != filepath.Join(j.Root, agentapi.JobWork) || u.Env["DESK"] != "fx's\n$desk" || u.Timeout != 90*time.Second || u.Memory != 1<<30 || u.Again {
			t.Fatalf("the unit is %+v", u)
		}
		end()
		return ended(t, j, host)
	}
	over := func(end *UnitEnd) func() {
		return func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.units, unit)
			m.ends[unit] = end
		}
	}
	for what, c := range map[string]struct {
		end    func()
		result string
		code   *int
		reason string
	}{
		"ends well":      {over(&UnitEnd{}), "succeeded", new(0), ""},
		"fails":          {over(&UnitEnd{Code: 3}), "failed", new(3), ""},
		"crashes":        {over(&UnitEnd{Code: 0xC0000005}), "failed", new(255), ""},
		"takes too long": {over(&UnitEnd{TimedOut: true, Code: 1}), "timed_out", nil, ""},
		"is no program":  {over(&UnitEnd{NotStarted: true}), "failed", nil, "It could not be started. Its log says why."},
		"is cut off":     {over(nil), "failed", nil, "The igloo restarted, or administrator rights in it changed, before the job ended."},
		"is cancelled":   {func() { j.cancel(jobID) }, "cancelled", nil, ""},
	} {
		if e := run(c.end); e.Result != c.result || e.Reason != c.reason || !reflect.DeepEqual(e.ExitCode, c.code) {
			t.Errorf("a job that %s: %+v", what, e)
		}
		if len(m.ends) > 0 {
			t.Errorf("a job that %s leaves %v", what, m.ends)
		}
	}
	if err := j.start(func() agentapi.JobStart { r := request(); r.ID = "1" + jobID[1:]; return r }()); err != nil {
		t.Fatal(err)
	}
	if err := j.freeze(t.Context()); err != nil || !slices.Equal(m.frozen, []string{"iglu-job-1" + jobID[1:]}) {
		t.Errorf("frozen: %q, %v", m.frozen, err)
	}

	until(t, "it runs", func() bool { runs, _ := m.UnitState("iglu-job-1" + jobID[1:]); return runs })

	// Until Iglu gives the user's password, the log says why nothing runs.
	m.sessions = nil
	r := request()
	r.ID = "2" + jobID[1:]
	if err := j.start(r); err != nil {
		t.Fatal(err)
	}
	until(t, "the end is told", func() bool {
		return slices.ContainsFunc(host.heard(), func(e agentapi.JobEvent) bool { return e.Run == r.ID && e.Event == agentapi.JobEnded })
	})
	if log := readFile(t, filepath.Join(j.Root, agentapi.JobLogDir, r.ID+".log")); !strings.Contains(log, "the user is not signed in") {
		t.Errorf("the log is %q", log)
	}
}

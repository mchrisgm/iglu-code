package agentapi

import (
	"context"
	"fmt"
	pathpkg "path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The variables that say how a mock job goes (spec §30): the exit code it
// ends with and the seconds it takes.
const (
	FakeJobExit    = "IGLU_MOCK_EXIT"
	FakeJobSeconds = "IGLU_MOCK_SECONDS"
)

// FakeJobs runs the mock igloos' jobs: nothing is executed, but a run takes
// its time, writes a log, and ends as its variables say.
type FakeJobs struct {
	// Report receives what an agent would send to POST /internal/job-events.
	Report func(JobEvent) error
	// Beat is how often a run is reported going; 0 is JobBeat.
	Beat time.Duration

	mu   sync.Mutex
	runs map[string]*fakeRun
}

type fakeRun struct {
	lines []LogLine
	stop  chan struct{}
	done  bool
}

func (j *FakeJobs) say(r *fakeRun, id, format string, args ...any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r.lines = append(r.lines, LogLine{TS: time.Now().UTC(), Level: "INFO", Unit: JobUnit(id), Msg: fmt.Sprintf(format, args...)})
}

func (j *FakeJobs) start(req JobStart) error {
	if err := req.Check(); err != nil {
		return &Refused{Status: 400, Message: err.Error()}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.runs == nil {
		j.runs = map[string]*fakeRun{}
	}
	if _, ok := j.runs[req.ID]; ok {
		return nil
	}
	r := &fakeRun{stop: make(chan struct{})}
	j.runs[req.ID] = r
	go j.play(r, req)
	return nil
}

func (j *FakeJobs) play(r *fakeRun, req JobStart) {
	report := func(e JobEvent) {
		if e.Run = req.ID; j.Report != nil {
			_ = j.Report(e) // the mock has nobody to tell of a report that failed
		}
	}
	exit, _ := strconv.Atoi(req.Env[FakeJobExit])
	took := 3 * time.Second
	if n, err := strconv.Atoi(req.Env[FakeJobSeconds]); err == nil {
		took = time.Duration(n) * time.Second
	}
	limit := time.Duration(req.TimeoutSeconds) * time.Second
	report(JobEvent{Event: JobStarted})
	j.say(r, req.ID, "$ %s", strings.Join(req.Argv, " "))
	j.say(r, req.ID, "Working in %s (mock igloo: nothing is executed)", req.Workdir)
	every := j.Beat
	if every <= 0 {
		every = JobBeat
	}
	beat := time.NewTicker(every)
	defer beat.Stop()
	step := time.NewTicker(time.Second)
	defer step.Stop()
	end := time.NewTimer(min(took, limit))
	defer end.Stop()
	for n := 1; ; {
		select {
		case <-r.stop:
			j.say(r, req.ID, "Terminated")
			j.finish(r)
			report(JobEvent{Event: JobEnded, Result: "cancelled"})
			return
		case <-beat.C:
			report(JobEvent{Event: JobHeartbeat})
		case <-step.C:
			j.say(r, req.ID, "step %d done", n)
			n++
		case <-end.C:
			e := JobEvent{Event: JobEnded, Result: "succeeded", ExitCode: &exit, Outputs: fakeOutputs(req)}
			switch {
			case took > limit:
				e.Result, e.ExitCode = "timed_out", nil
				j.say(r, req.ID, "Stopped: out of time")
			case exit != 0:
				e.Result = "failed"
				j.say(r, req.ID, "error: exit status %d", exit)
			default:
				j.say(r, req.ID, "Done")
			}
			j.finish(r)
			report(e)
			return
		}
	}
}

func (j *FakeJobs) finish(r *fakeRun) {
	j.mu.Lock()
	defer j.mu.Unlock()
	r.done = true
}

// fakeOutputs are the made-up work folder's files a job's patterns name, and
// the notebook papermill would have written.
func fakeOutputs(req JobStart) []JobFile {
	base := strings.TrimPrefix(strings.TrimPrefix(req.Workdir, JobWork), "/")
	out := []JobFile{}
	for _, p := range req.Outputs {
		full := pathpkg.Join(base, p)
		for name, body := range fakeDownloads {
			if ok, _ := pathpkg.Match(full, name); ok {
				out = append(out, JobFile{Path: name, Bytes: int64(len(body))})
			}
		}
		if strings.HasSuffix(p, ".ipynb") {
			out = append(out, JobFile{Path: full, Bytes: 48 << 10})
		}
	}
	slices.SortFunc(out, func(a, b JobFile) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// StartJob implements the agent's POST /jobs/start.
func (f Fake) StartJob(_ context.Context, j JobStart) error {
	if f.Jobs == nil {
		return j.Check()
	}
	return f.Jobs.start(j)
}

// RunSetup implements the agent's POST /run-setup.
func (f Fake) RunSetup(ctx context.Context, s SetupStep) error {
	if err := s.Check(); err != nil {
		return err
	}
	if f.Setup == nil {
		return &Refused{Status: 409, Message: "there is no " + s.File + " in the work folder"}
	}
	start, err := f.Setup(s)
	if err != nil {
		return err
	}
	return f.StartJob(ctx, start)
}

// CancelJob implements the agent's POST /jobs/{id}/cancel.
func (f Fake) CancelJob(_ context.Context, run string) error {
	if f.Jobs == nil {
		return nil
	}
	f.Jobs.mu.Lock()
	defer f.Jobs.mu.Unlock()
	if r, ok := f.Jobs.runs[run]; ok && !r.done {
		r.done = true
		close(r.stop)
	}
	return nil
}

// FreezeJobs implements the agent's POST /jobs/freeze: a mock run has no
// process to freeze.
func (f Fake) FreezeJobs(context.Context) error { return nil }

// JobLog implements the agent's GET /jobs/{id}/log.
func (f Fake) JobLog(_ context.Context, run string) ([]byte, error) {
	lines, _, ok := f.jobLines(run)
	if !ok {
		return nil, &Refused{Status: 404, Message: "there is no log of that run"}
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.Msg + "\n")
	}
	return []byte(b.String()), nil
}

func (f Fake) jobLines(run string) (lines []LogLine, done, ok bool) {
	if f.Jobs == nil {
		return nil, false, false
	}
	f.Jobs.mu.Lock()
	defer f.Jobs.mu.Unlock()
	r, ok := f.Jobs.runs[run]
	if !ok {
		return nil, false, false
	}
	return slices.Clone(r.lines), r.done, true
}

// jobStream follows a mock run's log, as GET /logs/stream does.
func (f Fake) jobStream(ctx context.Context, run string, follow bool, fn func(LogLine) error) error {
	for n := 0; ; {
		lines, done, ok := f.jobLines(run)
		if !ok {
			return nil
		}
		for ; n < len(lines); n++ {
			if err := fn(lines[n]); err != nil {
				return err
			}
		}
		if !follow || done {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}

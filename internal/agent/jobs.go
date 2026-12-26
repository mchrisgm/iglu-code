package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// jobsRun holds a file for each run that has not ended, with its variables.
// It is on tmpfs, so a file that is gone means the igloo restarted.
const jobsRun = "/run/iglu/jobs"

// Jobs runs the igloo's jobs (spec §23.3), each in a systemd unit of its own
// that outlives a restart of the agent, and tells Iglu how they go.
type Jobs struct {
	// Root prefixes the paths; "/" in an igloo.
	Root string
	// State is the file that keeps the runs across restarts of the agent.
	State string
	// Launch starts a unit with systemd-run and args, its output going to
	// log, and returns when the unit has ended.
	Launch func(ctx context.Context, args []string, log *os.File) error
	// Systemctl runs systemctl on iglu-job-* units only.
	Systemctl func(ctx context.Context, args ...string) ([]byte, error)
	// Machine runs the units in a Windows igloo, in place of Launch, Systemctl
	// and Tmpfs. It is nil in a Linux one.
	Machine Machine
	// Report sends an event to Iglu and returns its answer's status.
	Report func(ctx context.Context, e agentapi.JobEvent) (int, error)
	// Tmpfs refuses a folder that is not in memory.
	Tmpfs func(dir string) error
	// Keep keeps the runs that ended for a day, for commandState to tell of.
	Keep bool
	// Poll is how often a unit is looked at, Beat how often Iglu hears of a
	// run, and Retry how soon an end Iglu did not take is sent again.
	Poll, Beat, Retry time.Duration

	mu   sync.Mutex
	life context.Context // the agent's; runs outlive the call that starts them
	runs map[string]*jobRun
}

// jobRun is a run whose end Iglu has not taken yet.
type jobRun struct {
	ID        string    `json:"id"`
	Workdir   string    `json:"workdir"`
	Outputs   []string  `json:"outputs"`
	StartedAt time.Time `json:"started_at"`
	Cancelled bool      `json:"cancelled,omitempty"`
	// Argv is kept with Keep.
	Argv []string `json:"argv,omitempty"`
	// Ended is how it ended, kept until Iglu has it.
	Ended *agentapi.JobEvent `json:"ended,omitempty"`
}

func (r *jobRun) unit() string { return agentapi.JobUnit(r.ID) + ".service" }

// DefaultJobs runs the real systemd-run and systemctl, and reports to POST
// /internal/job-events at iglu with the token from the agent's state folder.
func DefaultJobs(iglu, state string, hc *http.Client) *Jobs {
	return &Jobs{
		Root: "/", State: filepath.Join(state, "jobs.json"), Tmpfs: onTmpfs, Poll: 5 * time.Second, Beat: agentapi.JobBeat, Retry: 5 * time.Second,
		Launch: func(ctx context.Context, args []string, log *os.File) error {
			cmd := exec.CommandContext(ctx, "systemd-run", args...) // #nosec G204 -- fixed options; the program runs as dev, whose igloo it is
			cmd.Stdout, cmd.Stderr = log, log
			return cmd.Run()
		},
		Systemctl: func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // fixed verbs and units named by a checked id
		},
		Report: func(ctx context.Context, e agentapi.JobEvent) (int, error) {
			code, _, err := relay(ctx, iglu+"/internal/job-events", state, hc, e)
			return code, err
		},
	}
}

// WindowsJobs runs jobs in a Windows igloo.
func WindowsJobs(iglu, state string, hc *http.Client, m Machine) *Jobs {
	j := DefaultJobs(iglu, state, hc)
	j.Machine = m
	return j
}

// Restore takes up the runs of before the agent restarted, until ctx ends.
func (j *Jobs) Restore(ctx context.Context) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.life, j.runs = ctx, map[string]*jobRun{}
	raw, err := os.ReadFile(j.State)
	if err == nil {
		err = json.Unmarshal(raw, &j.runs)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("the runs of jobs before this start cannot be read", "error", err.Error())
	}
	for _, r := range j.runs {
		switch {
		case r.Ended == nil:
			go j.watch(r, nil)
		case !j.Keep:
			go j.deliver(r)
		}
	}
}

// save keeps the runs; j.mu is held.
func (j *Jobs) save() error {
	raw, err := json.Marshal(j.runs)
	if err != nil {
		return err
	}
	return writeFile(j.State, raw)
}

// login runs a program with the environment of a new terminal: the igloo's
// languages, proxy, registries and secrets come from /etc/profile.d. "$1" is
// the file with the job's own variables, and what follows the program and its
// arguments, which the shell passes on without reading them.
const login = `. "$1" && shift && exec -- "$@"`

// start starts a run once: Iglu asks again when an answer was lost.
func (j *Jobs) start(req agentapi.JobStart) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, ok := j.runs[req.ID]; ok {
		return nil
	}
	work, err := openBelow(onDisk(j.Root, devHome), onDisk(j.Root, req.Workdir))
	if err != nil {
		return &agentapi.Refused{Status: http.StatusConflict, Message: "there is no folder " + req.Workdir + " in it"}
	}
	_ = work.Close()
	log, err := j.newLog(req)
	if errors.Is(err, fs.ErrExist) {
		return nil // it ran before
	}
	if err != nil {
		return err
	}
	r := &jobRun{ID: req.ID, Workdir: req.Workdir, Outputs: req.Outputs, StartedAt: time.Now().UTC()}
	if j.Keep {
		r.Argv = req.Argv
		maps.DeleteFunc(j.runs, func(_ string, old *jobRun) bool {
			return old.Ended != nil && r.StartedAt.Sub(old.StartedAt) > 24*time.Hour
		})
	}
	run, err := j.unitOf(req)
	if err == nil {
		j.runs[r.ID] = r
		if err = j.save(); err != nil {
			delete(j.runs, r.ID)
		}
	}
	if err != nil {
		_ = log.Close()
		return errors.Join(err, j.removeLog(r.ID))
	}
	launched := make(chan error, 1)
	go func() {
		launched <- run(log)
		_ = log.Close()
	}()
	go j.watch(r, launched)
	slog.Info("a job started", "run_id", r.ID)
	return nil
}

// unitOf is what runs a job's unit, with its output going to log. In a Linux igloo
// it returns when the unit has ended.
func (j *Jobs) unitOf(req agentapi.JobStart) (func(log *os.File) error, error) {
	if j.Machine != nil {
		args := slices.Clone(req.Argv)
		for i, a := range args {
			if _, ok := inHome(a); ok { // a notebook's path, which Iglu gives as in Linux
				args[i] = onDisk(j.Root, a)
			}
		}
		if args[0] == "/bin/sh" { // a setup step of devcontainer.json that is a line (internal/repoconfig)
			args[0] = `C:\` + windowsBash
		}
		return func(log *os.File) error {
			err := j.Machine.StartUnit(agentapi.JobUnit(req.ID), Unit{Args: args, Dir: onDisk(j.Root, req.Workdir), Env: req.Env,
				Timeout: time.Duration(req.TimeoutSeconds) * time.Second, Memory: req.MemoryBytes}, log)
			if err != nil {
				_, _ = fmt.Fprintln(log, "The job could not be started:", err)
			}
			return err
		}, nil
	}
	env, err := j.writeEnv(req)
	if err != nil {
		return nil, err
	}
	args := []string{"--quiet", "--pipe", "--service-type=exec", "--uid=dev", "--gid=dev", "--unit=" + agentapi.JobUnit(req.ID),
		"--description=Iglu job run " + req.ID, "--working-directory=" + req.Workdir,
		"--property=RuntimeMaxSec=" + strconv.Itoa(req.TimeoutSeconds), "--property=MemoryMax=" + strconv.FormatInt(req.MemoryBytes, 10),
		"--property=TimeoutStopSec=10", "--", "/bin/bash", "-lc", strings.ReplaceAll(login, "$", "$$"), "job", env}
	for _, a := range req.Argv {
		args = append(args, strings.ReplaceAll(a, "$", "$$")) // systemd reads $ in a command line
	}
	return func(log *os.File) error { return j.Launch(j.life, args, log) }, nil
}

// watch follows a run to its end. launched receives when systemd-run is done
// with it; nil for a run of before the agent restarted.
func (j *Jobs) watch(r *jobRun, launched <-chan error) {
	poll, beat := time.NewTicker(j.Poll), time.NewTicker(j.Beat)
	defer poll.Stop()
	defer beat.Stop()
	if launched != nil {
		j.beat(r, agentapi.JobStarted)
	}
	for {
		var failed error
		select {
		case <-j.life.Done():
			return // the unit goes on; the next start of the agent takes it up
		case <-beat.C:
			j.beat(r, agentapi.JobHeartbeat)
			continue
		case failed = <-launched:
			launched = nil
			if j.life.Err() != nil {
				return
			}
		case <-poll.C:
			if j.cancelled(r) { // the unit may not have been there to stop
				j.stopUnit(r)
			}
			if launched != nil {
				continue
			}
		}
		if e, over := j.outcome(r, failed); over {
			j.end(r, e)
			return
		}
	}
}

// beat tells Iglu a run goes on, and stops one Iglu says is over.
func (j *Jobs) beat(r *jobRun, event string) {
	code, err := j.Report(j.life, agentapi.JobEvent{Run: r.ID, Event: event})
	if err != nil {
		slog.Warn("Iglu did not hear of a job's run", "run_id", r.ID, "error", err.Error())
	}
	if code == http.StatusGone || code == http.StatusNotFound {
		j.cancel(r.ID)
	}
}

func (j *Jobs) cancelled(r *jobRun) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return r.Cancelled
}

// outcome reads from systemd whether a run is over, and how it went. A unit
// that ended well, or was stopped, is unloaded at once; one that failed stays
// until it is reset. failed is what systemd-run said of it.
func (j *Jobs) outcome(r *jobRun, failed error) (agentapi.JobEvent, bool) {
	if j.Machine != nil {
		return j.windowsOutcome(r, failed)
	}
	out, err := j.Systemctl(j.life, "show", r.unit(), "--property=LoadState,ActiveState,Result,ExecMainCode,ExecMainStatus")
	if err != nil {
		slog.Warn("a job's unit cannot be read", "run_id", r.ID, "error", err.Error())
		return agentapi.JobEvent{}, false
	}
	is := map[string]string{}
	for line := range strings.Lines(string(out)) {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		is[k] = v
	}
	e := agentapi.JobEvent{Run: r.ID, Event: agentapi.JobEnded, Result: "failed"}
	switch {
	case slices.Contains([]string{"active", "activating", "deactivating", "reloading"}, is["ActiveState"]):
		return e, false
	case j.cancelled(r):
		e.Result = "cancelled"
	case is["LoadState"] == "not-found":
		if _, err := os.Stat(j.envFile(r.ID)); err != nil {
			e.Reason = "The igloo restarted before the job ended."
		} else if failed != nil {
			e.Reason = "It could not be started. Its log says why."
		} else {
			e.Result, e.ExitCode = "succeeded", new(0)
		}
	case is["Result"] == "success":
		e.Result, e.ExitCode = "succeeded", new(0)
	case is["Result"] == "timeout":
		e.Result = "timed_out"
	case is["Result"] == "oom-kill":
		e.ExitCode = new(128 + int(syscall.SIGKILL))
	default:
		code, _ := strconv.Atoi(is["ExecMainStatus"])
		if is["ExecMainCode"] != "1" { // not CLD_EXITED: a signal ended it
			code += 128
		}
		e.ExitCode = new(min(code, 255))
	}
	return e, true
}

// windowsOutcome is outcome in a Windows igloo.
func (j *Jobs) windowsOutcome(r *jobRun, failed error) (agentapi.JobEvent, bool) {
	e := agentapi.JobEvent{Run: r.ID, Event: agentapi.JobEnded, Result: "failed"}
	running, end := j.Machine.UnitState(agentapi.JobUnit(r.ID))
	switch {
	case running:
		return e, false
	case j.cancelled(r):
		e.Result = "cancelled"
	case failed != nil || end != nil && end.NotStarted:
		e.Reason = "It could not be started. Its log says why."
	case end == nil:
		e.Reason = "The igloo restarted, or administrator rights in it changed, before the job ended."
	case end.TimedOut:
		e.Result = "timed_out"
	case end.Code == 0:
		e.Result, e.ExitCode = "succeeded", new(0)
	default: // Windows' own codes go far beyond 255
		e.ExitCode = new(int(min(end.Code, 255)))
	}
	return e, true
}

// end records how a run ended, clears what it left, and tells Iglu.
func (j *Jobs) end(r *jobRun, e agentapi.JobEvent) {
	e.Outputs = j.outputs(r)
	j.mu.Lock()
	r.Ended = &e
	err := j.save()
	j.mu.Unlock()
	if err != nil {
		slog.Error("the end of a job's run was not kept", "run_id", r.ID, "error", err.Error())
	}
	if j.Machine != nil {
		_ = j.Machine.StopUnit(agentapi.JobUnit(r.ID)) // forgets it
	} else {
		_, _ = j.Systemctl(j.life, "reset-failed", r.unit()) // unloads a unit that failed; the others are gone
		_ = os.Remove(j.envFile(r.ID))
	}
	slog.Info("a job ended", "run_id", r.ID, "result", e.Result)
	j.deliver(r)
}

// deliver sends the end of a run until Iglu has taken it, or says it is not
// to be taken.
func (j *Jobs) deliver(r *jobRun) {
	for wait := j.Retry; ; wait = min(2*wait, 5*time.Minute) {
		code, err := j.Report(j.life, *r.Ended)
		if err == nil && (code < 300 || code == http.StatusBadRequest || code == http.StatusNotFound || code == http.StatusGone) {
			if code == http.StatusBadRequest {
				slog.Error("Iglu refused the end of a job's run", "run_id", r.ID)
			}
			if j.Keep {
				return
			}
			j.mu.Lock()
			defer j.mu.Unlock()
			delete(j.runs, r.ID)
			if err := j.save(); err != nil {
				slog.Error("the runs of jobs were not kept", "error", err.Error())
			}
			return
		}
		select {
		case <-j.life.Done():
			return
		case <-time.After(wait):
		}
	}
}

// cancel stops a run; one the agent does not have, or that ended, is left.
func (j *Jobs) cancel(id string) {
	j.mu.Lock()
	r, ok := j.runs[id]
	if !ok || r.Ended != nil {
		j.mu.Unlock()
		return
	}
	r.Cancelled = true
	if err := j.save(); err != nil {
		slog.Error("the runs of jobs were not kept", "error", err.Error())
	}
	j.mu.Unlock()
	j.stopUnit(r)
}

// stopUnit asks systemd to stop a run's unit: SIGTERM, and SIGKILL ten
// seconds later. A frozen program wakes for the first. Windows ends it at once.
func (j *Jobs) stopUnit(r *jobRun) {
	if j.Machine != nil {
		if err := j.Machine.StopUnit(agentapi.JobUnit(r.ID)); err != nil {
			slog.Warn("a job was not stopped yet", "run_id", r.ID, "error", err.Error())
		}
		return
	}
	if out, err := j.Systemctl(j.life, "stop", "--no-block", r.unit()); err != nil {
		slog.Warn("a job's unit was not stopped yet", "run_id", r.ID, "error", err.Error(), "output", string(out))
	}
}

// freeze stops every run where it stands (spec §15.2). One that ends
// meanwhile is no error.
func (j *Jobs) freeze(ctx context.Context) error {
	j.mu.Lock()
	var units []string
	var errs []error
	for _, r := range j.runs {
		if r.Ended == nil {
			if j.Machine != nil {
				errs = append(errs, j.Machine.FreezeUnit(agentapi.JobUnit(r.ID)))
				continue
			}
			units = append(units, r.unit())
		}
	}
	j.mu.Unlock()
	for _, u := range units {
		if out, err := j.Systemctl(ctx, "kill", "--signal=SIGSTOP", u); err != nil {
			if state, serr := j.Systemctl(ctx, "is-active", u); serr == nil || strings.HasPrefix(string(state), "activating") {
				errs = append(errs, fmt.Errorf("%s: %w: %s", u, err, out))
			}
		}
	}
	return errors.Join(errs...)
}

// going lists the runs that have not ended, oldest first.
func (j *Jobs) going() []agentapi.RunningJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []agentapi.RunningJob
	for _, r := range j.runs {
		if r.Ended == nil {
			out = append(out, agentapi.RunningJob{ID: r.ID, StartedAt: r.StartedAt})
		}
	}
	slices.SortFunc(out, func(a, b agentapi.RunningJob) int { return a.StartedAt.Compare(b.StartedAt) })
	return out
}

func (j *Jobs) envFile(run string) string { return filepath.Join(j.Root, jobsRun, run+".env") }

// writeEnv writes a run's own variables where only dev can read them, in
// memory, for the login shell to read.
func (j *Jobs) writeEnv(req agentapi.JobStart) (inside string, err error) {
	dir := filepath.Join(j.Root, jobsRun)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // it holds only files with their own modes
		return "", err
	}
	if err := j.Tmpfs(dir); err != nil {
		return "", err
	}
	uid, gid, err := homeOwner(j.Root)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(req.Env)) {
		fmt.Fprintf(&b, "export %s='%s'\n", k, strings.ReplaceAll(req.Env[k], "'", `'\''`))
	}
	return jobsRun + "/" + req.ID + ".env", writeOwned(j.envFile(req.ID), b.String(), uid, gid)
}

// homeOwner is who owns dev's home: dev.
func homeOwner(root string) (uid, gid int, err error) {
	info, err := os.Stat(onDisk(root, devHome))
	if err != nil {
		return 0, 0, err
	}
	uid, gid, ok := ownerOf(info)
	if !ok {
		return 0, 0, errors.New("the dev user's home folder has no owner")
	}
	return uid, gid, nil
}

// jobLogs is the logs' folder, in dev's home.
var jobLogs = strings.TrimPrefix(agentapi.JobLogDir, devHome+"/")

// newLog makes a run's log, dev's own, and removes those kept long enough.
// The run's output goes to the open file, so no name dev can swap is opened
// by root's systemd.
func (j *Jobs) newLog(req agentapi.JobStart) (*os.File, error) {
	if err := devDirs(j.Root, path.Dir(jobLogs), jobLogs); err != nil {
		return nil, err
	}
	home, err := openHome(j.Root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	if req.KeepLogDays > 0 {
		j.prune(home, time.Now().AddDate(0, 0, -req.KeepLogDays))
	}
	uid, gid, err := homeOwner(j.Root)
	if err != nil {
		return nil, err
	}
	f, err := home.OpenFile(jobLogs+"/"+req.ID+".log", os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	if err := chown(f, uid, gid); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func (j *Jobs) removeLog(run string) error {
	home, err := openHome(j.Root)
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	return home.Remove(jobLogs + "/" + run + ".log")
}

// prune removes the logs last written before before; j.mu is held.
func (j *Jobs) prune(home *os.Root, before time.Time) {
	entries, err := fs.ReadDir(home.FS(), jobLogs)
	if err != nil {
		slog.Warn("old job logs were not removed", "error", err.Error())
		return
	}
	for _, e := range entries {
		run, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok || !agentapi.JobRunID.MatchString(run) || j.runs[run] != nil {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(before) {
			_ = home.Remove(jobLogs + "/" + e.Name())
		}
	}
}

// openLog opens a run's log to read, whatever dev has put in its place.
func (j *Jobs) openLog(run string) (*os.File, error) {
	home, err := openHome(j.Root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	return regular(home.OpenFile(jobLogs+"/"+run+".log", os.O_RDONLY|syscall.O_NONBLOCK, 0))
}

// outputs are the files a run's patterns name that changed since it began.
func (j *Jobs) outputs(r *jobRun) []agentapi.JobFile {
	out := []agentapi.JobFile{}
	if len(r.Outputs) == 0 {
		return out
	}
	work, err := openBelow(onDisk(j.Root, devHome), onDisk(j.Root, r.Workdir))
	if err != nil {
		return out // the folder went
	}
	defer func() { _ = work.Close() }()
	base := strings.TrimPrefix(strings.TrimPrefix(r.Workdir, agentapi.JobWork), "/")
	since, seen := r.StartedAt.Add(-time.Second), map[string]bool{} // file times are coarser than the clock
	for _, pattern := range r.Outputs {
		names, _ := fs.Glob(work.FS(), pattern) // the patterns were checked
		for _, name := range names {
			info, err := work.Stat(name)
			full := path.Join(base, name)
			if err != nil || !info.Mode().IsRegular() || seen[full] || len(full) > 4096 || !utf8.ValidString(full) || strings.ContainsFunc(full, unicode.IsControl) {
				continue
			}
			if changedAt(info).Before(since) {
				continue
			}
			if seen[full] = true; len(out) < agentapi.MaxJobOutputs {
				out = append(out, agentapi.JobFile{Path: full, Bytes: info.Size()})
			}
		}
	}
	return out
}

// startJob is POST /jobs/start.
func (s *Server) startJob(w http.ResponseWriter, r *http.Request) { startRun(w, r, s.Jobs) }

func startRun(w http.ResponseWriter, r *http.Request, jobs *Jobs) {
	var req agentapi.JobStart
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "the request cannot be read", http.StatusBadRequest)
		return
	}
	if err := req.Check(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	err := jobs.start(req)
	if no, ok := errors.AsType[*agentapi.Refused](err); ok {
		http.Error(w, no.Message, no.Status)
		return
	}
	if err != nil {
		slog.Error("a job was not started", "run_id", req.ID, "error", err.Error())
		http.Error(w, "the job was not started", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cancelJob is POST /jobs/{id}/cancel.
func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	s.Jobs.cancel(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

// freezeJobs is POST /jobs/freeze.
func (s *Server) freezeJobs(w http.ResponseWriter, r *http.Request) {
	err := s.Jobs.freeze(r.Context())
	if s.Assisted != nil {
		err = errors.Join(err, s.Assisted.freeze(r.Context()))
	}
	if err != nil {
		slog.Error("the jobs were not frozen", "error", err.Error())
		http.Error(w, "the jobs were not frozen", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// jobLog is GET /jobs/{id}/log: the end of a run's output, with secrets
// masked as in GET /logs/stream.
func (s *Server) jobLog(w http.ResponseWriter, r *http.Request) {
	f, ok := s.openJobLog(w, r.PathValue("id"))
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	text, cut, err := lastOf(f, 0, agentapi.MaxJobLog)
	if err != nil {
		http.Error(w, "the log cannot be read", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if cut > 0 {
		_, _ = fmt.Fprintf(w, "[The first %d bytes are left out. The whole log is in ~/%s in the igloo.]\n", cut, jobLogs) //nolint:gosec // G705: plain text, and a number
	}
	_, _ = io.WriteString(w, masker(s.secretValues())(text))
}

func (s *Server) openJobLog(w http.ResponseWriter, run string) (*os.File, bool) {
	if !agentapi.JobRunID.MatchString(run) {
		http.Error(w, "there is no such run", http.StatusNotFound)
		return nil, false
	}
	f, err := s.Jobs.openLog(run)
	if err != nil {
		http.Error(w, "there is no log of that run", http.StatusNotFound)
		return nil, false
	}
	return f, true
}

// lastOf reads f after from, and only the last most bytes of that, from the
// start of a line. It leaves f at what it read to, and says where in f the
// text starts.
func lastOf(f *os.File, from, most int64) (text string, at int64, err error) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return "", 0, err
	}
	at = max(min(max(from, 0), size), size-most)
	if _, err := f.Seek(at, io.SeekStart); err != nil {
		return "", 0, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, most))
	text = string(raw)
	if at > from {
		if _, rest, ok := strings.Cut(text, "\n"); ok {
			at += int64(len(text) - len(rest))
			text = rest
		}
	}
	return text, at, err
}

// jobStream is GET /logs/stream for a run's unit: its output is in its log,
// not the journal. It ends with the run.
func (s *Server) jobStream(w http.ResponseWriter, r *http.Request, run string, follow bool) {
	f, ok := s.openJobLog(w, run)
	if !ok {
		return
	}
	defer func() { _ = f.Close() }()
	unit := agentapi.JobUnit(run)
	s.fileStream(w, r, f, true, func() bool {
		return follow && slices.ContainsFunc(s.Jobs.going(), func(g agentapi.RunningJob) bool { return g.ID == run })
	}, plainLines(unit))
}

// plainLines reads the output of a program, which says neither a line's time nor
// its level.
func plainLines(unit string) func(line string) (agentapi.LogLine, bool) {
	return func(line string) (agentapi.LogLine, bool) {
		line = strings.TrimSuffix(line, "\r")
		line = line[strings.LastIndexByte(line, '\r')+1:] // a progress bar writes over itself
		return agentapi.LogLine{Unit: unit, Level: "INFO", TS: time.Now().UTC(), Msg: line}, true
	}
}

// logFileEvery is how often a followed log file is looked at.
const logFileEvery = 500 * time.Millisecond

// fileStream sends a log file as JSON lines, as logStream does the journal: its
// last lines, or all of them, and while more says so what is added. read makes
// a line of the text, or leaves it out.
func (s *Server) fileStream(w http.ResponseWriter, r *http.Request, f *os.File, last bool, more func() bool, read func(line string) (agentapi.LogLine, bool)) {
	var text string
	if last {
		var err error
		if text, _, err = lastOf(f, 0, 1<<20); err != nil {
			http.Error(w, "the log cannot be read", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	flusher, _ := w.(http.Flusher)
	enc, mask := json.NewEncoder(w), masker(s.secretValues())
	send := func(lines []string) bool {
		for _, line := range lines {
			l, ok := read(line)
			if !ok {
				continue
			}
			l.Msg = mask(shortLine(l.Msg))
			if enc.Encode(l) != nil {
				return false
			}
		}
		if flusher != nil && len(lines) > 0 {
			flusher.Flush()
		}
		return true
	}
	lines := strings.Split(text, "\n")
	text = lines[len(lines)-1] // not a whole line yet
	lines = lines[:len(lines)-1]
	if !send(lines[max(0, len(lines)-agentapi.LogBacklog):]) {
		return
	}
	buf := make([]byte, 64<<10)
	for {
		going := more() // asked before the last read
		n, _ := f.Read(buf)
		text += string(buf[:n])
		switch {
		case n > 0:
			lines := strings.Split(text, "\n")
			if text = lines[len(lines)-1]; len(text) > 4*agentapi.MaxLogLine {
				lines, text = append(lines, ""), "" // a line without an end
			}
			if !send(lines[:len(lines)-1]) {
				return
			}
			continue
		case !going:
			if text != "" {
				send([]string{text})
			}
			return
		}
		if info, err := f.Stat(); err == nil { // emptied by its owner
			if at, err := f.Seek(0, io.SeekCurrent); err == nil && info.Size() < at {
				_, _ = f.Seek(0, io.SeekStart)
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(logFileEvery):
		}
	}
}

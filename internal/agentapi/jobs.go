package agentapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// JobStart is POST /jobs/start (spec §23.3): one run of a job, as the dev
// user, in a systemd unit of its own. Argv is a program and its arguments,
// never a shell line. Asking again for a run the agent has is harmless.
type JobStart struct {
	// ID is the run's; the unit is JobUnit(ID).
	ID      string            `json:"id"`
	Argv    []string          `json:"argv"`
	Workdir string            `json:"workdir"`
	Env     map[string]string `json:"env,omitempty"`
	// TimeoutSeconds stops the run (RuntimeMaxSec), and MemoryBytes is the
	// most memory it may use (MemoryMax).
	TimeoutSeconds int   `json:"timeout_s"`
	MemoryBytes    int64 `json:"memory_bytes"`
	// Outputs are patterns, relative to Workdir, of the files to list when
	// the run ends.
	Outputs []string `json:"outputs,omitempty"`
	// KeepLogDays is how long the logs of ended runs stay in the igloo; 0
	// keeps them all, for an igloo on legal hold.
	KeepLogDays int `json:"keep_log_days"`
}

// JobUnit is the systemd unit of a run, as LogUnit allows it.
func JobUnit(run string) string { return "iglu-job-" + run }

// JobLogDir holds a file of output for each run (spec §23.3).
const JobLogDir = "/home/dev/.iglu/jobs"

// JobLogPath is where a run's output is kept in the igloo.
func JobLogPath(run string) string { return JobLogDir + "/" + run + ".log" }

// JobWork is the folder jobs run in or below, and list files from.
const JobWork = "/home/dev/work"

// MaxJobLog is how much of a log GET /jobs/{id}/log gives: its last 10 MB.
const MaxJobLog = 10 << 20

// MaxJobOutputs is how many output files a run lists.
const MaxJobOutputs = 200

// JobRunID is a run's id: a UUID.
var JobRunID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

var jobEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// Check refuses a run the agent must not start.
func (j JobStart) Check() error {
	switch {
	case !JobRunID.MatchString(j.ID):
		return errors.New("the run has no usable id")
	case j.TimeoutSeconds < 1 || j.MemoryBytes < 1:
		return errors.New("the run needs a time limit and a memory limit")
	}
	return errors.Join(CheckJobCommand(j.Argv, j.Workdir, j.Env), CheckJobOutputs(j.Outputs))
}

// InWork is a file or folder as people name it, in the form that Iglu keeps for
// both kinds of igloo: a full path, one of Windows too, or one inside the work
// folder with slashes of either kind.
func InWork(p string) string {
	if strings.HasPrefix(p, "/") {
		return path.Clean(p)
	}
	p = strings.ReplaceAll(p, `\`, "/")
	home := strings.ReplaceAll(WindowsHome, `\`, "/")
	switch {
	case strings.HasPrefix(p, "/"): // the root of a drive, or a network share
		return path.Clean(p)
	case len(p) >= len(home) && strings.EqualFold(p[:len(home)], home) && (len(p) == len(home) || p[len(home)] == '/'):
		return path.Join(path.Dir(JobWork), p[len(home):])
	case len(p) > 2 && p[1:3] == ":/": // elsewhere in Windows
		return p
	}
	return path.Join(JobWork, p)
}

// CheckJobCommand refuses a program, a folder or variables that a job, or the
// process Iglu keeps running for a hosted site, cannot have. Iglu checks with
// it when one is saved, and the agent each time it is sent.
func CheckJobCommand(argv []string, workdir string, env map[string]string) error {
	size := 0
	for i, a := range argv {
		size += len(a) + 1
		switch {
		case strings.ContainsRune(a, 0):
			return errors.New("an argument holds a NUL character")
		case i == 0 && strings.TrimSpace(a) == "":
			return errors.New("name the program to run")
		case i == 0 && (strings.HasPrefix(a, "-") || strings.Contains(a, "=")):
			return fmt.Errorf("%q is not a program's name", a) // env would read it as an option or a variable
		}
	}
	switch {
	case len(argv) == 0:
		return errors.New("name the program to run")
	case len(argv) > 256 || size > 64<<10:
		return errors.New("a command takes at most 256 arguments, and 64 KB of them")
	case workdir != JobWork && !strings.HasPrefix(workdir, JobWork+"/") || path.Clean(workdir) != workdir || strings.ContainsAny(workdir, "\x00\r\n"):
		return errors.New("the folder must be the work folder or one inside it")
	case len(env) > 64:
		return errors.New("at most 64 environment variables can be set")
	}
	for k, v := range env {
		if !jobEnvName.MatchString(k) {
			return fmt.Errorf("%q is not a name an environment variable can have", k)
		}
		if len(v) > 4096 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("the value of %s is longer than 4,096 characters or holds a NUL character", k)
		}
	}
	return nil
}

// CheckJobOutputs refuses patterns that are not ones, or that lead out of
// the job's folder.
func CheckJobOutputs(patterns []string) error {
	if len(patterns) > 20 {
		return errors.New("a job lists at most 20 patterns of output files")
	}
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil || p == "" || len(p) > 255 || path.IsAbs(p) || path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "\x00\r\n") {
			return fmt.Errorf("%q is not a pattern of files inside the job's folder, such as out/*.csv", p)
		}
	}
	return nil
}

// JobFile is a file a run made, by its path relative to the work folder.
type JobFile struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// What the agent reports a run did.
const (
	JobStarted   = "started"
	JobHeartbeat = "heartbeat"
	JobEnded     = "ended"
)

// JobBeat is how often the agent says a run is still going (spec §23.3).
const JobBeat = 30 * time.Second

// JobEvent is what the agent sends to POST /internal/job-events (spec §23.3;
// api/openapi.yaml JobEvent). An end is sent until Iglu takes it.
type JobEvent struct {
	Run   string `json:"run_id"`
	Event string `json:"event"`
	// Result is how an ended run went: succeeded, failed, timed_out or
	// cancelled. ExitCode is the program's, when it ended by itself.
	Result   string    `json:"result,omitempty"`
	ExitCode *int      `json:"exit_code,omitempty"`
	Reason   string    `json:"reason,omitempty"`
	Outputs  []JobFile `json:"outputs,omitempty"`
}

// Ending is how the run of e ended and, where it needs one, the reason in
// words. minutes is the run's time limit.
func (e JobEvent) Ending(minutes int) (status, why string) {
	switch {
	case e.Result == "succeeded":
		return "succeeded", ""
	case e.Result == "timed_out":
		return "timed_out", fmt.Sprintf("It was still running after %d minutes, its limit.", minutes)
	case e.Result == "cancelled":
		return "cancelled", e.Reason
	case e.Reason != "":
		return "failed", e.Reason
	case e.ExitCode == nil:
		return "failed", "It did not end by itself."
	}
	switch *e.ExitCode {
	case 127:
		return "failed", "The program was not found in the igloo."
	case 126:
		return "failed", "The program could not be started: it may not be executable."
	case 137:
		return "failed", "It was killed, most likely for using more memory than it may (90% of the igloo's)."
	}
	return "failed", fmt.Sprintf("It ended with exit code %d.", *e.ExitCode)
}

// RunningJob is a run in GET /status.
type RunningJob struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
}

// StartJob implements POST /jobs/start.
func (c *Client) StartJob(ctx context.Context, j JobStart) error {
	return c.do(ctx, http.MethodPost, "/jobs/start", j, nil)
}

// CancelJob implements POST /jobs/{id}/cancel: the run's unit is stopped. A
// run the agent does not have is no error.
func (c *Client) CancelJob(ctx context.Context, run string) error {
	return c.do(ctx, http.MethodPost, "/jobs/"+run+"/cancel", nil, nil)
}

// FreezeJobs implements POST /jobs/freeze: every run is stopped where it
// stands (SIGSTOP), so it can be examined (spec §15.2).
func (c *Client) FreezeJobs(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/jobs/freeze", nil, nil)
}

// JobLog implements GET /jobs/{id}/log: the last MaxJobLog bytes of the run's
// output with secrets masked. It is empty for a run that wrote none, and
// Refused with 404 for one whose log is gone.
func (c *Client) JobLog(ctx context.Context, run string) ([]byte, error) {
	resp, err := c.send(ctx, c.hc, http.MethodGet, "/jobs/"+run+"/log", "", nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	return io.ReadAll(io.LimitReader(resp.Body, 2*MaxJobLog)) // masking may lengthen it
}

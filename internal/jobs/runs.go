package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Run is one run of a job.
type Run struct {
	store.JobRun
	Outputs []agentapi.JobFile
}

func runView(r store.JobRun) Run {
	out := Run{JobRun: r, Outputs: []agentapi.JobFile{}}
	_ = json.Unmarshal(r.OutputFilesJson, &out.Outputs) // written by this package
	return out
}

// maxQueued is how many runs of a job that queues may wait at once: a
// schedule quicker than its job would add to the queue for ever.
const maxQueued = 5

// Start asks for a run of a job now. trigger is manual, or api for a call
// with a token.
func (s *Service) Start(ctx context.Context, by audit.Actor, j store.Job, ig store.Igloo, trigger string) (Run, error) {
	var out store.JobRun
	err := s.owned(ctx, ig.OwnerID, func(q *store.Queries, tx pgx.Tx) error {
		l, err := s.limits(ctx, q, ig, j.ID)
		if err != nil {
			return err
		}
		if l.Jobs == "off" {
			return refuse("not_allowed", "%s", l.Why)
		}
		open, err := q.OpenRunsOfJob(ctx, j.ID)
		if err != nil {
			return err
		}
		if no := full(j, len(open)); no != "" {
			return refuse("running", "%s", no)
		}
		out, err = q.InsertJobRun(ctx, store.InsertJobRunParams{JobID: j.ID, IglooID: ig.ID, OwnerID: ig.OwnerID, Status: "queued", Trigger: trigger, IglooWas: settledAs(ig.Status)})
		if err != nil {
			return err
		}
		return s.record(ctx, tx, by, "job.run", j, map[string]any{"run": out.ID.String(), "trigger": trigger})
	})
	if err == nil {
		s.Wake()
	}
	return runView(out), err
}

// full says why a job with open runs going takes no more, or "".
func full(j store.Job, open int) string {
	switch {
	case open == 0, j.Concurrency == "queue" && open <= maxQueued:
		return ""
	case j.Concurrency == "queue":
		return fmt.Sprintf("%s already has %d runs waiting.", j.Name, maxQueued)
	default:
		return j.Name + " was still running."
	}
}

// settledAs is where an igloo on its way somewhere ends up.
func settledAs(status string) string {
	switch status {
	case "starting":
		return "running"
	case "stopping":
		return "stopped"
	case "saving": // or an autosave, after which it runs on: nothing starts it for the job then
		return "saved"
	}
	return status
}

// RunOf returns one run and its job and igloo.
func (s *Service) RunOf(ctx context.Context, id string) (Run, store.Job, store.Igloo, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Run{}, store.Job{}, store.Igloo{}, ErrNotFound
	}
	q := store.New(s.pool)
	r, err := q.JobRunByID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return Run{}, store.Job{}, store.Igloo{}, err
	}
	j, err := q.JobByID(ctx, r.JobID)
	if err != nil {
		return Run{}, store.Job{}, store.Igloo{}, err
	}
	ig, err := q.IglooByID(ctx, r.IglooID)
	return runView(r), j, ig, err
}

// History lists a job's runs, newest first.
func (s *Service) History(ctx context.Context, job pgtype.UUID) ([]Run, error) {
	rows, err := store.New(s.pool).RunsOfJob(ctx, store.RunsOfJobParams{JobID: job, MaxRows: 100})
	out := make([]Run, 0, len(rows))
	for _, r := range rows {
		out = append(out, runView(r))
	}
	return out, err
}

// Log is the end of a run's output, read from the igloo (spec §23.3).
func (s *Service) Log(ctx context.Context, r Run, ig store.Igloo) ([]byte, error) {
	if ig.Status != "running" {
		return nil, refuse("not_running", "The log is kept in the igloo. Start the igloo to read it.")
	}
	if !r.SentAt.Valid {
		return []byte{}, nil // nothing ran, so nothing was written
	}
	agent, err := s.Igloos.AgentOf(ig)
	if err != nil {
		return nil, err
	}
	out, err := agent.JobLog(ctx, r.ID.String())
	var no *agentapi.Refused
	if errors.As(err, &no) {
		return nil, refuse("no_log", "The log of this run is no longer in the igloo.")
	}
	return out, err
}

// Cancel ends a run that has not ended: its program is stopped, or it never
// starts. why is empty when its owner asks.
func (s *Service) Cancel(ctx context.Context, by audit.Actor, id, why string) (Run, error) {
	r, j, ig, err := s.RunOf(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if r.EndedAt.Valid {
		return Run{}, refuse("ended", "This run has ended already.")
	}
	reason := why
	if reason == "" {
		reason = "Cancelled by its owner."
		if by.UserID != ig.OwnerID.String() {
			reason = "Cancelled by an administrator."
		}
	}
	ended, err := s.cut(ctx, by, r.JobRun, j, ig, "cancelled", reason)
	return runView(ended), err
}

// cut ends a run before its own end, takes back the start its igloo waits for
// on its account, and has the igloo stop its program. The
// end is recorded first: the agent's own report of it says neither who asked
// nor why. An igloo that does not answer stops the program at its next
// report, which is told that the run is over.
func (s *Service) cut(ctx context.Context, by audit.Actor, r store.JobRun, j store.Job, ig store.Igloo, status, why string) (store.JobRun, error) {
	if ig.WaitAction.Valid {
		alone, err := store.New(s.pool).StartIsForRun(ctx, store.StartIsForRunParams{IglooID: ig.ID, ID: r.ID})
		if err != nil {
			return r, err
		}
		if alone {
			var no *igloos.Refusal
			if _, err := s.Igloos.CancelWait(ctx, ig.ID.String(), audit.Event{Actor: by}); err != nil && !errors.As(err, &no) {
				return r, err
			}
		}
	}
	ended, err := s.end(ctx, by, r, j, status, why, nil, nil)
	if err != nil || !r.SentAt.Valid || !slices.Contains([]string{"running", "saving"}, ig.Status) {
		return ended, err
	}
	agent, err := s.Igloos.AgentOf(ig)
	if err == nil {
		err = agent.CancelJob(ctx, r.ID.String())
	}
	if err != nil {
		slog.WarnContext(ctx, "an igloo did not stop a run yet", "event", "job.stop_failed", "run_id", r.ID.String(), "error", err.Error())
	}
	return ended, nil
}

// CancelAll cancels every run of an igloo that has not ended, for Finish
// with "Cancel jobs and save" (spec §12.8).
func (s *Service) CancelAll(ctx context.Context, by audit.Actor, igloo pgtype.UUID, why string) error {
	q := store.New(s.pool)
	open, err := q.OpenRunsOfIgloo(ctx, igloo)
	if err != nil {
		return err
	}
	if err := q.SettleOpenRunsOfIgloo(ctx, store.SettleOpenRunsOfIglooParams{IglooID: igloo, At: s.at()}); err != nil {
		return err
	}
	var errs []error
	for _, r := range open {
		var no *Refusal
		if _, err := s.Cancel(ctx, by, r.ID.String(), why); err != nil && (!errors.As(err, &no) || no.Code != "ended") {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Running counts the runs of each of igloos that have not ended.
func (s *Service) Running(ctx context.Context, igloos []pgtype.UUID) (map[pgtype.UUID]int, error) {
	rows, err := store.New(s.pool).OpenRunCounts(ctx, igloos)
	out := make(map[pgtype.UUID]int, len(rows))
	for _, r := range rows {
		out[r.IglooID] = int(r.Runs)
	}
	return out, err
}

// ErrOver means the run a report is about has ended, as far as Iglu knows:
// the agent stops what may be left of it.
var ErrOver = errors.New("jobs: the run is over")

// Report takes what the agent in igloo says about a run (spec §23.3).
func (s *Service) Report(ctx context.Context, igloo string, e agentapi.JobEvent) error {
	r, j, _, err := s.RunOf(ctx, e.Run)
	if err != nil {
		return err
	}
	if r.IglooID.String() != igloo {
		return ErrNotFound // an igloo speaks for its own runs alone
	}
	switch e.Event {
	case agentapi.JobStarted, agentapi.JobHeartbeat:
		_, err := store.New(s.pool).SetRunBeat(ctx, store.SetRunBeatParams{ID: r.ID, IglooID: r.IglooID, At: s.at()})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrOver
		}
		return err
	case agentapi.JobEnded:
		if r.EndedAt.Valid {
			return nil // said before, or cancelled meanwhile
		}
		status, why := ending(j, e)
		_, err := s.end(ctx, jobActor, r.JobRun, j, status, why, e.ExitCode, e.Outputs)
		return err
	}
	return fmt.Errorf("jobs: %q is not an event of a run", e.Event)
}

// ending is a run's last status and, where it needs one, the reason in words.
func ending(j store.Job, e agentapi.JobEvent) (status, why string) {
	switch e.Result {
	case "succeeded":
		return "succeeded", ""
	case "timed_out":
		return "timed_out", fmt.Sprintf("It was still running after %d minutes, its limit.", j.TimeoutMinutes)
	case "cancelled":
		return "cancelled", e.Reason
	}
	switch {
	case e.Reason != "":
		return "failed", e.Reason
	case e.ExitCode == nil:
		return "failed", "It did not end by itself."
	case *e.ExitCode == 127 && j.Type == Notebook:
		return "failed", "Papermill is not installed in this igloo. Use the Python data template, or install it."
	case *e.ExitCode == 127:
		return "failed", "The program was not found in the igloo."
	case *e.ExitCode == 126:
		return "failed", "The program could not be started: it may not be executable."
	case *e.ExitCode == 137:
		return "failed", "It was killed, most likely for using more memory than a job may (90% of the igloo's)."
	}
	return "failed", fmt.Sprintf("It ended with exit code %d.", *e.ExitCode)
}

// jobActor is who starts igloos for jobs, and ends runs.
var jobActor = audit.Actor{Display: "Iglu (jobs)"}

func (s *Service) at() pgtype.Timestamptz { return pgtype.Timestamptz{Time: s.Now(), Valid: true} }

// end records how a run ended, tells its owner if they asked, and has a pass
// see to what comes after.
func (s *Service) end(ctx context.Context, by audit.Actor, r store.JobRun, j store.Job, status, why string, exit *int, outputs []agentapi.JobFile) (store.JobRun, error) {
	if outputs == nil {
		outputs = []agentapi.JobFile{}
	}
	files, err := json.Marshal(outputs[:min(len(outputs), agentapi.MaxJobOutputs)])
	if err != nil {
		return r, err
	}
	code := pgtype.Int4{}
	if exit != nil {
		code = pgtype.Int4{Int32: int32(*exit), Valid: true} //nolint:gosec // an exit code
	}
	var ended store.JobRun
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		ended, err = store.New(tx).EndJobRun(ctx, store.EndJobRunParams{ID: r.ID, Status: status, Reason: why, ExitCode: code, OutputFilesJson: files, At: s.at()})
		if err != nil {
			return err
		}
		action, d := "job.finish", map[string]any{"run": r.ID.String(), "status": status, "trigger": r.Trigger}
		if status == "cancelled" {
			action = "job.cancel"
		}
		if exit != nil {
			d["exit_code"] = *exit
		}
		if why != "" {
			d["reason"] = why
		}
		return s.record(ctx, tx, by, action, j, d)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return store.New(s.pool).JobRunByID(ctx, r.ID) // it ended meanwhile, which stands
	}
	if err != nil {
		return r, err
	}
	s.tell(ctx, j, ended, by)
	s.Wake()
	return ended, nil
}

// The kinds of notice jobs send (internal/notify).
const (
	NoticeFinished = "job.finished"
	NoticeFailed   = "job.failed"
)

// tell sends the owner the notice of an ended run that the job asks for.
func (s *Service) tell(ctx context.Context, j store.Job, r store.JobRun, by audit.Actor) {
	owner := j.OwnerID.String()
	if s.Notify == nil || by.UserID == owner { // they did it themselves
		return
	}
	n := Notice{Kind: NoticeFailed, Severity: "warning", Body: r.Reason, Link: "/igloos/" + j.IglooID.String() + "?tab=jobs&job=" + j.ID.String() + "&run=" + r.ID.String()}
	want := "failure"
	switch r.Status {
	case "succeeded":
		want, n.Kind, n.Severity, n.Title, n.Body = "success", NoticeFinished, "info", j.Name+" finished", took(r)
	case "failed":
		n.Title = j.Name + " failed"
	case "timed_out":
		n.Title = j.Name + " ran out of time"
	case "cancelled":
		n.Title = j.Name + " was cancelled"
	case "skipped":
		n.Title = j.Name + " did not run"
		n.Once = "job:" + j.ID.String() + "/skipped:" + s.Now().UTC().Format(time.DateOnly) // one a day, however often it is due
	}
	if slices.Contains(j.NotifyOn, want) {
		s.Notify(ctx, owner, n)
	}
}

func took(r store.JobRun) string {
	d := r.EndedAt.Time.Sub(r.StartedAt.Time).Round(time.Second)
	if !r.StartedAt.Valid || d < 0 {
		return ""
	}
	return "It took " + d.String() + "."
}

package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// passKey names the advisory lock that lets one Iglu instance run a pass at
// a time: "iglujobs" in ASCII.
const passKey int64 = 0x69676c756a6f6273

// PassEvery is how often a pass looks at schedules and runs. The spec asks
// for 30 s; runs move on sooner this way when another instance took a wake.
const PassEvery = 10 * time.Second

// lostAfter is how long a run may go unheard of, or an igloo's agent not
// take one, before the run is given up.
const lostAfter = 10 * time.Minute

// Pass enqueues what is due, moves every open run on, and does what igloos
// are to do once their runs have ended (spec §23.3). One run's failure is
// logged and does not stop the others.
func (s *Service) Pass(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", passKey).Scan(&mine); err != nil || !mine {
			return err
		}
		return errors.Join(s.enqueueDue(ctx), s.advance(ctx), s.finishAfter(ctx), s.settle(ctx))
	})
}

// enqueueDue enqueues a run for every schedule whose time has come. A time
// missed by up to the grace period (Iglu was down) runs once, however many
// were missed; a later one is recorded as skipped.
func (s *Service) enqueueDue(ctx context.Context) error {
	now := s.Now()
	due, err := store.New(s.pool).DueJobs(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	if err != nil || len(due) == 0 {
		return err
	}
	grace := 60
	if err := s.Settings.Decode("jobs.missed_run_grace_minutes", &grace); err != nil {
		return err
	}
	for _, j := range due {
		if err := s.enqueue(ctx, j, now, time.Duration(grace)*time.Minute); err != nil {
			slog.ErrorContext(ctx, "a scheduled job could not be enqueued", "event", "job.enqueue_failed", "job_id", j.ID.String(), "error", err.Error())
		}
	}
	return nil
}

func (s *Service) enqueue(ctx context.Context, j store.Job, now time.Time, grace time.Duration) error {
	sch, err := ParseSchedule(j.ScheduleCron, j.Tz, j.StartsOn, j.EndsOn)
	if err != nil {
		return err
	}
	at, missed := sch.Latest(j.NextRunAt.Time, now)
	next, more := sch.Next(now)
	var skipped store.JobRun
	err = s.owned(ctx, j.OwnerID, func(q *store.Queries, tx pgx.Tx) error {
		if err := q.SetJobNextRun(ctx, store.SetJobNextRunParams{ID: j.ID, NextRunAt: pgtype.Timestamptz{Time: next, Valid: more}, ScheduleCron: j.ScheduleCron, Tz: j.Tz}); err != nil {
			return err
		}
		ig, err := q.IglooByID(ctx, j.IglooID)
		if err != nil {
			return err
		}
		open, err := q.OpenRunsOfJob(ctx, j.ID)
		if err != nil {
			return err
		}
		run := store.InsertJobRunParams{JobID: j.ID, IglooID: j.IglooID, OwnerID: j.OwnerID, Status: "queued", Trigger: "schedule",
			DueAt: pgtype.Timestamptz{Time: at, Valid: true}, IglooWas: settledAs(ig.Status)}
		why := full(j, len(open))
		if late := now.Sub(at); late > grace {
			why = "Iglu was not running when it was due."
			if missed > 1 {
				why = fmt.Sprintf("Iglu was not running the last %d times it was due.", missed)
			}
		}
		if why == "" && ig.FinishAfterJobs != nil { // which a quick schedule would put off for ever
			why = "Its igloo was to be finished once the jobs already running had ended."
		}
		if why != "" {
			run.Status, run.Reason, run.EndedAt = "skipped", why, pgtype.Timestamptz{Time: now, Valid: true}
		}
		r, err := q.InsertJobRun(ctx, run)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // recorded already
		}
		if err != nil {
			return err
		}
		d := map[string]any{"run": r.ID.String(), "trigger": "schedule", "due_at": at}
		if why == "" {
			return s.record(ctx, tx, jobActor, "job.run", j, d)
		}
		skipped, d["status"], d["reason"] = r, "skipped", why
		return s.record(ctx, tx, jobActor, "job.finish", j, d)
	})
	if err == nil && skipped.ID.Valid {
		s.tell(ctx, j, skipped, jobActor)
	}
	return err
}

// under counts a person's runs that hold one of their jobs.max_concurrent_jobs:
// the program runs, or the igloo starts for it.
func under(r store.JobRun) bool { return r.Status != "queued" || r.StartAskedAt.Valid }

// advance moves every open run on: into the igloo when its turn has come, or
// to its end when it can no longer run.
func (s *Service) advance(ctx context.Context) error {
	open, err := store.New(s.pool).OpenJobRuns(ctx)
	if err != nil {
		return err
	}
	going := map[pgtype.UUID]int{} // by owner
	busy := map[pgtype.UUID]bool{} // by job
	for _, o := range open {
		if under(o.JobRun) {
			going[o.JobRun.OwnerID]++
			busy[o.JobRun.JobID] = true
		}
	}
	for _, o := range open {
		r := o.JobRun
		var err error
		switch status, no := s.ruledOut(ctx, o); {
		case status != "":
			err = s.stop(ctx, o, status, no)
		case r.Status == "running":
			if s.lost(r.HeartbeatAt.Time) && o.Igloo.Status == "running" {
				err = s.stop(ctx, o, "failed", "The igloo said nothing about the job for 10 minutes.")
			}
		case !under(r) && busy[r.JobID]:
			err = s.waits(ctx, r, "Waiting for the run before it to end.")
		default:
			started := under(r)
			if err = s.move(ctx, o, going[r.OwnerID]); err == nil && !started {
				if now, getErr := store.New(s.pool).JobRunByID(ctx, r.ID); getErr == nil && !now.EndedAt.Valid && under(now) {
					going[r.OwnerID]++
					busy[r.JobID] = true
				}
			}
		}
		if err != nil {
			slog.ErrorContext(ctx, "a run could not be moved on", "event", "job.run_failed", "run_id", r.ID.String(), "error", err.Error())
		}
	}
	return nil
}

// lost says whether nothing was heard since at for too long. A server that
// has just begun has not heard anything yet.
func (s *Service) lost(at time.Time) bool {
	if at.Before(s.began) {
		at = s.began
	}
	return s.Now().Sub(at) > lostAfter
}

// ruledOut says how a run ends that cannot go on or start, and why; "" when
// it can.
func (s *Service) ruledOut(ctx context.Context, o store.OpenJobRunsRow) (status, why string) {
	// A run already sent to the igloo is cut short; one that is not is skipped.
	cut, broken := "skipped", "skipped"
	if o.JobRun.SentAt.Valid {
		cut, broken = "cancelled", "failed"
	}
	still := slices.Contains([]string{"stopped", "saved"}, o.Igloo.Status)
	switch {
	case o.OwnerStatus != "active":
		return cut, "The account of the igloo's owner is suspended."
	case o.Igloo.OwnerID != o.JobRun.OwnerID:
		return cut, "The igloo has a new owner."
	case o.Igloo.Status == "quarantined":
		return cut, "The igloo is under review by IT."
	case o.Igloo.Status == "deleting":
		return cut, "The igloo was deleted."
	case o.Igloo.Status == "error":
		return broken, "The igloo stopped with an error."
	case o.JobRun.SentAt.Valid && still:
		return broken, "The igloo stopped before the job ended."
	case o.JobRun.SentAt.Valid:
		return "", ""
	case o.Igloo.NetworkCutAt.Valid: // the first step of a quarantine
		return "skipped", "The igloo's network was cut by IT."
	case o.JobRun.StartAskedAt.Valid && still && !o.Igloo.WaitAction.Valid:
		return "skipped", strings.TrimSpace("The igloo did not start. " + o.Igloo.Error)
	}
	l, err := s.limits(ctx, store.New(s.pool), o.Igloo, o.Job.ID)
	switch {
	case err != nil:
		slog.ErrorContext(ctx, "a job's limits could not be read", "event", "job.limits_failed", "job_id", o.Job.ID.String(), "error", err.Error())
	case l.Jobs == "off":
		return "skipped", l.Why
	case o.JobRun.Trigger == "schedule" && l.Jobs != Scheduled:
		return "skipped", "Schedules are no longer allowed here."
	}
	if s.Frozen != nil {
		msg, err := s.Frozen(ctx, o.Igloo.OwnerID, o.Igloo.TemplateID)
		if err != nil {
			slog.ErrorContext(ctx, "a freeze could not be read", "event", "job.freeze_failed", "job_id", o.Job.ID.String(), "error", err.Error())
		} else if msg != "" {
			return "skipped", "Iglu is frozen: " + msg
		}
	}
	// A budget's hard stop holds jobs too, in an igloo that already runs as
	// well (spec §23.3).
	if s.Budget != nil && !o.Igloo.Practice {
		msg, err := s.Budget(ctx, o.Igloo.OwnerID, o.Igloo.BillingGroupID)
		if err != nil {
			slog.ErrorContext(ctx, "a budget could not be read", "event", "job.budget_failed", "job_id", o.Job.ID.String(), "error", err.Error())
		} else if msg != "" {
			return "skipped", msg
		}
	}
	return "", ""
}

// stop ends a run for a reason of Iglu's own.
func (s *Service) stop(ctx context.Context, o store.OpenJobRunsRow, status, why string) error {
	_, err := s.cut(ctx, jobActor, o.JobRun, o.Job, o.Igloo, status, why)
	return err
}

func (s *Service) waits(ctx context.Context, r store.JobRun, why string) error {
	return store.New(s.pool).SetRunWaiting(ctx, store.SetRunWaitingParams{ID: r.ID, Reason: why})
}

// move takes one run a step further: it starts its igloo, or the job in it.
// going is how many of the owner's runs are under way.
func (s *Service) move(ctx context.Context, o store.OpenJobRunsRow, going int) error {
	r, ig := o.JobRun, o.Igloo
	if !under(r) {
		l, err := s.limits(ctx, store.New(s.pool), ig, o.Job.ID)
		if err != nil {
			return err
		}
		if going >= l.MaxConcurrent {
			return s.waits(ctx, r, fmt.Sprintf("Waiting for another of your jobs to end: your policies allow %d at once.", l.MaxConcurrent))
		}
	}
	switch ig.Status {
	case "running":
		return s.send(ctx, o)
	case "stopped", "saved":
		return s.wakeIgloo(ctx, o)
	case "waiting": // a new igloo in the queue
		return s.waits(ctx, r, "Waiting for the igloo to be created.")
	}
	return nil // on its way somewhere: the next pass sees where
}

// wakeIgloo starts a stopped or saved igloo for a run, through admission
// (spec §12.9), or shows what it waits for. A start someone else asked for
// is not the run's: it waits along.
func (s *Service) wakeIgloo(ctx context.Context, o store.OpenJobRunsRow) error {
	r, ig := o.JobRun, o.Igloo
	asked := r.StartAskedAt.Valid
	if !ig.WaitAction.Valid {
		asked = true
		var err error
		ig, err = s.Igloos.Start(ctx, ig.ID.String(), audit.Event{Actor: jobActor, Details: map[string]any{"reason": "job", "job": o.Job.ID.String(), "run": r.ID.String()}})
		var no *igloos.Refusal
		var busy *igloos.Busy
		switch {
		case errors.As(err, &no):
			return s.stop(ctx, o, "skipped", no.Message)
		case errors.As(err, &busy):
			return nil
		case err != nil:
			return err
		}
	}
	why := "Starting the igloo."
	if ig.WaitAction.Valid {
		why = "Waiting for capacity to start the igloo."
		if ig.WaitReason != "" {
			why = "Waiting for capacity to start the igloo: " + ig.WaitReason
		}
	}
	if !asked {
		return s.waits(ctx, r, why)
	}
	if r.StartAskedAt.Valid && r.Reason == why {
		return nil
	}
	return store.New(s.pool).SetRunIglooAsked(ctx, store.SetRunIglooAskedParams{ID: r.ID, At: s.at(), Reason: why})
}

// send hands a run to the igloo's agent. The agent starts a run once, so one
// whose answer was lost is sent again.
func (s *Service) send(ctx context.Context, o store.OpenJobRunsRow) error {
	r, j := o.JobRun, view(o.Job)
	if r.SentAt.Valid && s.lost(r.SentAt.Time) {
		return s.stop(ctx, o, "failed", "The igloo's agent did not answer for 10 minutes.")
	}
	l, err := s.limits(ctx, store.New(s.pool), o.Igloo, j.ID)
	if err != nil {
		return err
	}
	days := 30
	if err := s.Settings.Decode("jobs.log_retention_days", &days); err != nil {
		return err
	}
	if o.OnHold {
		days = 0 // the logs are evidence, in every igloo of the owner's
	}
	var size struct {
		MemoryMB int64 `json:"igloos.memory_mb"`
	}
	_ = json.Unmarshal(o.Igloo.SettingsJson, &size) // every igloo that was built has one
	id := r.ID.String()
	req := agentapi.JobStart{ID: id, Argv: j.Argv, Workdir: j.Workdir, Env: j.Env, Outputs: j.OutputFiles, KeepLogDays: days,
		// The policy may have come down since the job was saved.
		TimeoutSeconds: min(int(j.TimeoutMinutes), l.MaxHours*60) * 60, MemoryBytes: (max(size.MemoryMB, 512) << 20) / 10 * 9}
	if j.Type == Notebook {
		out := notebookOutput(j.NotebookPath.String, r.QueuedAt.Time)
		req.Argv = papermill(j.NotebookPath.String, out, j.Workdir, j.Params)
		if own := patternOf(out, j.Workdir); own != "" {
			req.Outputs = append([]string{own}, req.Outputs...) // the first, so it is always listed
		}
	}
	agent, err := s.Igloos.AgentOf(o.Igloo)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	if n, err := q.SetRunSent(ctx, store.SetRunSentParams{ID: r.ID, At: s.at(), LogRef: agentapi.JobLogPath(id)}); err != nil || n == 0 {
		return err // cancelled meanwhile
	}
	err = agent.StartJob(ctx, req)
	var no *agentapi.Refused
	if errors.As(err, &no) {
		why := "The igloo did not take the job: " + no.Message + "."
		if no.Status == http.StatusNotFound { // its agent has no such route
			why = "The igloo was made before Iglu ran jobs. Move it to the newest version of its template."
		}
		return s.stop(ctx, o, "failed", why)
	}
	if err != nil {
		return fmt.Errorf("the run is sent again: %w", err)
	}
	_, err = q.SetRunBeat(ctx, store.SetRunBeatParams{ID: r.ID, IglooID: r.IglooID, At: s.at()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // over already
	}
	return err
}

// notebookOutput is where a run writes its notebook: beside the one it runs,
// named for the run's start.
func notebookOutput(notebook string, at time.Time) string {
	return strings.TrimSuffix(notebook, ".ipynb") + "-" + at.UTC().Format("20060102-150405") + ".ipynb"
}

// patternOf is the output pattern of one file alone, or "" for a file that is
// not in the job's folder.
func patternOf(file, workdir string) string {
	rel, ok := strings.CutPrefix(file, workdir+"/")
	if !ok {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(rel)
}

// finishAfter does the Finish asked for with "Keep running until jobs
// finish" (spec §12.8), once they have.
func (s *Service) finishAfter(ctx context.Context) error {
	q := store.New(s.pool)
	waiting, err := q.IgloosToFinish(ctx)
	if err != nil {
		return err
	}
	for _, ig := range waiting {
		switch ig.Status {
		case "running":
		case "stopped", "saved", "error", "quarantined", "deleting": // no longer there to finish
			if err := q.ClearFinishAfterJobs(ctx, ig.ID); err != nil {
				return err
			}
			continue
		default:
			continue
		}
		var want igloos.LaterFinish
		if err := json.Unmarshal(ig.FinishAfterJobs, &want); err != nil {
			return err
		}
		by := audit.Event{Actor: jobActor, Details: map[string]any{"after_jobs": true, "asked_by": want.By}}
		_, err := s.Igloos.Finish(ctx, ig.ID.String(), igloos.Finish{Note: want.Note, Keep: want.Keep, Replace: want.Replace, Anyway: true}, by)
		var no *igloos.Refusal
		var busy *igloos.Busy
		if errors.As(err, &busy) {
			continue
		}
		if errors.As(err, &no) { // such as no room for a named save point since: keep the work all the same
			_, err = s.Igloos.ParkAs(ctx, ig.ID.String(), "its jobs have finished", by)
		}
		if err != nil {
			slog.ErrorContext(ctx, "an igloo could not be finished after its jobs", "event", "job.finish_after_failed", "igloo_id", ig.ID.String(), "error", err.Error())
			continue
		}
		if err := q.ClearFinishAfterJobs(ctx, ig.ID); err != nil {
			return err
		}
	}
	return nil
}

// settle does with each igloo whose last run has ended what that run's job
// says (spec §23.3, after-run).
func (s *Service) settle(ctx context.Context) error {
	q := store.New(s.pool)
	rows, err := q.UnsettledRuns(ctx)
	if err != nil {
		return err
	}
	for i := 0; i < len(rows); {
		n := i
		for n < len(rows) && rows[n].JobRun.IglooID == rows[i].JobRun.IglooID {
			n++
		}
		if err := s.settleIgloo(ctx, q, rows[i:n]); err != nil {
			slog.ErrorContext(ctx, "an igloo's jobs could not be settled", "event", "job.settle_failed", "igloo_id", rows[i].JobRun.IglooID.String(), "error", err.Error())
		}
		i = n
	}
	return nil
}

// settleIgloo settles the ended runs of one igloo, last ended first.
func (s *Service) settleIgloo(ctx context.Context, q *store.Queries, runs []store.UnsettledRunsRow) error {
	id := runs[0].JobRun.IglooID
	ig, err := q.IglooByID(ctx, id)
	if err != nil {
		return err
	}
	done := func() error {
		return q.SettleRunsOfIgloo(ctx, store.SettleRunsOfIglooParams{IglooID: id, At: s.at()})
	}
	switch ig.Status {
	case "running":
	case "stopped", "saved", "error", "quarantined", "deleting":
		return done()
	default:
		return nil // on its way somewhere: the next pass sees where
	}
	first, woken := runs[0].JobRun, false
	started := pgtype.Timestamptz{}
	for _, r := range runs {
		woken = woken || r.JobRun.StartAskedAt.Valid
		if r.JobRun.QueuedAt.Time.Before(first.QueuedAt.Time) {
			first = r.JobRun
		}
		if at := r.JobRun.StartedAt; at.Valid && (!started.Valid || at.Time.Before(started.Time)) {
			started = at
		}
	}
	if !started.Valid {
		started = ig.StatusAt // none ran: a person's use counts from the igloo's start
	}
	// The start itself counts as use, in the same moment.
	used := ig.LastActiveAt.Time.After(started.Time.Add(time.Second))
	by := audit.Event{Actor: jobActor, Details: map[string]any{"after_run": runs[0].AfterRun, "job": runs[0].JobRun.JobID.String(), "run": runs[0].JobRun.ID.String()}}
	// Only an igloo its jobs started goes back to where it was.
	back := runs[0].AfterRun == "return_to_previous" && woken && !used
	switch {
	case ig.FinishAfterJobs != nil:
		return nil // the Finish asked for comes first; what is left after it settles then
	case runs[0].AfterRun == "save_and_stop", back && first.IglooWas == "saved":
		_, err = s.Igloos.ParkAs(ctx, id.String(), "its job "+runs[0].Name+" has finished", by)
	case back && first.IglooWas == "stopped":
		_, err = s.Igloos.Stop(ctx, id.String(), by)
	default:
		// It stays, and the job's end counts as its last use.
		err = q.MarkIglooActive(ctx, store.MarkIglooActiveParams{ID: id, At: s.at()})
	}
	var busy *igloos.Busy
	if errors.As(err, &busy) {
		return nil
	}
	if err != nil {
		return err
	}
	return done()
}

// Prune forgets runs that ended longer ago than logs are kept.
func (s *Service) Prune(ctx context.Context) error {
	days := 30
	if err := s.Settings.Decode("jobs.log_retention_days", &days); err != nil {
		return err
	}
	_, err := store.New(s.pool).PruneJobRuns(ctx, pgtype.Timestamptz{Time: s.Now().AddDate(0, 0, -days), Valid: true})
	return err
}

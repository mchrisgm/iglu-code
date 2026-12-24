package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
)

var (
	noJob    = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such job."}}
	noJobRun = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such run."}}
)

// A refusal answers every job operation the same way.
func (r refused) VisitListIglooJobsResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitCreateIglooJobResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitListIglooNotebooksResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetJobResponse(w http.ResponseWriter) error             { return r.write(w) }
func (r refused) VisitUpdateJobResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitDeleteJobResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitRunJobResponse(w http.ResponseWriter) error             { return r.write(w) }
func (r refused) VisitCancelJobResponse(w http.ResponseWriter) error          { return r.write(w) }
func (r refused) VisitListJobRunsResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitGetJobRunLogResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitStreamJobRunLogResponse(w http.ResponseWriter) error    { return r.write(w) }

// jobRefusal turns a rule's refusal into a 409.
func jobRefusal(err error) (refused, bool) {
	var no *jobs.Refusal
	switch {
	case errors.As(err, &no):
		return refused{status: http.StatusConflict, body: Error{Error: no.Code, Message: no.Message}}, true
	case errors.Is(err, jobs.ErrNotFound):
		return noJob, true
	}
	return refused{}, false
}

// jobIgloo is the igloo behind a job request: the caller's own, or, for
// looking and cancelling, one an admin controls (spec §23.3: only the owner
// runs programs in it).
func (s *Server) jobIgloo(ctx context.Context, id string, ownerOnly bool, missing refused) (igloos.Igloo, identity.Session, *refused, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return igloos.Igloo{}, session, &notSignedIn, nil
	}
	if s.jobs == nil {
		return igloos.Igloo{}, session, &missing, nil
	}
	ig, _, may, err := s.iglooFor(ctx, session, id, "igloos.control")
	if err != nil {
		return ig, session, nil, err
	}
	if !may || ownerOnly && ig.OwnerID.String() != session.UserID {
		return ig, session, &missing, nil
	}
	return ig, session, nil, nil
}

// jobFor is the job behind a request, and what may run in its igloo.
func (s *Server) jobFor(ctx context.Context, id string, ownerOnly bool) (jobs.Job, igloos.Igloo, jobs.Limits, identity.Session, *refused, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return jobs.Job{}, igloos.Igloo{}, jobs.Limits{}, session, &notSignedIn, nil
	}
	if s.jobs == nil {
		return jobs.Job{}, igloos.Igloo{}, jobs.Limits{}, session, &noJob, nil
	}
	j, ig, l, err := s.jobs.Get(ctx, id)
	if errors.Is(err, jobs.ErrNotFound) {
		return j, ig, l, session, &noJob, nil
	}
	if err != nil {
		return j, ig, l, session, nil, err
	}
	_, _, no, err := s.jobIgloo(ctx, ig.ID.String(), ownerOnly, noJob)
	return j, ig, l, session, no, err
}

// ListIglooJobs lists an igloo's jobs (spec §23.4).
func (s *Server) ListIglooJobs(ctx context.Context, request ListIglooJobsRequestObject) (ListIglooJobsResponseObject, error) {
	ig, _, no, err := s.jobIgloo(ctx, request.Id.String(), false, noIgloo)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	list, l, err := s.jobs.Of(ctx, ig)
	if err != nil {
		return nil, err
	}
	return ListIglooJobs200JSONResponse{Jobs: jobsOut(list), Limits: jobLimits(l)}, nil
}

// CreateIglooJob saves a job in the caller's igloo.
func (s *Server) CreateIglooJob(ctx context.Context, request CreateIglooJobRequestObject) (CreateIglooJobResponseObject, error) {
	ig, session, no, err := s.jobIgloo(ctx, request.Id.String(), true, noIgloo)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	j, err := s.jobs.Create(ctx, s.auditActor(ctx, session), ig, jobDraft(*request.Body))
	if r, ok := jobRefusal(err); ok {
		return r, nil
	}
	return CreateIglooJob201JSONResponse(jobOut(j)), err
}

// ListIglooNotebooks lists the folders and notebooks of one folder of the
// caller's igloo, for the job editor's picker.
func (s *Server) ListIglooNotebooks(ctx context.Context, request ListIglooNotebooksRequestObject) (ListIglooNotebooksResponseObject, error) {
	ig, _, no, err := s.jobIgloo(ctx, request.Id.String(), true, noIgloo)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	if ig.Status != "running" {
		return refused{status: http.StatusConflict, body: Error{Error: "not_running", Message: "Start the igloo to pick a notebook from it, or type its path."}}, nil
	}
	l, err := s.igloos.WorkFiles(ctx, ig, pathOf(request.Params.Path))
	if r, ok := downloadAgentRefusal(ctx, err); ok {
		return r, nil
	}
	out := ListIglooNotebooks200JSONResponse{Path: l.Path, Truncated: l.Truncated}
	out.Entries = make([]struct {
		Folder bool   `json:"folder"`
		Name   string `json:"name"`
	}, 0, len(l.Entries))
	for _, e := range l.Entries {
		if e.Kind == "dir" || e.Kind == "file" && path.Ext(e.Name) == ".ipynb" {
			out.Entries = append(out.Entries, struct {
				Folder bool   `json:"folder"`
				Name   string `json:"name"`
			}{e.Kind == "dir", e.Name})
		}
	}
	return out, nil
}

// ListMyJobs is the My jobs page (spec §23.4).
func (s *Server) ListMyJobs(ctx context.Context, _ ListMyJobsRequestObject) (ListMyJobsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyJobs401JSONResponse{unauthenticated}, nil
	}
	if s.jobs == nil {
		return ListMyJobs200JSONResponse{Jobs: []Job{}}, nil
	}
	list, err := s.jobs.Mine(ctx, session.UserID)
	return ListMyJobs200JSONResponse{Jobs: jobsOut(list)}, err
}

// PreviewJobSchedule shows when a schedule comes round next (spec §23.4).
func (s *Server) PreviewJobSchedule(ctx context.Context, request PreviewJobScheduleRequestObject) (PreviewJobScheduleResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return PreviewJobSchedule401JSONResponse(unauthenticated), nil
	}
	p := request.Params
	times, err := jobs.Preview(p.Cron, p.Tz, day(p.StartsOn), day(p.EndsOn), time.Now())
	if err != nil {
		return PreviewJobSchedule200JSONResponse{Times: []time.Time{}, Problem: new(err.Error())}, nil
	}
	return PreviewJobSchedule200JSONResponse{Times: times}, nil
}

// GetJob is one job.
func (s *Server) GetJob(ctx context.Context, request GetJobRequestObject) (GetJobResponseObject, error) {
	j, _, l, _, no, err := s.jobFor(ctx, request.Job.String(), false)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	return GetJob200JSONResponse{Job: jobOut(j), Limits: jobLimits(l)}, nil
}

// UpdateJob changes the caller's job.
func (s *Server) UpdateJob(ctx context.Context, request UpdateJobRequestObject) (UpdateJobResponseObject, error) {
	j, ig, _, session, no, err := s.jobFor(ctx, request.Job.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	j, err = s.jobs.Update(ctx, s.auditActor(ctx, session), j.ID, ig, jobDraft(*request.Body))
	if r, ok := jobRefusal(err); ok {
		return r, nil
	}
	return UpdateJob200JSONResponse(jobOut(j)), err
}

// DeleteJob deletes the caller's job and its history.
func (s *Server) DeleteJob(ctx context.Context, request DeleteJobRequestObject) (DeleteJobResponseObject, error) {
	j, ig, _, session, no, err := s.jobFor(ctx, request.Job.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	err = s.jobs.Delete(ctx, s.auditActor(ctx, session), j.ID, ig.OwnerID)
	if r, ok := jobRefusal(err); ok {
		return r, nil
	}
	return DeleteJob204Response{}, err
}

// RunJob asks for a run of the caller's job now.
func (s *Server) RunJob(ctx context.Context, request RunJobRequestObject) (RunJobResponseObject, error) {
	j, ig, _, session, no, err := s.jobFor(ctx, request.Job.String(), true)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	r, err := s.jobs.Start(ctx, s.auditActor(ctx, session), j.Job, ig, "manual")
	if no, ok := jobRefusal(err); ok {
		return no, nil
	}
	return RunJob202JSONResponse(runOut(r)), err
}

// CancelJob cancels one run of a job, or all that go on.
func (s *Server) CancelJob(ctx context.Context, request CancelJobRequestObject) (CancelJobResponseObject, error) {
	j, ig, _, session, no, err := s.jobFor(ctx, request.Job.String(), false)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	if ig.OwnerID.String() != session.UserID && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil // acting on someone else's igloo is an admin action (spec §4)
	}
	runs, err := s.jobs.History(ctx, j.ID)
	if err != nil {
		return nil, err
	}
	var one string
	if request.Body != nil && request.Body.Run != nil {
		one = request.Body.Run.String()
	}
	found := false
	for i, r := range runs {
		if one == "" && r.EndedAt.Valid || one != "" && r.ID.String() != one {
			continue
		}
		found = true
		if runs[i], err = s.jobs.Cancel(ctx, s.auditActor(ctx, session), r.ID.String(), ""); err != nil {
			if no, ok := jobRefusal(err); ok {
				return no, nil
			}
			return nil, err
		}
	}
	if one != "" && !found {
		return noJobRun, nil
	}
	return CancelJob200JSONResponse{Runs: runsOut(runs)}, nil
}

// ListJobRuns is a job's history.
func (s *Server) ListJobRuns(ctx context.Context, request ListJobRunsRequestObject) (ListJobRunsResponseObject, error) {
	j, _, _, _, no, err := s.jobFor(ctx, request.Job.String(), false)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	runs, err := s.jobs.History(ctx, j.ID)
	return ListJobRuns200JSONResponse{Runs: runsOut(runs)}, err
}

// ownRun is a run of the caller's own igloo. Output is the owner's alone:
// an admin reads it with a reason, through the live console (spec §19.5).
func (s *Server) ownRun(ctx context.Context, id string) (jobs.Run, jobs.Job, igloos.Igloo, *refused, error) {
	if _, ok := currentSession(ctx); !ok {
		return jobs.Run{}, jobs.Job{}, igloos.Igloo{}, &notSignedIn, nil
	}
	if s.jobs == nil {
		return jobs.Run{}, jobs.Job{}, igloos.Igloo{}, &noJobRun, nil
	}
	r, j, ig, err := s.jobs.RunOf(ctx, id)
	if errors.Is(err, jobs.ErrNotFound) {
		return r, jobs.Job{}, ig, &noJobRun, nil
	}
	if err != nil {
		return r, jobs.Job{}, ig, nil, err
	}
	_, _, no, err := s.jobIgloo(ctx, ig.ID.String(), true, noJobRun)
	return r, jobs.Job{Job: j}, ig, no, err
}

// GetJobRunLog reads the end of a run's output from its igloo (spec §23.3).
func (s *Server) GetJobRunLog(ctx context.Context, request GetJobRunLogRequestObject) (GetJobRunLogResponseObject, error) {
	r, j, ig, no, err := s.ownRun(ctx, request.Run.String())
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	save := deref(request.Params.Download)
	if save && downloads.LevelOf(ig.SettingsJson) != "on" {
		return refused{status: http.StatusConflict, body: Error{Error: "download_off", Message: "This igloo does not allow downloads without approval, so its logs can only be read here."}}, nil
	}
	log, err := s.jobs.Log(ctx, r, ig)
	if no, ok := jobRefusal(err); ok {
		return no, nil
	}
	if err != nil {
		slog.WarnContext(ctx, "an igloo's agent did not send a job's log", "event", "job.log_failed", "run_id", r.ID.String(), "error", err.Error())
		return agentUnanswered, nil
	}
	out := jobLog{log: log}
	if save {
		out.name = "job-" + r.ID.String() + ".log"
		s.record(ctx, audit.Event{Action: "job.log_download", TargetType: "job", TargetID: j.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"run": r.ID.String(), "igloo": ig.ID.String(), "owner": ig.OwnerID.String(), "bytes": len(log)}})
	}
	return out, nil
}

// jobLog is a log as plain text, never sniffed for something to run.
type jobLog struct {
	log  []byte
	name string // of the file it is saved as; empty to show it
}

func (l jobLog) VisitGetJobRunLogResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if l.name != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", l.name))
	}
	w.WriteHeader(http.StatusOK)
	_, err := io.Copy(w, bytes.NewReader(l.log))
	return err
}

// StreamJobRunLog follows a run's output while it goes on (spec §19.5,
// §23.3: owners see their own job logs live).
func (s *Server) StreamJobRunLog(ctx context.Context, request StreamJobRunLogRequestObject) (StreamJobRunLogResponseObject, error) {
	r, _, ig, no, err := s.ownRun(ctx, request.Run.String())
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	if ig.Status != "running" {
		return refused{status: http.StatusConflict, body: Error{Error: "not_running", Message: "Start the igloo to read the job's output."}}, nil
	}
	s.streamUnit(ctx, ig, agentapi.JobUnit(r.ID.String()), time.Time{}, func(ctx context.Context) (bool, error) {
		_, _, _, no, err := s.ownRun(ctx, request.Run.String())
		return no == nil, err
	})
	return nil, nil
}

func day(d *openapi_types.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: d.Time, Valid: true}
}

// jobDraft reads an owner's request, with what is left out at its default.
func jobDraft(in JobDraft) jobs.Draft {
	d := jobs.Draft{Name: in.Name, Type: in.Type, Argv: deref(in.Argv), Notebook: strings.TrimSpace(deref(in.Notebook)), Params: deref(in.Params),
		Workdir: strings.TrimSpace(deref(in.Workdir)), Env: deref(in.Env), Cron: deref(in.Cron), TZ: deref(in.Tz), Starts: day(in.StartsOn), Ends: day(in.EndsOn),
		TimeoutMinutes: in.TimeoutMinutes, Concurrency: "skip", AfterRun: "return_to_previous", NotifyOn: []string{"failure"}, Outputs: deref(in.OutputFiles), Enabled: true}
	if in.Concurrency != nil {
		d.Concurrency = *in.Concurrency
	}
	if in.AfterRun != nil {
		d.AfterRun = *in.AfterRun
	}
	if in.NotifyOn != nil {
		d.NotifyOn = *in.NotifyOn
	}
	if in.Enabled != nil {
		d.Enabled = *in.Enabled
	}
	return d
}

func jobsOut(list []jobs.Job) []Job {
	out := make([]Job, 0, len(list))
	for _, j := range list {
		out = append(out, jobOut(j))
	}
	return out
}

func jobOut(j jobs.Job) Job {
	out := Job{Id: j.ID.Bytes, IglooId: j.IglooID.Bytes, OwnerId: j.OwnerID.Bytes, Name: j.Name, Type: j.Type, Argv: orEmpty(j.Argv), Params: j.Params,
		Workdir: j.Workdir, Env: j.Env, Cron: j.ScheduleCron, Tz: j.Tz, TimeoutMinutes: int(j.TimeoutMinutes), Concurrency: j.Concurrency, AfterRun: j.AfterRun,
		NotifyOn: orEmpty(j.NotifyOn), OutputFiles: orEmpty(j.OutputFiles), Enabled: j.Enabled, CreatedAt: j.CreatedAt.Time, UpdatedAt: j.UpdatedAt.Time}
	if j.NotebookPath.Valid {
		out.Notebook = &j.NotebookPath.String
	}
	if j.StartsOn.Valid {
		out.StartsOn = &openapi_types.Date{Time: j.StartsOn.Time}
	}
	if j.EndsOn.Valid {
		out.EndsOn = &openapi_types.Date{Time: j.EndsOn.Time}
	}
	if j.NextRunAt.Valid {
		out.NextRunAt = &j.NextRunAt.Time
	}
	if j.IglooName != "" {
		out.IglooName, out.IglooStatus = &j.IglooName, &j.IglooStatus
	}
	if l := j.Last; l != nil {
		last := JobLastRun{Status: JobRunStatus(l.Status), Reason: l.Reason, ExitCode: l.ExitCode, QueuedAt: l.QueuedAt, EndedAt: l.EndedAt}
		_ = last.Id.UnmarshalText([]byte(l.ID)) // a UUID from the database
		out.LastRun = &last
	}
	return out
}

func jobLimits(l jobs.Limits) JobLimits {
	out := JobLimits{Jobs: JobLimitsJobs(l.Jobs), MaxConcurrent: l.MaxConcurrent, MaxHours: l.MaxHours, MaxSchedules: l.MaxSchedules, Schedules: l.Schedules, Tz: l.TZ}
	if l.Why != "" {
		out.Why = &l.Why
	}
	return out
}

func runsOut(runs []jobs.Run) []JobRun {
	out := make([]JobRun, 0, len(runs))
	for _, r := range runs {
		out = append(out, runOut(r))
	}
	return out
}

func runOut(r jobs.Run) JobRun {
	out := JobRun{Id: r.ID.Bytes, JobId: r.JobID.Bytes, IglooId: r.IglooID.Bytes, Status: JobRunStatus(r.Status), Reason: r.Reason, Trigger: JobRunTrigger(r.Trigger),
		QueuedAt: r.QueuedAt.Time, Outputs: make([]JobFile, 0, len(r.Outputs))}
	at := func(t pgtype.Timestamptz) *time.Time {
		if !t.Valid {
			return nil
		}
		return &t.Time
	}
	out.DueAt, out.StartedAt, out.EndedAt = at(r.DueAt), at(r.StartedAt), at(r.EndedAt)
	if r.ExitCode.Valid {
		out.ExitCode = new(int(r.ExitCode.Int32))
	}
	for _, f := range r.Outputs {
		out.Outputs = append(out.Outputs, JobFile{Path: f.Path, Bytes: f.Bytes})
	}
	return out
}

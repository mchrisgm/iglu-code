package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// newJobs keeps jobs (spec §23) with people's entitlements, freezes, budgets,
// the audit log and notices.
func newJobs(pool *pgxpool.Pool, config *settings.Service, records *igloos.Service, ents *entitlements.Service, log *audit.Log, notices *notify.Service) *jobs.Service {
	svc := jobs.New(pool, config, records)
	svc.Audit, svc.Frozen, svc.Budget = log, records.Frozen, records.Budget
	svc.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		held, err := ents.For(ctx, user)
		out := make(map[string]json.RawMessage, len(held))
		for k, f := range held {
			out[k] = f.Value
		}
		return out, err
	}
	svc.Notify = func(ctx context.Context, user string, n jobs.Notice) {
		notice, err := notify.Notice{Kind: n.Kind, Severity: n.Severity, Title: n.Title, Body: n.Body, Link: n.Link}, error(nil)
		if n.Once != "" {
			_, err = notices.SendOnce(ctx, n.Once, []string{user}, notice)
		} else {
			_, err = notices.Send(ctx, []string{user}, notice)
		}
		if err != nil {
			slog.ErrorContext(ctx, "a job's notice was not sent", "event", "jobs.notice_failed", "kind", n.Kind, "error", err.Error())
		}
	}
	return svc
}

// runJobs queues what is due, starts what may run and settles what ended,
// until ctx ends.
func runJobs(ctx context.Context, svc *jobs.Service, monitor *workers.Monitor) {
	go monitor.OnLeader(ctx, "jobs", jobs.PassEvery, svc.Woken(), svc.Pass)
	go monitor.OnLeader(ctx, "job-history", time.Hour, nil, svc.Prune)
}

// jobReport takes what an igloo says about a run: a setup step of its
// repository (spec §11.1), or a job's.
func jobReport(records *igloos.Service, svc *jobs.Service) func(ctx context.Context, igloo string, e agentapi.JobEvent) error {
	return func(ctx context.Context, igloo string, e agentapi.JobEvent) error {
		if mine, err := records.SetupReport(ctx, igloo, e); mine || err != nil {
			return err
		}
		return svc.Report(ctx, igloo, e)
	}
}

// mockJobs are the mock igloos' runs: what they report goes where the agents'
// would, for the igloo of the run.
func mockJobs(ctx context.Context, pool *pgxpool.Pool, report func(ctx context.Context, igloo string, e agentapi.JobEvent) error) *agentapi.FakeJobs {
	return &agentapi.FakeJobs{Report: func(e agentapi.JobEvent) error {
		var igloo string
		if err := pool.QueryRow(ctx, `SELECT igloo_id::text FROM igloo_setup WHERE run_id = $1::uuid
			UNION ALL SELECT igloo_id::text FROM job_runs WHERE id = $1::uuid`, e.Run).Scan(&igloo); err != nil {
			return err
		}
		return report(ctx, igloo, e)
	}}
}

// mockSetup finds a setup step in the mock repositories' files, as an agent
// does in its clone. A command that begins with env and a variable gives the
// mock run that variable, which can make it fail (spec §30).
func mockSetup(s agentapi.SetupStep) (agentapi.JobStart, error) {
	data := []byte(source.MockFiles[s.Dir+"/"+s.File])
	if repoconfig.Digest(data) != s.SHA256 {
		return agentapi.JobStart{}, &agentapi.Refused{Status: http.StatusConflict, Message: s.File + " is not the file Iglu checked"}
	}
	step := repoconfig.Parse(s.File, data).Config.Setup[s.Step]
	start := agentapi.JobStart{ID: s.ID, Argv: step.Run, Workdir: agentapi.JobWork + "/" + s.Dir, TimeoutSeconds: step.TimeoutMinutes * 60, MemoryBytes: s.MemoryBytes}
	if len(step.Run) > 2 && step.Run[0] == "env" {
		if name, value, ok := strings.Cut(step.Run[1], "="); ok {
			start.Env, start.Argv = map[string]string{name: value}, step.Run[2:]
		}
	}
	return start, nil
}

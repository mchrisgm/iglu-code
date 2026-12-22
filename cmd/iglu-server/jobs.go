package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/jobs"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/settings"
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
	go monitor.Every(ctx, "jobs", jobs.PassEvery, svc.Woken(), svc.Pass)
	go monitor.Every(ctx, "job-history", time.Hour, nil, svc.Prune)
}

// mockJobs are the mock igloos' jobs: what they report goes where the agents'
// would, for the igloo of the run.
func mockJobs(ctx context.Context, svc *jobs.Service) *agentapi.FakeJobs {
	return &agentapi.FakeJobs{Report: func(e agentapi.JobEvent) error {
		_, _, ig, err := svc.RunOf(ctx, e.Run)
		if err != nil {
			return err
		}
		return svc.Report(ctx, ig.ID.String(), e)
	}}
}

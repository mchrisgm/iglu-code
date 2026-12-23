package main

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/quotas"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// newAlerts is the anomaly rules' service (spec §17). iglooRecords is nil
// without a cluster: there is then no igloo to stop.
func newAlerts(cfg config, pool *pgxpool.Pool, config *settings.Service, log *audit.Log, notices *notify.Service, access *roles.Service,
	wall *barriers.Service, pools *quotas.Service, controls *ops.Service, iglooRecords *igloos.Service) *alerts.Service {
	s := alerts.New(pool, config)
	s.Audit, s.Notices, s.Pools = log, notices, pools.Hot
	s.WebhookSecret, s.BaseURL, s.Country = cfg.alertWebhookSecret, cfg.baseURL, cfg.country
	s.Holders = access.HoldersOver
	s.Compliance = func(ctx context.Context, person string) ([]string, error) {
		return access.HoldersAbout(ctx, "barriers.manage", person, "")
	}
	s.Handlers = func(ctx context.Context, person, group string) ([]string, error) {
		return access.HoldersAbout(ctx, "alerts.manage", person, group)
	}
	s.Barred = func(ctx context.Context, viewer, person string) (bool, error) {
		return barredFor(ctx, wall, access, viewer, person)
	}
	s.FreezeUser = func(ctx context.Context, user, why string) error { return freezeUser(ctx, controls, user, why) }
	if iglooRecords != nil {
		s.Stop = func(ctx context.Context, igloo, why string) error { return saveAndStop(ctx, iglooRecords, igloo, why) }
		s.Quarantine = func(ctx context.Context, igloo, why string) error {
			var stop bool
			if err := config.Decode("quarantine.stop_by_default", &stop); err != nil {
				return err
			}
			_, err := iglooRecords.Quarantine(ctx, igloo, why, stop, audit.Event{})
			return err
		}
	}
	return s
}

// saveAndStop stops an igloo because a rule says so. An igloo in the middle of
// something is stopped once that is over: an autosave ends with it running.
func saveAndStop(ctx context.Context, records interface {
	Get(ctx context.Context, id string) (igloos.Igloo, error)
	Park(ctx context.Context, id, why string) (igloos.Igloo, error)
}, igloo, why string) error {
	ig, err := records.Get(ctx, igloo)
	if err != nil {
		return err
	}
	if !igloos.Settled(ig.Status) {
		return alerts.ErrLater
	}
	if ig.Status != "running" && ig.Status != "error" {
		return nil // it does not run
	}
	_, err = records.Park(ctx, igloo, why)
	return err
}

// freezeUser keeps a person from creating or starting igloos until an admin
// lifts the freeze (spec §17.3). Only they and admins see it; what it tells
// them names no rule.
func freezeUser(ctx context.Context, controls *ops.Service, user, why string) error {
	all, err := controls.Freezes(ctx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(all, func(f ops.Freeze) bool { return f.Scope == ops.ScopeUsers && slices.Contains(f.Targets, user) }) {
		return nil
	}
	f, err := controls.Freeze(ctx, ops.Freeze{Scope: ops.ScopeUsers, Targets: []string{user}, StartsAt: controls.Now(), Reason: why,
		Message: "You can't create or start igloos for now. Contact IT support."}, "")
	if err != nil {
		return err
	}
	return controls.Audit.Write(ctx, audit.Event{Action: "ops.freeze", TargetType: "freeze", TargetID: f.ID, Outcome: audit.Success,
		Details: map[string]any{"scope": f.Scope, "targets": f.Targets, "reason": why}})
}

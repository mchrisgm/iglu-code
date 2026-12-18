package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// reconcileKey names the advisory lock that lets one Iglu instance run a
// reconcile pass at a time: "iglrecon" in ASCII.
const reconcileKey int64 = 0x69676c7265636f6e

// Entitlements is what the reconcile loop needs from the entitlements
// service.
type Entitlements interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// Reconciler keeps running igloos as their settings and their owners'
// entitlements say (spec §12.5).
// shortcut: settings re-clamping, the agent configuration, the baseline
// firewall, resources waiting for a restart, lifetime and suspended owners
// only. Drive mounts (§8.5, P1), idle stop (row 18), blocked templates and
// deleting suspended owners' igloos (row 14f2c), budgets and the rest join
// the loop with their own features.
type Reconciler struct {
	svc     *Service
	network network.Config
	ents    Entitlements
	notices *notify.Service
	// Workers is how many igloos are reconciled at once (spec: 8).
	Workers int
	wake    chan struct{}
}

// NewReconciler returns a Reconciler with eight workers.
func NewReconciler(svc *Service, net network.Config, ents Entitlements, notices *notify.Service) *Reconciler {
	return &Reconciler{svc: svc, network: net, ents: ents, notices: notices, Workers: 8, wake: make(chan struct{}, 1)}
}

// Wake runs a pass now, for a change to groups, policies, overrides, grants
// or settings.
func (r *Reconciler) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Run reconciles every interval, and at once when woken, until ctx ends.
func (r *Reconciler) Run(ctx context.Context, interval time.Duration) {
	for {
		if err := r.Pass(ctx); err != nil && ctx.Err() == nil {
			slog.Error("the reconcile pass failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-time.After(interval):
		}
	}
}

// Pass reconciles every running igloo once, Workers at a time. Only one Iglu
// instance runs a pass at a time; the others skip theirs. One igloo's
// failure is logged and does not stop the others.
func (r *Reconciler) Pass(ctx context.Context) error {
	return pgx.BeginFunc(ctx, r.svc.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", reconcileKey).Scan(&mine); err != nil || !mine {
			return err
		}
		targets, err := store.New(r.svc.pool).ReconcileTargets(ctx)
		if err != nil {
			return err
		}
		work := make(chan store.ReconcileTargetsRow)
		var wg sync.WaitGroup
		for range max(r.Workers, 1) {
			wg.Go(func() {
				for t := range work {
					if err := r.one(ctx, t); err != nil {
						slog.Error("an igloo could not be reconciled", "igloo", t.ID.String(), "error", err.Error())
					}
				}
			})
		}
		for _, t := range targets {
			work <- t
		}
		close(work)
		wg.Wait()
		return nil
	})
}

// one brings one igloo back in line: settings within the owner's current
// entitlements, the agent configured as they say, the baseline firewall in
// place. Each fix is audited with what it changed.
func (r *Reconciler) one(ctx context.Context, t store.ReconcileTargetsRow) error {
	if parked, err := r.rules(ctx, t); err != nil || parked {
		return err
	}
	settings, err := r.reclamp(ctx, t)
	if err != nil {
		return err
	}
	if err := r.agentConfig(ctx, t, settings); err != nil {
		return err
	}
	changed, err := network.Apply(ctx, r.svc.pve, t.Node, int(t.Vmid.Int32), network.Baseline(r.network, t.ID))
	if err != nil {
		return fmt.Errorf("firewall: %w", err)
	}
	if changed {
		if err := r.fixed(ctx, t, "firewall", map[string]any{"rules": "the baseline firewall was restored"}); err != nil {
			return err
		}
	}
	return r.restartNeeded(ctx, t, settings)
}

// restartNeeded tells the owner, once for each new set of limits, that the
// igloo's cores, memory or docker change at its next restart; a running
// container is left as it is until then (spec §12.5).
func (r *Reconciler) restartNeeded(ctx context.Context, t store.ReconcileTargetsRow, settings []byte) error {
	size, err := readSizes(settings)
	if err != nil {
		return err
	}
	have, err := r.svc.pve.Config(ctx, t.Node, int(t.Vmid.Int32))
	if err != nil {
		return err
	}
	want := sizeConfig(size, have)
	if len(want) == 0 {
		return nil
	}
	changes := map[string]any{}
	for key := range want {
		after := want.Get(key)
		if key == "delete" {
			key, after = want.Get(key), ""
		}
		changes[key] = map[string]string{"before": have[key], "after": after}
	}
	sent, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/restart:"+want.Encode(), []string{t.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooRestartNeeded, Severity: "warning", Link: "/?igloo=" + t.ID.String(),
		Title: "An igloo needs a restart",
		Body:  "Its new limits on processors, memory or docker apply when it restarts. Restart it when your work is saved.",
	})
	if err != nil || !sent {
		return err
	}
	return r.fixed(ctx, t, "restart_needed", changes)
}

// rules saves and stops an igloo whose owner is suspended or that has
// reached its maximum lifetime, and warns the owner 24 hours before the
// lifetime ends (spec §4, §12.5, §12.8). It says whether it stopped the igloo.
func (r *Reconciler) rules(ctx context.Context, t store.ReconcileTargetsRow) (bool, error) {
	why := ""
	end, limited, err := lifetimeEnd(t.SettingsJson, t.CreatedAt.Time)
	if err != nil {
		return false, err
	}
	now := r.svc.Now()
	switch {
	case t.OwnerStatus != "active":
		why = "the owner is suspended"
	case limited && !now.Before(end):
		why = "the igloo reached its maximum lifetime"
	case limited && now.After(end.Add(-24*time.Hour)):
		_, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/lifetime-24h", []string{t.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooExpiring, Severity: "warning", Link: "/?igloo=" + t.ID.String(),
			Title: "An igloo stops tomorrow",
			Body:  "It reaches its maximum lifetime on " + end.UTC().Format("2 January 2006 at 15:04 UTC") + ". Iglu then saves it and stops it for good. Push any work you want to keep.",
		})
		return false, err
	}
	if why == "" {
		return false, nil
	}
	_, err = r.svc.Park(ctx, t.ID.String(), why)
	return true, err
}

// reclamp holds the igloo's settings to its owner's entitlements (spec §5.4:
// when entitlements shrink, the settings are clamped, audited and the owner
// told; when they grow, nothing changes). It returns the settings to apply.
func (r *Reconciler) reclamp(ctx context.Context, t store.ReconcileTargetsRow) ([]byte, error) {
	ents, err := r.ents.For(ctx, t.OwnerID.String())
	if err != nil {
		return nil, err
	}
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(t.SettingsJson, &stored); err != nil {
		return nil, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	clamped, violations, err := entitlements.ValidateSettings(registry.All(), ents, stored)
	if err != nil || len(violations) == 0 {
		return t.SettingsJson, err
	}
	after, err := json.Marshal(clamped)
	if err != nil {
		return nil, err
	}
	n, err := store.New(r.svc.pool).ReclampIglooSettings(ctx, store.ReclampIglooSettingsParams{ID: t.ID, SettingsJson: after, Was: t.SettingsJson})
	if err != nil || n == 0 {
		return t.SettingsJson, err // changed meanwhile: the next pass judges the new settings
	}
	changes := map[string]any{}
	for _, v := range violations {
		changes[v.Field] = map[string]json.RawMessage{"before": stored[v.Field], "after": clamped[v.Field]}
	}
	if err := r.fixed(ctx, t, "settings", changes); err != nil {
		return nil, err
	}
	_, err = r.notices.Send(ctx, []string{t.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooTightened, Severity: "warning",
		Title: "An igloo's settings were tightened",
		Body:  fmt.Sprintf("Your access changed, so %d of this igloo's settings now follow the new limits.", len(violations)),
	})
	return after, err
}

// agentConfig pushes the configuration the settings call for, if the agent
// last applied something else.
func (r *Reconciler) agentConfig(ctx context.Context, t store.ReconcileTargetsRow, settings []byte) error {
	cfg, err := agentConfig(settings)
	if err != nil {
		return err
	}
	hash := ConfigHash(cfg)
	if hash == t.SettingsHash {
		return nil
	}
	agent, err := r.svc.agent(t.ID, t.Ip, t.AgentCertFingerprint, t.AgentControlSealed)
	if err != nil {
		return err
	}
	if _, err := agent.ApplyConfig(ctx, cfg); err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	if err := store.New(r.svc.pool).SetIglooSettingsHash(ctx, store.SetIglooSettingsHashParams{ID: t.ID, SettingsHash: hash}); err != nil {
		return err
	}
	return r.fixed(ctx, t, "agent_config", map[string]any{"before": t.SettingsHash, "after": hash})
}

// fixed records one correction as an igloo event and in the audit log.
func (r *Reconciler) fixed(ctx context.Context, t store.ReconcileTargetsRow, what string, changes map[string]any) error {
	data, err := json.Marshal(map[string]any{"what": what, "changes": changes})
	if err != nil {
		return err
	}
	if err := store.New(r.svc.pool).InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: t.ID, Kind: "reconcile.fixed", DataJson: data}); err != nil {
		return err
	}
	return r.svc.audit.Write(ctx, audit.Event{
		Action: "igloo.reconcile", TargetType: "igloo", TargetID: t.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"what": what, "changes": changes},
	})
}

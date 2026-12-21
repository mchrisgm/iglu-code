package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// practiceLimits are what a practice igloo may have whatever its owner's
// entitlements (spec §29.3): one small igloo, no network, no AI, secrets,
// GPUs or package profiles, private sites only, gone within a day.
// shortcut: the size is fixed here; make it settings if admins ask.
var practiceLimits = map[string]any{
	"igloos.cores":                     1,
	"igloos.memory_mb":                 2048,
	"igloos.disk_gb":                   10,
	"igloos.max_lifetime_days":         1,
	"network.network_mode":             "none",
	"network.egress_sets":              []string{},
	"network.extra_domains":            []string{},
	"packages.package_profiles":        []string{},
	"packages.allow_public_registries": false,
	"gpu.mode":                         "none",
	"gpu.max_per_igloo":                0,
	"ai.ai_providers":                  []string{},
	"ai.mcp":                           "off",
	"secrets.secret_names":             []string{},
	"hosting.max_exposure":             "private",
}

// PracticeEntitlements are ents as a practice igloo's settings are held to:
// the owner's own, with practiceLimits in place of theirs.
func PracticeEntitlements(ents map[string]entitlements.Field) map[string]entitlements.Field {
	out := maps.Clone(ents)
	if out == nil {
		out = map[string]entitlements.Field{}
	}
	for key, v := range practiceLimits {
		raw, _ := json.Marshal(v) // plain values
		out[key] = entitlements.Field{Value: raw}
	}
	return out
}

// PracticeOf is owner's practice igloo, if they have one not being deleted.
func (s *Service) PracticeOf(ctx context.Context, owner string) (Igloo, bool, error) {
	var id pgtype.UUID
	if err := id.Scan(owner); err != nil {
		return Igloo{}, false, err
	}
	ig, err := store.New(s.pool).PracticeIglooOf(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Igloo{}, false, nil
	}
	return ig, err == nil, err
}

// deleteExpiredPractice deletes practice igloos a day after they were made
// (spec §29.3). Failures are logged; the next pass tries again.
func (r *Reconciler) deleteExpiredPractice(ctx context.Context) {
	ids, err := store.New(r.svc.pool).ExpiredPracticeIgloos(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "expired practice igloos could not be listed", "event", "reconcile.practice_list_failed", "error", err.Error())
		return
	}
	for _, id := range ids {
		var busy *Busy
		_, err := r.svc.Delete(ctx, id.String(), audit.Event{Details: map[string]any{"reason": "practice igloos last 24 hours"}})
		if err != nil && !errors.As(err, &busy) {
			slog.ErrorContext(ctx, "an expired practice igloo could not be deleted", "event", "reconcile.practice_delete_failed", "igloo_id", id.String(), "error", err.Error())
		}
	}
}

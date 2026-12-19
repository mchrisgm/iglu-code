package egress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Settings reads global settings.
type Settings interface {
	Decode(key string, into any) error
}

// Entitlements gives a person's merged policy fields.
type Entitlements interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// Lookup finds the igloo behind a source address and builds its rules from
// its stored settings, its owner's entitlements and the global settings.
func Lookup(q *store.Queries, global Settings, ents Entitlements) func(ctx context.Context, src netip.Addr) (Igloo, error) {
	return func(ctx context.Context, src netip.Addr) (Igloo, error) {
		row, err := q.EgressIgloo(ctx, src)
		if errors.Is(err, pgx.ErrNoRows) {
			return Igloo{}, ErrUnknownIgloo
		}
		if err != nil {
			return Igloo{}, fmt.Errorf("egress: igloo by address: %w", err)
		}
		ig := Igloo{ID: row.ID.String(), Owner: row.OwnerID.String(), Rules: Rules{Mode: "none"}}
		var stored map[string]json.RawMessage
		if err := json.Unmarshal(row.SettingsJson, &stored); err != nil {
			return Igloo{}, fmt.Errorf("egress: settings of %s: %w", ig.ID, err)
		}
		var sets []string
		fields, err := ents.For(ctx, ig.Owner)
		if err != nil {
			return Igloo{}, err
		}
		for _, f := range []struct {
			raw  json.RawMessage
			into any
		}{
			{stored["network.network_mode"], &ig.Rules.Mode},
			{stored["network.extra_domains"], &ig.Rules.Domains},
			{stored["network.egress_sets"], &sets},
			{fields["packages.allow_public_registries"].Value, &ig.Rules.PublicRegistries},
		} {
			if len(f.raw) > 0 {
				if err := json.Unmarshal(f.raw, f.into); err != nil {
					return Igloo{}, fmt.Errorf("egress: settings of %s: %w", ig.ID, err)
				}
			}
		}
		if ig.Rules.Mode == "allowlist" && len(sets) > 0 {
			domains, err := q.EgressSetDomains(ctx, sets)
			if err != nil {
				return Igloo{}, fmt.Errorf("egress: sets of %s: %w", ig.ID, err)
			}
			ig.Rules.Domains = append(ig.Rules.Domains, domains...)
		}
		if err := global.Decode("network.egress_blocklist", &ig.Rules.Blocklist); err != nil {
			return Igloo{}, err
		}
		if err := global.Decode("network.public_registry_domains", &ig.Rules.Registries); err != nil {
			return Igloo{}, err
		}
		return ig, nil
	}
}

// AuditDenied logs a refusal and records it as an egress.deny audit event.
func AuditDenied(log *audit.Log) func(ctx context.Context, ig Igloo, host string, port int, reason string) {
	return func(ctx context.Context, ig Igloo, host string, port int, reason string) {
		slog.Warn("egress denied", "igloo", ig.ID, "user", ig.Owner, "host", host, "port", port, "reason", reason)
		e := audit.Event{Action: "egress.deny", TargetType: "igloo", TargetID: ig.ID, Outcome: audit.Denied,
			Details: map[string]any{"user_id": ig.Owner, "host": host, "port": port, "reason": reason}}
		if ig.ID == "" {
			e.TargetType = "network"
		}
		// shortcut: one audit row per refusal, written before the answer; a client retrying in a loop writes as fast as it retries. Row 2c aggregates.
		if err := log.Write(context.WithoutCancel(ctx), e); err != nil {
			slog.Error("egress: audit a refusal", "err", err)
		}
	}
}

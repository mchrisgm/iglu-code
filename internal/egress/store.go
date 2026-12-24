package egress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/source"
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

// DataHosts gives the HTTPS targets of an igloo's attached data sources:
// allowlist entries, each with its source's slug.
type DataHosts func(ctx context.Context, iglooID string) (map[string]string, error)

// providerHosts are each repository provider's hosts.
var providerHosts = map[string][]string{
	source.GitHub:      {"github.com", "*.githubusercontent.com"},
	source.AzureDevOps: {"dev.azure.com", "*.visualstudio.com"},
}

// Lookup finds the igloo behind a source address and builds its rules from
// its stored settings, its owner's entitlements, its attached data (none
// when data is nil) and the global settings. Without Microsoft sign-in its
// hosts and Azure DevOps's are not among the defaults.
func Lookup(q *store.Queries, global Settings, ents Entitlements, data DataHosts, noMicrosoft bool) func(ctx context.Context, src netip.Addr) (Igloo, error) {
	return func(ctx context.Context, src netip.Addr) (Igloo, error) {
		row, err := q.EgressIgloo(ctx, src)
		if errors.Is(err, pgx.ErrNoRows) {
			return Igloo{}, ErrUnknownIgloo
		}
		if err != nil {
			return Igloo{}, fmt.Errorf("egress: igloo by address: %w", err)
		}
		ig := Igloo{ID: row.ID.String(), Owner: row.OwnerID.String(), Rules: Rules{Mode: "none", NoMicrosoft: noMicrosoft}}
		var stored map[string]json.RawMessage
		if err := json.Unmarshal(row.SettingsJson, &stored); err != nil {
			return Igloo{}, fmt.Errorf("egress: settings of %s: %w", ig.ID, err)
		}
		for _, p := range row.ScmProviders {
			if noMicrosoft && p == source.AzureDevOps {
				continue
			}
			ig.Rules.SCM = append(ig.Rules.SCM, providerHosts[p]...)
		}
		var sets, profiles, chosenAI, entitledAI []string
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
			{stored["packages.package_profiles"], &profiles},
			{fields["packages.allow_public_registries"].Value, &ig.Rules.PublicRegistries},
			{stored["ai.ai_providers"], &chosenAI},
			{fields["ai.ai_providers"].Value, &entitledAI},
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
		if len(profiles) > 0 {
			// §9.4: a profile's registries are reached in every mode.
			addresses, err := q.ProfileAddresses(ctx, profiles)
			if err != nil {
				return Igloo{}, fmt.Errorf("egress: profiles of %s: %w", ig.ID, err)
			}
			for _, a := range addresses {
				if e := entryOf(a); e != "" {
					ig.Rules.Always = append(ig.Rules.Always, e)
					ig.Rules.Internal = append(ig.Rules.Internal, e)
				}
			}
		}
		if row.Shared && ig.Rules.Mode != "none" {
			var server string
			if err := global.Decode("collab.server_url", &server); err != nil {
				return Igloo{}, err
			}
			if e := entryOf(server); e != "" {
				ig.Rules.Collab = []string{e}
			}
		}
		if err := aiRules(ctx, q, global, &ig.Rules, chosenAI, entitledAI); err != nil {
			return Igloo{}, fmt.Errorf("egress: AI providers of %s: %w", ig.ID, err)
		}
		// A wildcard never leads inside: whoever controls one name under it
		// could point it at anything in the listed networks.
		for _, d := range ig.Rules.AIOpen {
			if !strings.HasPrefix(d, "*.") {
				ig.Rules.Internal = append(ig.Rules.Internal, d)
			}
		}
		if ig.Rules.InternalNetworks, err = Networks(global, "network.internal_service_cidrs"); err != nil {
			return Igloo{}, err
		}
		if data != nil {
			if ig.Rules.DataSource, err = data(ctx, ig.ID); err != nil {
				return Igloo{}, fmt.Errorf("egress: data of %s: %w", ig.ID, err)
			}
			ig.Rules.Data = slices.Sorted(maps.Keys(ig.Rules.DataSource))
			if ig.Rules.DataNetworks, err = Networks(global, "data.allowed_cidrs"); err != nil {
				return Igloo{}, err
			}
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

// Networks reads a setting that lists CIDRs.
func Networks(global Settings, key string) ([]netip.Prefix, error) {
	var raw []string
	if err := global.Decode(key, &raw); err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, r := range raw {
		if p, err := netip.ParsePrefix(r); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out, nil
}

// aiRules opens the AI providers the igloo reaches and closes the rest of
// the catalogue (spec §12.11).
// shortcut: the catalogue is read on every lookup; it is a handful of rows, cache it if lookups show in profiles.
func aiRules(ctx context.Context, q *store.Queries, global Settings, r *Rules, chosen, entitled []string) error {
	rows, err := q.AIProviders(ctx)
	if err != nil || len(rows) == 0 {
		return err
	}
	all := make([]aiproviders.Provider, len(rows))
	for i, row := range rows {
		all[i] = aiproviders.Of(row)
	}
	only, err := GatewayOnly(global)
	if err != nil {
		return err
	}
	r.AIOpen, r.AIClosed = aiproviders.Domains(all, aiproviders.Reachable(all, chosen, entitled, only))
	return nil
}

// GatewayOnly is whether only gateway providers may be reached: the global
// setting is on and the gateway's address is set (spec §12.11).
func GatewayOnly(global Settings) (bool, error) {
	var only bool
	var url string
	if err := global.Decode("ai.gateway_only", &only); err != nil {
		return false, err
	}
	if err := global.Decode("ai.gateway_url", &url); err != nil {
		return false, err
	}
	return only && url != "", nil
}

// entryOf turns an address into an allowlist entry: its host, with the port
// when that is not 443. Plain http without a port means 80.
func entryOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" && u.Scheme == "http" {
		port = "80"
	}
	if port == "" || port == "443" {
		return host
	}
	return net.JoinHostPort(host, port) // brackets an IPv6 address
}

// maxDenied is how many different refusals of one igloo are audited a minute.
const maxDenied = 20

// AuditDenied logs a refusal and records it as an egress.deny audit event:
// the first a minute of each igloo, destination and reason, and at most
// maxDenied of an igloo. All audited actions share one queue, which a program
// that retries in a loop would fill. The connection log counts every refusal.
func AuditDenied(log *audit.Log) func(ctx context.Context, ig Igloo, host string, port int, reason string) {
	type refusal struct {
		host   string
		port   int
		reason string
	}
	var mu sync.Mutex
	var minute time.Time
	seen := map[string]map[refusal]bool{} // by igloo, for this minute
	first := func(igloo string, r refusal) bool {
		mu.Lock()
		defer mu.Unlock()
		if now := log.Now().Truncate(time.Minute); !now.Equal(minute) {
			minute = now
			clear(seen)
		}
		if seen[igloo] == nil {
			seen[igloo] = map[refusal]bool{}
		}
		if seen[igloo][r] || len(seen[igloo]) >= maxDenied {
			return false
		}
		seen[igloo][r] = true
		return true
	}
	return func(ctx context.Context, ig Igloo, host string, port int, reason string) {
		if !first(ig.ID, refusal{host, port, reason}) {
			return
		}
		slog.Warn("egress denied", "event", "egress.denied", "igloo_id", ig.ID, "user_id", ig.Owner, "host", host, "port", port, "reason", reason)
		e := audit.Event{Action: "egress.deny", TargetType: "igloo", TargetID: ig.ID, Outcome: audit.Denied,
			Details: map[string]any{"user_id": ig.Owner, "host": host, "port": port, "reason": reason}}
		if ig.ID == "" {
			e.TargetType = "network"
		}
		if err := log.Write(context.WithoutCancel(ctx), e); err != nil {
			slog.Error("egress: audit a refusal", "event", "egress.audit_failed", "err", err)
		}
	}
}

// WriteUsage stores a flush of counts. The privacy purge job drops old ones
// (privacy.retention_usage_months, spec §21.1).
func WriteUsage(q *store.Queries) func(context.Context, []UsageRow) error {
	return func(ctx context.Context, rows []UsageRow) error {
		var p store.AddEgressUsageParams
		for _, r := range rows {
			var igloo, user pgtype.UUID
			if igloo.Scan(r.Igloo) != nil || user.Scan(r.Owner) != nil {
				continue // an igloo without an id is never allowed anything
			}
			p.IglooIds, p.UserIds, p.Hosts = append(p.IglooIds, igloo), append(p.UserIds, user), append(p.Hosts, r.Host)
			p.Minutes = append(p.Minutes, pgtype.Timestamptz{Time: r.Minute, Valid: true})
			p.Connections, p.BytesUp, p.BytesDown = append(p.Connections, r.Connections), append(p.BytesUp, r.BytesUp), append(p.BytesDown, r.BytesDown)
		}
		if err := q.AddEgressUsage(ctx, p); err != nil {
			return fmt.Errorf("egress: store usage: %w", err)
		}
		return nil
	}
}

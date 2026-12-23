package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// siteRatePerMinute caps requests per address to hosted sites, as generous
// as workspaces: a site's page can load many files.
const siteRatePerMinute = 3000

// newEdge is the edge router for hosted sites (spec §24.1), with its
// background work: route and WebSocket re-checks, and traffic counts. Each
// request goes to requests, the live console's Edge source (spec §19.5).
func newEdge(ctx context.Context, cfg config, sites *hosting.Service, sessions *identity.Service, records *igloos.Service, monitor *workers.Monitor, requests *platformlog.Ring) *hosting.Edge {
	// On a plain-HTTP address (mock mode, local development) sites share
	// its scheme and port: http://<name>.<zone>:8787.
	if u, err := url.Parse(cfg.baseURL); err == nil && u.Scheme == "http" {
		sites.Plain, sites.Port = true, u.Port()
	}
	e := &hosting.Edge{Sites: sites, Sessions: sessions, BaseURL: cfg.baseURL, Log: hosting.RequestLog(api.NewLogger(requests), consoleLogRate)}
	if records != nil {
		e.Wake = func(ctx context.Context, site store.Site) error {
			_, err := records.Start(ctx, site.IglooID.String(), audit.Event{Actor: audit.Actor{Display: "Iglu (wake on request)"},
				Details: map[string]any{"site_id": site.ID.String(), "reason": "wake_on_request"}})
			return err
		}
	}
	if records != nil {
		records.EndSites = sites.EndIgloo
	}
	if cfg.mock {
		// Mock igloos answer through the mock upstream, so their health holds.
		e.Upstream = hosting.Mock
		sites.Health = func(context.Context, store.Site, store.Igloo) error { return nil }
	}
	go e.Run(ctx)
	go monitor.Every(ctx, "site-traffic", time.Minute, nil, sites.Flush)
	go monitor.OnLeader(ctx, "site-lifecycle", time.Minute, nil, sites.Tend)
	// Every 10 s, the shortest hosting.health_check_interval; CheckHealth skips passes not yet due.
	go monitor.OnLeader(ctx, "site-health", 10*time.Second, nil, sites.CheckHealth)
	go monitor.OnLeader(ctx, "site-access-summary", 24*time.Hour, nil, sites.Summarize)
	return e
}

// newTunnels carries the iglu command's connections into igloos, answering
// for a site as the edge does (spec §24.7).
func newTunnels(ctx context.Context, pool *pgxpool.Pool, edge *hosting.Edge, records *igloos.Service, log *audit.Log, monitor *workers.Monitor) *tunnel.Service {
	if records == nil {
		return nil // no igloos to reach
	}
	t := tunnel.New(pool)
	t.Hosting, t.Upstream, t.Dial = edge.Sites, edge.Upstream, records.Tunnel
	t.Lost = func(ctx context.Context, lost tunnel.Tunnel) {
		details := lost.Details()
		details["owner"] = lost.UserID
		if err := log.Write(ctx, audit.Event{Actor: audit.Actor{Display: "Iglu (tunnels)"}, Action: lost.Object() + ".close", TargetType: lost.Object(), TargetID: lost.ID,
			Outcome: audit.Success, Details: details}); err != nil {
			slog.ErrorContext(ctx, "a tunnel's end was not audited", "event", "audit.write_failed", "tunnel_id", lost.ID, "error", err.Error())
		}
	}
	go monitor.Every(ctx, "tunnels", tunnel.Every, nil, t.Pass)
	return t
}

// listenShortNames serves bare site names on plain HTTP until ctx ends.
func listenShortNames(ctx context.Context, addr string, e *hosting.Edge) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	slog.Info("listening for short names", "event", "hosting.short_names_listening", "addr", ln.Addr().String())
	return serve(ctx, ln, e.ShortNames())
}

// followSites has a site change wake the reconciler, which applies its
// listener and firewall rule in the igloo.
func followSites(sites *hosting.Service, wake func()) { sites.Changed = wake }

// newSites keeps hosted sites (spec §24) with people's entitlements and
// groups, the audit log, notices and the data rules' cap.
func newSites(pool *pgxpool.Pool, keys *keyring.Keyring, config *settings.Service, ents *entitlements.Service, log *audit.Log, notices *notify.Service, data *datasources.Checker) *hosting.Service {
	sites := hosting.New(pool, config)
	sites.Audit, sites.Keys, sites.Passed = log, keys, data.Passed
	sites.DataCap = func(ctx context.Context, ig store.Igloo) (string, string, error) {
		var held map[string]json.RawMessage
		_ = json.Unmarshal(ig.SettingsJson, &held) // an igloo without settings meets no condition on them
		return data.SiteCap(ctx, ig.OwnerID.String(), ig.ID.String(), ig.TemplateID, held)
	}
	sites.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		held, err := ents.For(ctx, user)
		out := make(map[string]json.RawMessage, len(held))
		for k, f := range held {
			out[k] = f.Value
		}
		return out, err
	}
	memberships := groups.New(pool)
	sites.Groups = func(ctx context.Context, user string) ([]hosting.GroupRef, error) {
		refs, err := memberships.Of(ctx, user)
		out := make([]hosting.GroupRef, 0, len(refs))
		for _, r := range refs {
			out = append(out, hosting.GroupRef{ID: r.ID, Name: r.Name})
		}
		return out, err
	}
	sites.Notify = func(ctx context.Context, users []string, n hosting.Notice) {
		if _, err := notices.Send(ctx, users, notify.Notice{Kind: n.Kind, Title: n.Title, Body: n.Body, Link: n.Link}); err != nil {
			slog.ErrorContext(ctx, "a site notice was not sent", "event", "hosting.notice_failed", "kind", n.Kind, "error", err.Error())
		}
	}
	return sites
}

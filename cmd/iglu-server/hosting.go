package main

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// newSites keeps hosted sites (spec §24) with people's entitlements and
// groups, the audit log and notices.
func newSites(pool *pgxpool.Pool, config *settings.Service, ents *entitlements.Service, log *audit.Log, notices *notify.Service) *hosting.Service {
	sites := hosting.New(pool, config)
	sites.Audit = log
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

package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/sharing"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// newSharing keeps read-only shares and support access (spec §12.14, §20),
// and ends each when its time is up.
func newSharing(ctx context.Context, pool *pgxpool.Pool, config *settings.Service, ents *entitlements.Service, walls *barriers.Service, access *roles.Service,
	log *audit.Log, notices *notify.Service, monitor *workers.Monitor) *sharing.Service {
	s := sharing.New(pool, config, groups.New(pool))
	s.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		return entitledValues(ctx, ents, user)
	}
	s.Barred = func(ctx context.Context, owner, viewer, igloo string) (bool, error) {
		return barredFor(ctx, walls, access, viewer, owner, barriers.Resource{Kind: barriers.Igloo, ID: igloo})
	}
	s.Blocked = siteBlocked(pool, walls, access, log, notices)
	s.Audit = func(ctx context.Context, e audit.Event) error {
		e.Actor = audit.Actor{Display: "Iglu (sharing)"}
		return log.Write(ctx, e)
	}
	go monitor.Every(ctx, "shares", time.Minute, nil, s.Sweep)
	return s
}

// entitledValues are the values a person's policies give them, by key.
func entitledValues(ctx context.Context, ents *entitlements.Service, user string) (map[string]json.RawMessage, error) {
	held, err := ents.For(ctx, user)
	out := make(map[string]json.RawMessage, len(held))
	for k, f := range held {
		out[k] = f.Value
	}
	return out, err
}

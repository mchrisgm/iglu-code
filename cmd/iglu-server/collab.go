package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/sharing"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

// newCollab keeps who works or watches in whose igloo (spec §12.19), and ends
// each session when it is over.
func newCollab(ctx context.Context, cfg config, pool *pgxpool.Pool, set *settings.Service, ents *entitlements.Service, shares *sharing.Service, walls *barriers.Service, access *roles.Service,
	tickets *ticketing.Service, log *audit.Log, monitor *workers.Monitor) *collab.Service {
	s := collab.New(pool)
	s.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		return entitledValues(ctx, ents, user)
	}
	s.InScope, s.People = shares.InScope, shares.People
	s.Barred = func(ctx context.Context, other, guest, igloo string) (bool, error) {
		return barredFor(ctx, walls, access, guest, other, barriers.Resource{Kind: barriers.Igloo, ID: igloo})
	}
	s.Blocked = siteBlocked(pool, walls, log)
	s.Tickets = tickets.For(ticketing.CollabInvite)
	s.Host = func() (collab.Host, error) {
		h := collab.Host{Key: []byte(cfg.collabKey)}
		if cfg.collabKey == "" { // nobody could be told from another there
			return h, nil
		}
		err := set.Decode("collab.server_url", &h.URL)
		return h, err
	}
	s.Hidden = func() (globs []string, err error) {
		err = set.Decode("sharing.deny_globs", &globs)
		return globs, err
	}
	s.Audit = func(ctx context.Context, e audit.Event) error {
		e.Actor = audit.Actor{Display: "Iglu (collaboration)"}
		return log.Write(ctx, e)
	}
	go monitor.OnLeader(ctx, "collab", time.Minute, nil, s.Sweep)
	return s
}

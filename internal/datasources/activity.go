package datasources

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Traffic is one igloo's connections and bytes to one source in one hour
// (spec §8.7). Up is from the igloo, down is to it.
type Traffic struct {
	Igloo, Owner, Source string // Source is the slug
	Hour                 time.Time
	Connections          int64
	BytesUp, BytesDown   int64
}

// UsageKept is how long hourly data usage and credential issuances are
// kept: the 25 months of hourly metering rows (§14).
const UsageKept = 25 * 31 * 24 * time.Hour

// Activity records traffic to data sources.
type Activity struct {
	pool    *store.DB
	checker *Checker

	mu     sync.Mutex
	purged time.Time // when old rows were last dropped
}

// NewActivity returns Activity on pool; checker finds an igloo's proxied
// targets.
func NewActivity(pool *pgxpool.Pool, checker *Checker) *Activity {
	return &Activity{pool: store.Route(pool), checker: checker}
}

// Record adds counts to their hours and drops hours past UsageKept.
func (a *Activity) Record(ctx context.Context, counts []Traffic) error {
	type key struct {
		igloo, source string
		hour          time.Time
	}
	sums := map[key]*Traffic{}
	var order []key
	for _, c := range counts {
		k := key{c.Igloo, c.Source, c.Hour.UTC().Truncate(time.Hour)}
		s, ok := sums[k]
		if !ok {
			s = &Traffic{Igloo: c.Igloo, Owner: c.Owner, Source: c.Source, Hour: k.hour}
			sums[k] = s
			order = append(order, k)
		}
		s.Connections += c.Connections
		s.BytesUp += c.BytesUp
		s.BytesDown += c.BytesDown
	}
	var p store.AddDataUsageParams
	for _, k := range order {
		s := sums[k]
		var igloo, owner pgtype.UUID
		if igloo.Scan(s.Igloo) != nil || owner.Scan(s.Owner) != nil {
			continue
		}
		p.IglooIds, p.UserIds, p.Slugs = append(p.IglooIds, igloo), append(p.UserIds, owner), append(p.Slugs, s.Source)
		p.Hours = append(p.Hours, pgtype.Timestamptz{Time: s.Hour, Valid: true})
		p.Connections, p.BytesUp, p.BytesDown = append(p.Connections, s.Connections), append(p.BytesUp, s.BytesUp), append(p.BytesDown, s.BytesDown)
	}
	q := store.New(a.pool)
	if len(p.Slugs) > 0 {
		if err := q.AddDataUsage(ctx, p); err != nil {
			return fmt.Errorf("data usage: %w", err)
		}
	}
	return a.purge(ctx, q)
}

// purge drops usage and credential issuances older than UsageKept, at most
// once an hour.
// shortcut: one fixed period for both until the retention settings of
// §21.1 name one per data type.
func (a *Activity) purge(ctx context.Context, q *store.Queries) error {
	a.mu.Lock()
	due := time.Since(a.purged) >= time.Hour
	if due {
		a.purged = time.Now()
	}
	a.mu.Unlock()
	if !due {
		return nil
	}
	before := pgtype.Timestamptz{Time: time.Now().Add(-UsageKept), Valid: true}
	if _, err := q.PurgeDataUsage(ctx, before); err != nil {
		return fmt.Errorf("data usage: purge: %w", err)
	}
	if _, err := q.PurgeDataIssues(ctx, before); err != nil {
		return fmt.Errorf("data issuances: purge: %w", err)
	}
	return nil
}

// FromProxy records the part of an egress proxy flush that went to the
// igloos' attached proxied sources. The proxy counts by host, so a host two
// sources share on different ports counts for the first.
func (a *Activity) FromProxy(ctx context.Context, rows []egress.UsageRow) error {
	slugs := map[string]map[string]string{} // igloo → host → slug
	var counts []Traffic
	for _, r := range rows {
		if r.Igloo == "" {
			continue // a refused address, never a data source
		}
		hosts, ok := slugs[r.Igloo]
		if !ok {
			targets, err := a.checker.proxied(ctx, r.Igloo)
			if err != nil {
				return err
			}
			hosts = map[string]string{}
			for _, t := range targets {
				if h := strings.ToLower(t.host); hosts[h] == "" {
					hosts[h] = t.slug
				}
			}
			slugs[r.Igloo] = hosts
		}
		if slug, ok := hosts[r.Host]; ok {
			counts = append(counts, Traffic{Igloo: r.Igloo, Owner: r.Owner, Source: slug, Hour: r.Minute,
				Connections: r.Connections, BytesUp: r.BytesUp, BytesDown: r.BytesDown})
		}
	}
	if len(counts) == 0 {
		return nil
	}
	return a.Record(ctx, counts)
}

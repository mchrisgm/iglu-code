// Package metering meters igloos (spec §14): what each has and uses every
// minute, folded into hours that say who they are billed to.
package metering

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// passKey names the advisory lock that lets one Iglu instance meter at a
// time: "igluusag" in ASCII.
const passKey int64 = 0x69676c7575736167

// KeepSamples is how long the minute rows stay (spec §14.1).
const KeepSamples = 7 * 24 * time.Hour

// Settings reads the settings registry.
type Settings interface {
	Decode(key string, into any) error
}

// Service meters igloos and answers what they cost.
type Service struct {
	pool *pgxpool.Pool
	// db is the pool, or a change approval's transaction.
	db       *store.DB
	settings Settings
	// Now is time.Now, or a test's clock.
	Now func() time.Time
	// Guests lists the cluster's guests and what they use (Proxmox's cluster
	// resources, which carry each guest's status/current figures).
	Guests func(ctx context.Context, kind string) ([]proxmox.Resource, error)
	// GPUs says how busy the GPUs of running igloos are, by igloo; nil without.
	GPUs func(ctx context.Context) (map[string]agentapi.GPU, error)
	// AI lists the AI catalogue's hosts.
	AI func(ctx context.Context) ([]aiproviders.Named, error)

	// HardStop says whether a person's policies stop them at a used-up budget
	// (budget.hard_budget_stop); Finance lists who decides about a group's.
	HardStop func(ctx context.Context, user string) (bool, error)
	Finance  func(ctx context.Context, group, costCentre string) ([]string, error)
	Notices  *notify.Service
	Audit    *audit.Log
}

// New returns the service; the rest is set before the first Pass.
func New(pool *pgxpool.Pool, settings Settings) *Service {
	return &Service{pool: pool, db: store.Route(pool), settings: settings, Now: time.Now}
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Pass records this minute, unless a pass already did, and works out the
// hours it changes. It runs more often than once a minute, so a late tick
// never skips one. A minute no server was up for is not counted.
func (s *Service) Pass(ctx context.Context) error {
	now := s.Now().UTC()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", passKey).Scan(&mine); err != nil || !mine {
			return err
		}
		q := store.New(tx)
		minute := at(now.Truncate(time.Minute))
		if done, err := q.MinuteSampled(ctx, minute); err != nil || done {
			return err
		}
		if err := s.sample(ctx, q, minute); err != nil {
			return fmt.Errorf("metering: sample: %w", err)
		}
		if err := s.fold(ctx, q, now); err != nil {
			return fmt.Errorf("metering: hours: %w", err)
		}
		return nil
	})
}

func (s *Service) sample(ctx context.Context, q *store.Queries, minute pgtype.Timestamptz) error {
	p := store.SampleUsageParams{Minute: minute, Vmids: []int32{}, Stopped: []int32{}, Cpu: []float32{}, MemoryMb: []int32{},
		GpuIgloos: []pgtype.UUID{}, GpuUsed: []float32{}, GpuMemory: []float32{}}
	if err := s.settings.Decode("usage.default_cost_centre", &p.DefaultCostCentre); err != nil {
		return err
	}
	// What igloos were given is what they are charged for by default, so it
	// counts whether or not Proxmox answers.
	guests, err := s.Guests(ctx, "vm")
	if err != nil {
		slog.WarnContext(ctx, "what igloos use could not be read, so only what they were given is metered", "event", "usage.guests_failed", "error", err.Error())
	}
	for _, g := range guests {
		if g.Status == "stopped" {
			p.Stopped = append(p.Stopped, int32(g.VMID)) //nolint:gosec // G115: Proxmox ids end at 999999999
		}
		p.Vmids = append(p.Vmids, int32(g.VMID)) //nolint:gosec // G115: Proxmox ids end at 999999999
		p.Cpu = append(p.Cpu, float32(g.CPU*g.MaxCPU))
		p.MemoryMb = append(p.MemoryMb, int32(min(g.Mem>>20, 1<<30))) //nolint:gosec // G115: bounded
	}
	if s.GPUs != nil {
		gpus, err := s.GPUs(ctx)
		if err != nil {
			return err
		}
		for id, g := range gpus {
			var igloo pgtype.UUID
			if err := igloo.Scan(id); err != nil {
				return err
			}
			used, memory := float32(-1), float32(-1)
			if g.Use != nil {
				used = float32(100 * *g.Use)
			}
			if g.MemoryMax > 0 {
				memory = 100 * float32(g.Memory) / float32(g.MemoryMax)
			}
			p.GpuIgloos, p.GpuUsed, p.GpuMemory = append(p.GpuIgloos, igloo), append(p.GpuUsed, used), append(p.GpuMemory, memory)
		}
	}
	if err := q.SampleUsage(ctx, p); err != nil {
		return err
	}
	return q.SampleTeamTemplates(ctx, store.SampleTeamTemplatesParams{Minute: minute, DefaultCostCentre: p.DefaultCostCentre})
}

// fold works out the hours since the last one that has rows, and the one
// before it, whose traffic may have been written late.
func (s *Service) fold(ctx context.Context, q *store.Queries, now time.Time) error {
	since := now.Add(-KeepSamples)
	last, err := q.UsageFoldedTo(ctx)
	if err == nil && last.Time.Add(-time.Hour).After(since) {
		since = last.Time.Add(-time.Hour)
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	hosts, err := s.AI(ctx)
	if err != nil {
		return err
	}
	p := store.FoldUsageParams{Since: at(since.Truncate(time.Hour)), Now: at(now), AiProviders: make([]string, len(hosts)), AiHosts: make([]string, len(hosts))}
	for i, h := range hosts {
		p.AiProviders[i], p.AiHosts[i] = h.Provider, h.Host
	}
	if err := q.FoldUsage(ctx, p); err != nil {
		return err
	}
	_, err = q.PurgeUsageSamples(ctx, store.PurgeUsageSamplesParams{Before: at(now.Add(-KeepSamples)), MaxRows: 50_000})
	return err
}

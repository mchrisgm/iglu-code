package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Settings gives global settings, as settings.Service does.
type Settings interface {
	Decode(key string, into any) error
}

// Limits are the admission limits (spec §12.9).
type Limits struct {
	CPUOvercommit, MemOvercommit float64
	DiskCeilingPct, MaxRunning   int
}

// LimitsFrom reads the limits, with the registry's defaults on a miss.
func LimitsFrom(s Settings) Limits {
	l := Limits{3, 1, 85, 0}
	if s != nil {
		_ = s.Decode("capacity.cpu_overcommit", &l.CPUOvercommit)
		_ = s.Decode("capacity.mem_overcommit", &l.MemOvercommit)
		_ = s.Decode("capacity.disk_ceiling_pct", &l.DiskCeilingPct)
		_ = s.Decode("capacity.max_running_igloos_global", &l.MaxRunning)
	}
	return l
}

// Gauge is one resource now: the cluster's size, what admission allows,
// what igloos have committed, and what is in use.
type Gauge struct {
	Size, Limit, Committed int64
	Used                   float64
}

// Snapshot is the cluster now. Sampled is when the sampler last read it;
// zero when it never has, and then only the running count is known.
type Snapshot struct {
	Cores, MemoryMB, DiskGB Gauge
	Running, MaxRunning     int
	Sampled                 time.Time
}

// Now reads the cluster's size from the sampled nodes, the live commitment,
// and the use from the last sample.
func (s *Service) Now(ctx context.Context, l Limits) (Snapshot, error) {
	q := store.New(s.pool)
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("capacity: nodes: %w", err)
	}
	c, err := q.ClusterCommitment(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("capacity: commitment: %w", err)
	}
	out := Snapshot{Running: int(c.RunningIgloos), MaxRunning: l.MaxRunning}
	out.Cores.Committed, out.MemoryMB.Committed, out.DiskGB.Committed = int64(c.Cores), c.MemoryMb, c.DiskGb
	for _, n := range nodes {
		if !n.Online {
			continue
		}
		out.Cores.Size += int64(n.Cores)
		out.MemoryMB.Size += n.MemoryMb
		out.DiskGB.Size += n.StorageGb
		if n.SampledAt.Time.After(out.Sampled) {
			out.Sampled = n.SampledAt.Time
		}
	}
	out.Cores.Limit = int64(float64(out.Cores.Size) * l.CPUOvercommit)
	out.MemoryMB.Limit = int64(float64(out.MemoryMB.Size) * l.MemOvercommit)
	out.DiskGB.Limit = out.DiskGB.Size * int64(l.DiskCeilingPct) / 100
	last, err := q.LatestCapacitySample(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	} else if err != nil {
		return Snapshot{}, fmt.Errorf("capacity: last sample: %w", err)
	}
	out.Cores.Used, out.MemoryMB.Used, out.DiskGB.Used = float64(last.CoresUsed), float64(last.MemoryUsedMb), float64(last.DiskUsedGb)
	return out, nil
}

// Ratios are the committed share of each limit and the used share of each
// size, by resource, for iglu_capacity_committed_ratio and
// iglu_host_usage_ratio (spec §19.2). A resource the sampler has not seen is
// left out.
func (n Snapshot) Ratios() (committed, used map[string]float64) {
	committed, used = map[string]float64{}, map[string]float64{}
	for name, g := range map[string]Gauge{"cpu": n.Cores, "memory": n.MemoryMB, "disk": n.DiskGB} {
		if g.Limit > 0 {
			committed[name] = float64(g.Committed) / float64(g.Limit)
		}
		if g.Size > 0 {
			used[name] = g.Used / float64(g.Size)
		}
	}
	if n.MaxRunning > 0 {
		committed["igloos"] = float64(n.Running) / float64(n.MaxRunning)
	}
	return committed, used
}

// Point is the highest of each value in one stretch of time.
type Point = store.CapacityHistoryRow

// Ranges are the capacity page's history spans and the stretch each point covers.
var Ranges = map[string]struct{ Span, Bucket time.Duration }{
	"24h": {24 * time.Hour, 15 * time.Minute},
	"7d":  {7 * 24 * time.Hour, 2 * time.Hour},
	"30d": {30 * 24 * time.Hour, 6 * time.Hour},
}

// History gives the points for one of Ranges up to now.
func (s *Service) History(ctx context.Context, span string, now time.Time) ([]Point, error) {
	r, ok := Ranges[span]
	if !ok {
		return nil, fmt.Errorf("capacity: no range %q", span)
	}
	return store.New(s.pool).CapacityHistory(ctx, store.CapacityHistoryParams{
		BucketSeconds: int32(r.Bucket.Seconds()), Since: pgtype.Timestamptz{Time: now.Add(-r.Span), Valid: true}})
}

// Forecast is a warning that a resource's committed share, on its trend over
// the last 7 days, reaches its limit within 14 days (spec §12.9).
type Forecast struct {
	Resource string
	Days     int
}

// Forecasts fits a straight line to each resource's committed share over the
// last 7 days and warns for those it takes to the limit within 14 days.
func (s *Service) Forecasts(ctx context.Context, l Limits, now time.Time) ([]Forecast, error) {
	points, err := s.History(ctx, "7d", now)
	if err != nil {
		return nil, err
	}
	return forecast(points, l, now), nil
}

func forecast(points []Point, l Limits, now time.Time) []Forecast {
	if len(points) < 6 {
		return nil // too little to call a trend
	}
	var out []Forecast
	for _, r := range []struct {
		name  string
		share func(p Point) float64
	}{
		{"cpu", func(p Point) float64 { return ratio(float64(p.CoresCommitted), float64(p.Cores)*l.CPUOvercommit) }},
		{"memory", func(p Point) float64 { return ratio(float64(p.MemoryCommittedMb), float64(p.MemoryMb)*l.MemOvercommit) }},
		{"disk", func(p Point) float64 {
			return ratio(float64(p.DiskCommittedGb), float64(p.DiskGb)*float64(l.DiskCeilingPct)/100)
		}},
	} {
		// Least squares over (days from now, share of the limit).
		var n, sx, sy, sxx, sxy float64
		for _, p := range points {
			x, y := -now.Sub(p.At.Time).Hours()/24, r.share(p)
			n, sx, sy, sxx, sxy = n+1, sx+x, sy+y, sxx+x*x, sxy+x*y
		}
		slope := (n*sxy - sx*sy) / (n*sxx - sx*sx)
		if slope <= 0 || math.IsNaN(slope) {
			continue
		}
		at := sy/n - slope*sx/n // the line's value now
		if days := (1 - at) / slope; days <= 14 {
			out = append(out, Forecast{Resource: r.name, Days: max(0, int(math.Ceil(days-1e-9)))})
		}
	}
	return out
}

func ratio(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return a / b
}

// Size is an igloo's cores and memory from its settings.
func Size(settings []byte) (cores, memoryMB int) {
	var s struct {
		Cores    int `json:"igloos.cores"`
		MemoryMB int `json:"igloos.memory_mb"`
	}
	_ = json.Unmarshal(settings, &s) // written by Iglu; a missing size reads 0
	return s.Cores, s.MemoryMB
}

// QueueItem is one request waiting for admission.
type QueueItem struct {
	ID, Name, Owner, OwnerName, Action, Reason string
	Since, Until                               time.Time
	// Priority is normal, priority_group or promoted.
	Priority, Group string
	Cores, MemoryMB int
}

// Consumer is a person or group and what their running igloos take.
type Consumer struct {
	ID, Name      string
	Cores, Igloos int
	MemoryMB      int64
}

// IdleIgloo is a running igloo nobody has used for a while.
type IdleIgloo struct {
	ID, Name, Owner, OwnerName string
	Cores, MemoryMB            int
	ActiveAt                   time.Time
}

// Lists are the capacity page's lists, before the caller filters them to
// what its reader may see.
type Lists struct {
	Queue          []QueueItem
	People, Groups []Consumer
	Idle           []IdleIgloo
}

const top = 10

var priorities = map[int16]string{0: "normal", 1: "priority_group", 2: "promoted"}

// Lists reads the queue in order, the top consumers per person and per
// group, and the igloos idle for over an hour.
func (s *Service) Lists(ctx context.Context, now time.Time) (Lists, error) {
	q := store.New(s.pool)
	var out Lists
	waits, err := q.AdmissionQueue(ctx)
	if err != nil {
		return out, fmt.Errorf("capacity: queue: %w", err)
	}
	for _, w := range waits {
		cores, mem := Size(w.SettingsJson)
		out.Queue = append(out.Queue, QueueItem{ID: w.ID.String(), Name: w.Name, Owner: w.OwnerID.String(), OwnerName: w.OwnerName,
			Action: w.WaitAction.String, Reason: w.WaitReason, Since: w.WaitSince.Time, Until: w.WaitUntil.Time,
			Priority: priorities[w.WaitPriority], Group: w.GroupName, Cores: cores, MemoryMB: mem})
	}
	people, err := q.TopConsumersByPerson(ctx, top)
	if err != nil {
		return out, fmt.Errorf("capacity: top people: %w", err)
	}
	for _, p := range people {
		out.People = append(out.People, Consumer{ID: p.ID.String(), Name: p.Name, Cores: int(p.Cores), Igloos: int(p.Igloos), MemoryMB: p.MemoryMb})
	}
	groups, err := q.TopConsumersByGroup(ctx, top)
	if err != nil {
		return out, fmt.Errorf("capacity: top groups: %w", err)
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, Consumer{ID: g.ID.String(), Name: g.Name, Cores: int(g.Cores), Igloos: int(g.Igloos), MemoryMB: g.MemoryMb})
	}
	idle, err := q.IdleRunningIgloos(ctx, store.IdleRunningIgloosParams{Before: pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true}, Top: 20})
	if err != nil {
		return out, fmt.Errorf("capacity: idle igloos: %w", err)
	}
	for _, ig := range idle {
		cores, mem := Size(ig.SettingsJson)
		out.Idle = append(out.Idle, IdleIgloo{ID: ig.ID.String(), Name: ig.Name, Owner: ig.OwnerID.String(), OwnerName: ig.OwnerName,
			Cores: cores, MemoryMB: mem, ActiveAt: ig.ActiveAt.Time})
	}
	return out, nil
}

package quotas

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Resources are the pooled limits a ratio can be taken of, as the metric's
// resource label names them.
var Resources = []string{"running_cores", "running_memory_gb", "running_igloos", "total_disk_gb", "gpus", "sites"}

// Ratios are how much of each of its limits a group uses, by resource; a
// resource with no limit is left out, and a limit of 0 reads 1 once anything
// uses it.
func Ratios(l Limits, u Usage) map[string]float64 {
	out := map[string]float64{}
	for i, used := range []float64{float64(u.RunningCores), float64(u.RunningMemoryMB) / 1024, float64(u.RunningIgloos), float64(u.TotalDiskGB), float64(u.GPUs), float64(u.Sites)} {
		limit := []*int{l.RunningCores, l.RunningMemoryGB, l.RunningIgloos, l.TotalDiskGB, l.GPUs, l.Sites}[i]
		switch {
		case limit == nil:
		case *limit == 0 && used > 0:
			out[Resources[i]] = 1
		case *limit == 0:
			out[Resources[i]] = 0
		default:
			out[Resources[i]] = used / float64(*limit)
		}
	}
	return out
}

// GroupRatios is what iglu_group_quota_used_ratio reports: each group with
// quotas, by name, and its ratios.
func (s *Service) GroupRatios(ctx context.Context) (map[string]map[string]float64, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]float64{}
	for _, q := range all {
		u, err := s.Usage(ctx, q.Group)
		if err != nil {
			return nil, err
		}
		out[q.GroupName] = Ratios(q.Limits, u)
	}
	return out, nil
}

// HotPool is one limit of a group that stayed nearly full.
type HotPool struct {
	Group, GroupName string
	// Resource is one of Resources, and Words how people call it.
	Resource, Words string
	// Used is the lowest share of the limit in the time looked at.
	Used   float64
	Shares []Share
}

// Share is how much of a limit was used at a time.
type Share struct {
	At   time.Time
	Used float64
}

const (
	keepFor   = 30 * 24 * time.Hour
	sampleGap = 5 * time.Minute
)

// Sample records what every group with quotas uses now and drops samples
// past 30 days. now is passed in so tests can move time.
func (s *Service) Sample(ctx context.Context, now time.Time) error {
	all, err := s.List(ctx)
	if err != nil {
		return err
	}
	q := store.New(s.db)
	at := pgtype.Timestamptz{Time: now.Truncate(time.Minute), Valid: true}
	for _, g := range all {
		u, err := s.Usage(ctx, g.Group)
		if err != nil {
			return err
		}
		k, _ := key(g.Group) // read from the table
		if err := q.InsertGroupQuotaSample(ctx, store.InsertGroupQuotaSampleParams{GroupID: k, At: at,
			RunningCores: int32(u.RunningCores), RunningMemoryMb: int32(u.RunningMemoryMB), RunningIgloos: int32(u.RunningIgloos), //nolint:gosec // sums of bounded sizes
			TotalDiskGb: int32(u.TotalDiskGB), Gpus: int32(u.GPUs), Sites: int32(u.Sites)}); err != nil { //nolint:gosec // sums of bounded sizes
			return fmt.Errorf("quotas: sample: %w", err)
		}
	}
	if err := q.DeleteGroupQuotaSamplesBefore(ctx, pgtype.Timestamptz{Time: now.Add(-keepFor), Valid: true}); err != nil {
		return fmt.Errorf("quotas: prune samples: %w", err)
	}
	return nil
}

// Hot lists the limits of which groups used share or more all through the
// window before now (spec §5.8: 90% sustained for an hour), which an anomaly
// rule tells their owners about.
func (s *Service) Hot(ctx context.Context, now time.Time, window time.Duration, share float64) ([]HotPool, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.db).GroupQuotaSamplesSince(ctx, pgtype.Timestamptz{Time: now.Add(-window), Valid: true})
	if err != nil {
		return nil, fmt.Errorf("quotas: recent samples: %w", err)
	}
	byGroup := map[string][]store.GroupQuotaSample{}
	for _, r := range rows {
		byGroup[r.GroupID.String()] = append(byGroup[r.GroupID.String()], r)
	}
	var out []HotPool
	for _, g := range all {
		samples := byGroup[g.Group]
		// The whole window must be covered, not just its last few minutes.
		if len(samples) == 0 || samples[0].At.Time.After(now.Add(-window+sampleGap)) {
			continue
		}
		hot := map[string]*HotPool{}
		for _, r := range samples {
			ratios := Ratios(g.Limits, Usage{RunningCores: int(r.RunningCores), RunningMemoryMB: int(r.RunningMemoryMb),
				RunningIgloos: int(r.RunningIgloos), TotalDiskGB: int(r.TotalDiskGb), GPUs: int(r.Gpus), Sites: int(r.Sites)})
			for res, v := range ratios {
				p := hot[res]
				if p == nil {
					p = &HotPool{Group: g.Group, GroupName: g.GroupName, Resource: res, Words: resourceWords[res], Used: v}
					hot[res] = p
				}
				p.Used, p.Shares = min(p.Used, v), append(p.Shares, Share{At: r.At.Time, Used: v})
			}
		}
		for _, res := range Resources {
			if p := hot[res]; p != nil && p.Used >= share {
				out = append(out, *p)
			}
		}
	}
	return out, nil
}

var resourceWords = map[string]string{
	"running_cores": "cores", "running_memory_gb": "memory", "running_igloos": "running igloos", "total_disk_gb": "disk", "gpus": "GPUs", "sites": "hosted sites",
}

// Point is a group's use in one hour, the highest sample of it.
type Point struct {
	At time.Time
	Usage
}

// History is a group's hourly use since since, oldest first.
func (s *Service) History(ctx context.Context, group string, since time.Time) ([]Point, error) {
	k, ok := key(group)
	if !ok {
		return nil, errNoGroup
	}
	rows, err := store.New(s.db).GroupQuotaHistory(ctx, store.GroupQuotaHistoryParams{GroupID: k, Since: pgtype.Timestamptz{Time: since, Valid: true}})
	if err != nil {
		return nil, fmt.Errorf("quotas: history: %w", err)
	}
	out := make([]Point, 0, len(rows))
	for _, r := range rows {
		out = append(out, Point{At: r.Hour.Time, Usage: Usage{RunningCores: int(r.RunningCores), RunningMemoryMB: int(r.RunningMemoryMb),
			RunningIgloos: int(r.RunningIgloos), TotalDiskGB: int(r.TotalDiskGb), GPUs: int(r.Gpus), Sites: int(r.Sites)}})
	}
	return out, nil
}

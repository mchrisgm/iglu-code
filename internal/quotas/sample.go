package quotas

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/notify"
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

// Notifier tells group owners about a pool kept nearly full.
type Notifier interface {
	SendOnce(ctx context.Context, key string, users []string, n notify.Notice) (bool, error)
}

// Hot is how full a pool must stay, and for how long, before its group's
// owners are told (spec §5.8: 90% sustained for an hour).
const (
	Hot       = 0.9
	HotFor    = time.Hour
	keepFor   = 30 * 24 * time.Hour
	sampleGap = 5 * time.Minute
)

// Sample records what every group with quotas uses now, drops samples past
// 30 days, and tells the owners of a group that has used 90% or more of a
// limit for the last hour, once a day for each limit. now is passed in so
// tests can move time.
func (s *Service) Sample(ctx context.Context, now time.Time, notices Notifier) error {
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
	if notices == nil {
		return nil
	}
	return s.warnHot(ctx, now, all, notices)
}

func (s *Service) warnHot(ctx context.Context, now time.Time, all []Quota, notices Notifier) error {
	q := store.New(s.db)
	rows, err := q.GroupQuotaSamplesSince(ctx, pgtype.Timestamptz{Time: now.Add(-HotFor), Valid: true})
	if err != nil {
		return fmt.Errorf("quotas: recent samples: %w", err)
	}
	byGroup := map[string][]store.GroupQuotaSample{}
	for _, r := range rows {
		byGroup[r.GroupID.String()] = append(byGroup[r.GroupID.String()], r)
	}
	for _, g := range all {
		samples := byGroup[g.Group]
		// The hour must be covered, not just its last few minutes.
		if len(samples) == 0 || samples[0].At.Time.After(now.Add(-HotFor+sampleGap)) {
			continue
		}
		low := map[string]float64{}
		for _, r := range samples {
			ratios := Ratios(g.Limits, Usage{RunningCores: int(r.RunningCores), RunningMemoryMB: int(r.RunningMemoryMb),
				RunningIgloos: int(r.RunningIgloos), TotalDiskGB: int(r.TotalDiskGb), GPUs: int(r.Gpus), Sites: int(r.Sites)})
			for res, v := range ratios {
				if m, seen := low[res]; !seen || v < m {
					low[res] = v
				}
			}
		}
		for _, res := range Resources {
			if v, ok := low[res]; !ok || v < Hot {
				continue
			}
			k, _ := key(g.Group)
			owners, err := q.GroupOwnerIDs(ctx, k)
			if err != nil {
				return fmt.Errorf("quotas: owners: %w", err)
			}
			users := make([]string, 0, len(owners))
			for _, o := range owners {
				users = append(users, o.String())
			}
			if len(users) == 0 {
				continue
			}
			body := "New igloos and starts for the team wait once the pool is full. Ask people to finish idle igloos, or ask an admin for a larger quota."
			if res == "sites" {
				body = "A new site is refused once the pool is full. Ask people to end sites they no longer need, or ask an admin for a larger quota."
			}
			if _, err := notices.SendOnce(ctx, "group_quota:"+g.Group+"/"+res+":"+now.UTC().Format("2006-01-02"), users, notify.Notice{
				Kind: notify.GroupQuotaHigh, Severity: "warning", Link: "/admin/groups/" + g.Group,
				Title: fmt.Sprintf("%s has used %d%% or more of its %s for an hour", g.GroupName, int(Hot*100), resourceWords[res]),
				Body:  body,
			}); err != nil {
				return err
			}
		}
	}
	return nil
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

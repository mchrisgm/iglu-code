package igloos

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// need is what an igloo adds to its billing group's pooled use.
type need struct{ cores, memoryMB, igloos, diskGB, gpus int }

// needOf reads an igloo's size from its settings and GPU columns; creating
// adds its disk too, while starting a stopped or saved one does not (its
// disk is counted already).
func needOf(settings, gpu []byte, creating bool) need {
	var s sizes
	_ = json.Unmarshal(settings, &s) // written by Iglu; a size it lacks counts as 0
	var g struct {
		Count int `json:"count"`
	}
	if len(gpu) > 0 {
		_ = json.Unmarshal(gpu, &g)
	}
	n := need{cores: s.Cores, memoryMB: s.MemoryMB, igloos: 1, gpus: g.Count}
	if creating {
		n.diskGB = s.DiskGB
	}
	return n
}

// admitTeam refuses when n would take any group up the billing group's
// chain past one of its pooled quotas (spec §5.8). It locks those quotas
// for the rest of q's transaction, so two admissions cannot both take the
// last of a pool. A billing group with no quota up its chain admits all.
func admitTeam(ctx context.Context, q *store.Queries, group pgtype.UUID, n need) error {
	if !group.Valid {
		return nil
	}
	chain, err := q.QuotaChain(ctx, group)
	if err != nil {
		return err
	}
	for _, c := range chain {
		used, err := q.GroupQuotaUsage(ctx, c.GroupQuota.GroupID)
		if err != nil {
			return err
		}
		l := c.GroupQuota
		for _, r := range []struct {
			limit      pgtype.Int4
			used, adds int
			unit       string
		}{
			{l.RunningCores, int(used.RunningCores), n.cores, "cores"},
			{l.RunningMemoryGb, (int(used.RunningMemoryMb) + 1023) / 1024, (n.memoryMB + 1023) / 1024, "GB of memory"},
			{l.RunningIgloos, int(used.RunningIgloos), n.igloos, "running igloos"},
			{l.TotalDiskGb, int(used.TotalDiskGb), n.diskGB, "GB of disk"},
			{l.Gpus, int(used.Gpus), n.gpus, "GPUs"},
		} {
			if r.limit.Valid && r.adds > 0 && r.used+r.adds > int(r.limit.Int32) {
				return &Refusal{Code: "team_capacity", Message: fmt.Sprintf("Waiting for team capacity: %s is using %d of %d %s.", c.GroupName, r.used, r.limit.Int32, r.unit)}
			}
		}
	}
	return nil
}

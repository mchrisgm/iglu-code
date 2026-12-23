package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// mockUsage is what each made-up igloo of the seed's history had, with the
// team it was billed to. They ran on weekdays from 8 to 18 UTC.
var mockUsage = []struct {
	owner, group, costCentre, name, template string
	cores, memoryGB, diskGB, savePointsGB    int
	aiAnHour, jobMinutesANight               int
}{
	{"alice", "Developers", "CC-300", "risk-dashboard", "base", 8, 16, 100, 30, 12, 45},
	{"alice", "Developers", "CC-300", "fx-dash", "base", 4, 8, 60, 10, 0, 0},
	{"kim", "Developers", "CC-300", "api-gateway", "base", 6, 12, 80, 15, 5, 0},
	{"kim", "Analysts", "CC-100", "factor-notebooks", "base", 4, 8, 50, 8, 0, 0},
	{"bob", "Analysts", "CC-100", "vol-surface", "base", 4, 8, 50, 12, 0, 20},
	{"pete", "Trading", "CC-110", "rates-desk", "base", 2, 4, 30, 5, 0, 0},
}

// mockBudgets are the teams' monthly budgets in GBP.
var mockBudgets = map[string]int{"Technology": 300, "Developers": 220, "Research": 120, "Analysts": 50, "Trading": 40, "Contractors": 25}

// seedMockUsage writes spec §30's usage rates, budgets and usage history once:
// this month so far and the two before it, and Analysts' top-up, which waits
// for ivan.
func seedMockUsage(ctx context.Context, pool *pgxpool.Pool, groupIDs map[string]string) error {
	made, err := pool.Exec(ctx, `
		INSERT INTO usage_rates (effective_from, currency, basis, per_vcpu_hour_running, per_gb_ram_hour_running, per_gb_day_disk, per_gb_day_snapshot,
			per_gb_day_archive, per_gb_day_backup, per_gb_egress, per_windows_vm_hour, per_ai_request_json, per_gpu_hour_json)
		SELECT date_trunc('month', now(), 'UTC') - interval '3 months', 'GBP', 'allocated', 0.02, 0.003, 0.003, 0.002, 0.0005, 0.001, 0.05, 0.04,
			'{"firm-gateway": 0.004}', '{"Tesla T4 (shared)": 0.15, "L4 (shared)": 0.2, "L4": 0.7, "Tesla V100 PCIe 32GB": 1.6, "A100 80GB PCIe 3g.40gb": 1.2}'
		WHERE NOT EXISTS (SELECT 1 FROM usage_rates)`)
	if err != nil || made.RowsAffected() == 0 {
		return err
	}
	for name, amount := range mockBudgets {
		if groupIDs[name] == "" {
			continue // the admin has reshaped the seed organisation
		}
		if _, err := pool.Exec(ctx, `INSERT INTO group_budgets (group_id, amount) VALUES ($1, $2) ON CONFLICT DO NOTHING`, groupIDs[name], amount); err != nil {
			return fmt.Errorf("mock budget %s: %w", name, err)
		}
	}
	for n, u := range mockUsage {
		owner, err := mockPerson(ctx, pool, u.owner)
		if err != nil {
			return err
		}
		if groupIDs[u.group] == "" {
			continue
		}
		// What it used of its cores and memory, its traffic and its AI requests
		// vary by the hour, the same way every time.
		if _, err := pool.Exec(ctx, `
			INSERT INTO usage_hourly
			SELECT ('00000000-0000-4000-8000-00000014' || lpad($1::int::text, 4, '0'))::uuid, h, $2::uuid, $3::uuid, $4, $5, $6,
				$7::int * up, $7 * up * (20 + n % 50) / 100.0, $8::int * up, $8 * up * (40 + n % 40) / 100.0,
				$9::int, $10::int, 0, $9 * 0.6, 0, up * (n % 7) * 0.03, up * (n % 5) * 0.2,
				CASE WHEN up * $11::int > 0 THEN jsonb_build_object('firm-gateway', $11 + n % 9) ELSE '{}' END, up * $11 * 0.0001,
				0, 0, CASE WHEN extract(hour FROM h AT TIME ZONE 'UTC') = 16 THEN up * $12::int / 60.0 ELSE 0 END, '{}', 0
			FROM generate_series(date_trunc('month', now(), 'UTC') - interval '2 months', now() - interval '2 hours', interval '1 hour') AS h,
				LATERAL (SELECT (extract(isodow FROM h AT TIME ZONE 'UTC') < 6 AND extract(hour FROM h AT TIME ZONE 'UTC') BETWEEN 8 AND 17)::int AS up,
					(extract(epoch FROM h) / 3600)::bigint * ($1 + 3) AS n) AS v`,
			n+1, owner, groupIDs[u.group], u.costCentre, u.name, u.template, u.cores, u.memoryGB, u.diskGB, u.savePointsGB, u.aiAnHour, u.jobMinutesANight); err != nil {
			return fmt.Errorf("mock usage of %s: %w", u.name, err)
		}
	}
	if groupIDs["Analysts"] == "" {
		return nil
	}
	jane, err := mockPerson(ctx, pool, "jane")
	if err != nil {
		return err
	}
	_, err = pool.Exec(ctx, `INSERT INTO budget_topups (group_id, month, amount, reason, requested_by)
		VALUES ($1, to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM'), 20, 'Year-end risk runs need two more notebooks.', $2)`, groupIDs["Analysts"], jane)
	return err
}

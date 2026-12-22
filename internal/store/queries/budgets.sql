-- name: RefreshGroupSpend :exec
-- What is billed to each group itself in the month so far.
INSERT INTO group_spend (group_id, month, spent, updated_at)
SELECT c.billing_group_id, @month::text, sum(c.cpu_cost + c.memory_cost + c.disk_cost + c.snapshot_cost + c.archive_cost + c.backup_cost
    + c.egress_cost + c.ai_cost + c.gpu_cost + c.windows_cost)::float8, @at
FROM usage_costs c JOIN groups g ON g.id = c.billing_group_id
WHERE c.hour >= @from_hour AND c.hour < @to_hour
GROUP BY c.billing_group_id
ON CONFLICT (group_id) DO UPDATE SET month = EXCLUDED.month, spent = EXCLUDED.spent, updated_at = EXCLUDED.updated_at;

-- name: BudgetStatuses :many
-- Groups with their budget, if any, and what they and the groups below them
-- spent this month: the groups asked for, or without any every group with an
-- amount.
WITH RECURSIVE asked (group_id) AS (
    SELECT g.id FROM groups g LEFT JOIN group_budgets b ON b.group_id = g.id
    WHERE g.id = ANY(@groups::uuid[]) OR cardinality(@groups::uuid[]) = 0 AND b.amount IS NOT NULL
), below (top, group_id, depth) AS (
    SELECT group_id, group_id, 0 FROM asked
    UNION
    SELECT b.top, p.group_id, b.depth + 1 FROM below b JOIN group_parents p ON p.parent_group_id = b.group_id WHERE b.depth < 10
)
SELECT g.id, g.name, coalesce(g.cost_centre, '')::text AS cost_centre, b.amount, b.alert_thresholds, coalesce(b.version, 0)::int AS version, b.updated_by, b.updated_at,
       b.change_request_id, coalesce(u.display_name, '')::text AS updated_by_name,
       coalesce((SELECT sum(s.spent) FROM group_spend s WHERE s.month = @month::text AND s.group_id IN (SELECT d.group_id FROM below d WHERE d.top = g.id)), 0)::float8 AS spent,
       coalesce((SELECT sum(t.amount) FROM budget_topups t WHERE t.month = @month::text AND t.group_id = g.id AND t.status = 'approved'), 0)::float8 AS topped_up
FROM asked a JOIN groups g ON g.id = a.group_id LEFT JOIN group_budgets b ON b.group_id = g.id LEFT JOIN users u ON u.id = b.updated_by
ORDER BY lower(g.name), g.id;

-- name: BudgetedUp :many
-- The groups with a budget up a billing group's chain, itself first.
WITH RECURSIVE up (group_id, depth) AS (
    SELECT @group_id::uuid, 0
    UNION
    SELECT p.parent_group_id, u.depth + 1 FROM up u JOIN group_parents p ON p.group_id = u.group_id WHERE u.depth < 10
)
SELECT b.group_id FROM group_budgets b JOIN up ON up.group_id = b.group_id
WHERE b.amount IS NOT NULL GROUP BY b.group_id ORDER BY min(up.depth), b.group_id;

-- name: BillingGroupsOf :many
-- The groups a person's igloos are billed to.
SELECT DISTINCT billing_group_id FROM igloos WHERE owner_id = @owner_id AND billing_group_id IS NOT NULL AND NOT practice ORDER BY 1;

-- name: InsertGroupBudget :execrows
INSERT INTO group_budgets (group_id, amount, alert_thresholds, updated_by)
VALUES (@group_id, sqlc.narg(amount), @alert_thresholds, sqlc.narg(updated_by)) ON CONFLICT (group_id) DO NOTHING;

-- name: UpdateGroupBudget :execrows
-- Only at the version the caller read.
UPDATE group_budgets SET amount = sqlc.narg(amount), alert_thresholds = @alert_thresholds, updated_by = sqlc.narg(updated_by),
    change_request_id = NULL, version = version + 1, updated_at = now()
WHERE group_id = @group_id AND version = @version;

-- name: StampGroupBudget :exec
UPDATE group_budgets SET change_request_id = @change_request_id WHERE group_id::text = @group_id::text;

-- name: BudgetTopUps :many
-- A group's top-ups for a month, the newest first.
SELECT sqlc.embed(t), coalesce(a.display_name, '')::text AS requested_by_name, coalesce(d.display_name, '')::text AS decided_by_name
FROM budget_topups t LEFT JOIN users a ON a.id = t.requested_by LEFT JOIN users d ON d.id = t.decided_by
WHERE t.group_id = @group_id AND t.month = @month ORDER BY t.id DESC;

-- name: PendingTopUps :many
-- The groups whose top-up for a month waits for a decision.
SELECT group_id FROM budget_topups WHERE month = @month AND status = 'pending';

-- name: InsertTopUp :one
INSERT INTO budget_topups (group_id, month, amount, reason, requested_by) VALUES (@group_id, @month, @amount, @reason, @requested_by) RETURNING *;

-- name: LockTopUp :one
SELECT * FROM budget_topups WHERE id = @id AND group_id = @group_id FOR UPDATE;

-- name: DecideTopUp :exec
UPDATE budget_topups SET status = @status, note = @note, decided_by = @decided_by, decided_at = @decided_at WHERE id = @id;

-- name: BudgetEvents :many
SELECT * FROM budget_events WHERE month = @month;

-- name: InsertBudgetEvent :execrows
INSERT INTO budget_events (group_id, month, threshold, spent, budget, at) VALUES (@group_id, @month, @threshold, @spent, @budget, @at) ON CONFLICT DO NOTHING;

-- name: DeleteBudgetEvents :exec
-- Thresholds a month has no longer crossed.
DELETE FROM budget_events WHERE group_id = @group_id AND month = @month AND NOT (threshold = ANY(@crossed::int[]));

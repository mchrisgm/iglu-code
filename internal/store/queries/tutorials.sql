-- name: TutorialProgressOf :many
SELECT * FROM tutorial_progress WHERE user_id = @user_id ORDER BY tutorial_id;

-- name: SaveTutorialProgress :one
-- Records where a person is in a tutorial. Moving to another version of it
-- starts the answers afresh; a pass is never taken back (spec §29.3).
INSERT INTO tutorial_progress (user_id, tutorial_id, version, status, step, answers, score, passed_version, passed_at, completed_at)
VALUES (@user_id, @tutorial_id, @version, @status, @step, @answers, sqlc.narg(score),
        CASE WHEN @passed::bool THEN @version::int END, CASE WHEN @passed::bool THEN now() END,
        CASE WHEN @status = 'completed' THEN now() END)
ON CONFLICT (user_id, tutorial_id) DO UPDATE SET
    version = EXCLUDED.version,
    status = EXCLUDED.status,
    step = EXCLUDED.step,
    answers = EXCLUDED.answers,
    score = coalesce(EXCLUDED.score, CASE WHEN tutorial_progress.version = EXCLUDED.version THEN tutorial_progress.score END),
    passed_version = coalesce(EXCLUDED.passed_version, tutorial_progress.passed_version),
    passed_at = coalesce(EXCLUDED.passed_at, tutorial_progress.passed_at),
    completed_at = coalesce(EXCLUDED.completed_at, tutorial_progress.completed_at),
    started_at = CASE WHEN tutorial_progress.status = 'completed' AND EXCLUDED.status = 'in_progress' AND EXCLUDED.step = 0 THEN now() ELSE tutorial_progress.started_at END,
    updated_at = now()
RETURNING *;

-- name: LatestAuditID :one
SELECT coalesce(max(id), 0)::bigint FROM audit_events;

-- name: ActivityOf :many
-- A person's own successful actions after an audit id, for the events that
-- complete tutorial steps (spec §29.3). A job counts once it has a schedule.
SELECT id, action, target_type, target_id
FROM audit_events
WHERE actor_user_id = @actor AND id > @after AND outcome = 'success' AND action = ANY(@actions::text[])
  AND (target_type <> 'job' OR details_json ->> 'schedule' IS NOT NULL)
ORDER BY id
LIMIT 50;

-- name: LearningReportMembers :many
-- The people a completion report covers, once for each group they are in:
-- directly, through a group nested under it, and Everyone (spec §29.3), for
-- the groups or people a learning.report scope or group ownership reaches.
WITH RECURSIVE people AS (
    SELECT id FROM users WHERE status = 'active' AND merged_into IS NULL
), m (user_id, group_id, depth) AS (
    SELECT p.id, mg.group_id, 0 FROM people p CROSS JOIN LATERAL member_groups_of(p.id) AS mg(group_id)
    UNION
    SELECT m.user_id, gp.parent_group_id, m.depth + 1
    FROM m JOIN group_parents gp ON gp.group_id = m.group_id
    WHERE m.depth < 10
), member AS (
    SELECT DISTINCT user_id, group_id FROM m
    UNION
    SELECT p.id, g.id FROM people p, groups g WHERE g.is_builtin AND g.name = 'Everyone'
)
SELECT g.id AS group_id, g.name AS group_name, u.id AS user_id
FROM member
JOIN groups g ON g.id = member.group_id
JOIN users u ON u.id = member.user_id
WHERE @everywhere::bool OR g.id = ANY(@groups::uuid[]) OR u.cost_centre = ANY(@cost_centres::text[])
ORDER BY g.name, g.id, u.id;

-- name: TutorialProgressOfUsers :many
SELECT * FROM tutorial_progress WHERE user_id = ANY(@users::uuid[]);

-- name: WorkspaceStepsOf :many
-- The walkthrough steps a person's igloos reported, as walkthrough/step.
SELECT DISTINCT target_id FROM audit_events
WHERE action = 'tutorial.workspace_step' AND actor_user_id = $1 AND outcome = 'success'
ORDER BY target_id;

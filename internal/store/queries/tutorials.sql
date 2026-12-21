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

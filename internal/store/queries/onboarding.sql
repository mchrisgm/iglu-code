-- name: OnboardingOf :one
-- A person's onboarding, made on first read: whats_new_seen starts at the
-- running version, so a new person is not told what is new to others.
INSERT INTO onboarding_progress (user_id, whats_new_seen) VALUES (@user_id, @latest)
ON CONFLICT (user_id) DO UPDATE SET user_id = EXCLUDED.user_id
RETURNING *;

-- name: OnboardingDoneSteps :many
-- Which getting-started steps a person's own successful actions show done
-- (spec §29.1). A practice igloo is not their first igloo.
SELECT DISTINCT action FROM audit_events
WHERE actor_user_id = @user_id AND outcome = 'success'
  AND action IN ('igloo.create', 'igloo.open', 'igloo.finish', 'site.create', 'data.attach')
  AND NOT (action = 'igloo.create' AND details_json ? 'practice_for')
UNION ALL
-- Not an audit action: a project of theirs started from a guided sample.
SELECT 'project.sample' FROM project_setups s JOIN projects p ON p.id = s.project_id
WHERE p.owner_id = @user_id AND s.template_id IN ('analyst-sample', 'developer-sample');

-- name: MarkOnboardingSteps :one
-- Records steps first seen done now; steps already recorded keep their time.
UPDATE onboarding_progress SET steps = @steps::jsonb || steps, updated_at = now()
WHERE user_id = @user_id RETURNING *;

-- name: SaveOnboarding :one
UPDATE onboarding_progress SET
    welcome = coalesce(sqlc.narg(welcome)::text, welcome),
    welcome_at = CASE WHEN sqlc.narg(welcome)::text IS NOT NULL THEN now() ELSE welcome_at END,
    checklist_dismissed_at = CASE WHEN sqlc.narg(dismiss)::boolean THEN coalesce(checklist_dismissed_at, now())
                                  WHEN sqlc.narg(dismiss)::boolean = false THEN NULL ELSE checklist_dismissed_at END,
    whats_new_seen = coalesce(sqlc.narg(whats_new_seen)::text, whats_new_seen),
    nudges_off = coalesce(sqlc.narg(nudges_off)::boolean, nudges_off),
    nudges_dismissed = CASE WHEN sqlc.narg(dismiss_nudge)::text IS NULL OR sqlc.narg(dismiss_nudge)::text = ANY(nudges_dismissed) THEN nudges_dismissed
                            ELSE array_append(nudges_dismissed, sqlc.narg(dismiss_nudge)::text) END,
    updated_at = now()
WHERE user_id = @user_id RETURNING *;

-- name: SetPersona :exec
-- The welcome's persona question (spec §4.2, §29.1).
UPDATE users SET persona = @persona WHERE id = @user_id;

-- name: TrainingBasis :one
-- When the person first signed in, which required training is due from.
SELECT created_at FROM users WHERE id = @user_id;

-- name: TrainingDueOf :many
SELECT tutorial_id, due_at FROM training_due WHERE user_id = @user_id;

-- name: PutTrainingDue :one
-- Keeps the first date set for a lapsed pass.
INSERT INTO training_due (user_id, tutorial_id, due_at) VALUES (@user_id, @tutorial_id, @due_at)
ON CONFLICT (user_id, tutorial_id) DO UPDATE SET due_at = training_due.due_at
RETURNING due_at;

-- name: DropTrainingDue :exec
DELETE FROM training_due WHERE user_id = @user_id AND tutorial_id = @tutorial_id;

-- name: ActiveUserIDs :many
-- Everyone who can sign in, for the training reminders.
SELECT id FROM users WHERE status = 'active' AND merged_into IS NULL ORDER BY id;

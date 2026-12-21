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
  AND NOT (action = 'igloo.create' AND details_json ? 'practice_for');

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
    updated_at = now()
WHERE user_id = @user_id RETURNING *;

-- name: SetPersona :exec
-- The welcome's persona question (spec §4.2, §29.1).
UPDATE users SET persona = @persona WHERE id = @user_id;

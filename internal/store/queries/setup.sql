-- name: SetupProgress :one
SELECT steps FROM setup_progress WHERE id;

-- name: SaveSetupStep :exec
-- Records one step's entry; null removes it.
INSERT INTO setup_progress (id, steps) VALUES (true, jsonb_strip_nulls(jsonb_build_object(@step::text, @entry::jsonb)))
ON CONFLICT (id) DO UPDATE SET steps = jsonb_strip_nulls(setup_progress.steps || jsonb_build_object(@step::text, @entry::jsonb)), updated_at = now();

-- name: ProvidersSignedInWith :many
-- The sign-in providers someone has signed in with: an identity is made by
-- a sign-in, or by linking an account, which signs in to it.
SELECT DISTINCT provider FROM identities;

-- name: SetupFacts :one
-- What the setup wizard reads from Iglu itself (spec §29.3).
SELECT
    EXISTS (SELECT 1 FROM config_imports WHERE status = 'applied') AS imported,
    EXISTS (SELECT 1 FROM groups WHERE NOT is_builtin) AS has_groups,
    EXISTS (SELECT 1 FROM templates WHERE status = 'current') AS has_template;

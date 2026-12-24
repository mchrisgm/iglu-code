-- name: PersonalSecrets :many
-- A person's own secrets, by name (spec §12.10).
SELECT * FROM personal_secrets WHERE user_id = @user_id ORDER BY name;

-- name: CountPersonalSecrets :one
SELECT count(*) FROM personal_secrets WHERE user_id = @user_id;

-- name: InsertPersonalSecret :one
INSERT INTO personal_secrets (id, user_id, name, value_enc, description, delivery, igloo_ids, expires_at)
VALUES (@id, @user_id, @name, @value_enc, @description, @delivery, @igloo_ids, @expires_at)
ON CONFLICT (user_id, name) DO NOTHING
RETURNING *;

-- name: UpdatePersonalSecret :one
-- Changes everything but the value; a new value comes with RotatePersonalSecret.
UPDATE personal_secrets SET description = @description, delivery = @delivery, igloo_ids = @igloo_ids, expires_at = @expires_at
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: RotatePersonalSecret :execrows
UPDATE personal_secrets SET value_enc = @value_enc, rotated_at = now() WHERE id = @id AND user_id = @user_id;

-- name: DeletePersonalSecret :one
DELETE FROM personal_secrets WHERE id = @id AND user_id = @user_id RETURNING name;

-- name: DeletePersonalSecretsOfLongSuspended :many
-- Deletes the personal secrets of people suspended since before @before,
-- with their igloos (spec §12.10), unless an igloo of theirs is on legal hold.
DELETE FROM personal_secrets p USING users u
WHERE u.id = p.user_id AND u.status = 'suspended' AND u.suspended_at < @before AND NOT directory_vouches(u.id)
  AND NOT EXISTS (SELECT 1 FROM igloos i WHERE i.owner_id = u.id AND i.legal_hold)
RETURNING p.user_id, p.name;

-- name: ExpiringPersonalSecrets :many
-- Personal secrets that expire within the window, for their owners' reminders.
SELECT id, user_id, name, expires_at::timestamptz AS expires_at
FROM personal_secrets
WHERE expires_at > @now::timestamptz AND expires_at <= @until::timestamptz
ORDER BY expires_at, id;

-- name: ScopePersonalSecretsToMoved :exec
-- A moved igloo takes over the secrets scoped to the one it moves from
-- (spec §12.7: secrets are re-attached).
UPDATE personal_secrets SET igloo_ids = array_append(igloo_ids, @moved_to::uuid)
WHERE user_id = @user_id AND @moved_from::uuid = ANY(igloo_ids);

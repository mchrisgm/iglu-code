-- name: BreakGlass :one
SELECT * FROM break_glass;

-- name: BreakGlassForUpdate :one
-- Signing in burns the password and the TOTP step, so tries run one at a time.
SELECT * FROM break_glass FOR UPDATE;

-- name: InsertBreakGlass :exec
INSERT INTO break_glass (user_id, totp_secret_enc) VALUES (@user_id, @totp_secret_enc);

-- name: SetBreakGlassSecret :exec
-- A new TOTP secret also switches the account off.
UPDATE break_glass SET totp_secret_enc = @totp_secret_enc, password_hash = NULL, enabled_until = NULL, last_step = 0;

-- name: EnableBreakGlass :exec
UPDATE break_glass SET password_hash = @password_hash, enabled_until = @enabled_until;

-- name: DisableBreakGlass :exec
UPDATE break_glass SET password_hash = NULL, enabled_until = NULL;

-- name: UseBreakGlass :exec
-- A sign-in uses the one-time password and the TOTP step up.
UPDATE break_glass SET password_hash = NULL, last_step = @last_step;

-- name: IsBreakGlassUser :one
SELECT EXISTS (SELECT 1 FROM break_glass WHERE user_id = @user_id);

-- name: ResealBreakGlass :exec
UPDATE break_glass SET totp_secret_enc = @totp_secret_enc;

-- name: Installation :one
-- What the first start saved (extension spec §45); no row for an installation
-- that its environment configures.
SELECT kind, values_enc, passcode_anywhere, features_off, set_up_at FROM installation;

-- name: DatabaseInUse :one
-- Whether anybody has used this database: then it is never set up from the
-- browser, whatever its environment has lost.
SELECT EXISTS (SELECT 1 FROM installation) OR EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM settings) OR EXISTS (SELECT 1 FROM role_assignments);

-- name: SaveInstallation :execrows
-- Whoever finishes the first start first has it.
INSERT INTO installation (kind, values_enc, owner_id, passcode_hash, features_off)
VALUES (@kind, @values_enc, @owner_id, @passcode_hash, @features_off)
ON CONFLICT (one) DO NOTHING;

-- name: SetInstallationValues :exec
UPDATE installation SET values_enc = @values_enc;

-- name: HomeOwner :one
SELECT u.id, u.display_name FROM installation i JOIN users u ON u.id = i.owner_id;

-- name: CountPasscodeTry :one
-- Counts a try as a wrong one before it is looked at, so that many at once
-- cannot get past the limit. The hour begins with its first.
UPDATE installation SET
    wrong_passcodes = CASE WHEN wrong_since < @hour_ago THEN 1 ELSE wrong_passcodes + 1 END,
    wrong_since = CASE WHEN wrong_since < @hour_ago THEN @now ELSE wrong_since END
WHERE kind = 'home'
RETURNING wrong_passcodes, wrong_since, passcode_hash;

-- name: UncountPasscodeTry :exec
UPDATE installation SET wrong_passcodes = greatest(0, wrong_passcodes - 1);

-- name: SetPasscode :execrows
UPDATE installation SET passcode_hash = @passcode_hash, wrong_passcodes = 0 WHERE kind = 'home';

-- name: SetPasscodeAnywhere :exec
UPDATE installation SET passcode_anywhere = @anywhere WHERE kind = 'home';

-- name: SetFeaturesOff :exec
UPDATE installation SET features_off = @features_off WHERE kind = 'home';

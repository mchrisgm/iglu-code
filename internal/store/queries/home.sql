-- name: Installation :one
-- What the first start saved (extension spec §45); no row for an installation
-- that its environment configures.
SELECT kind, values_enc, passcode_anywhere, features_off, set_up_at FROM installation;

-- name: LockInstallation :exec
-- Two that write the policy of a home take turns.
SELECT FROM installation FOR UPDATE;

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

-- name: SetFeaturesOff :execrows
UPDATE installation SET features_off = @features_off WHERE kind = 'home';

-- name: HomeCatalogues :one
-- Everything that the owner of a home may use, for the "Home" policy (§46.2),
-- and what tells whether a feature can work yet.
SELECT
    ARRAY(SELECT DISTINCT id FROM templates WHERE kind = 'lxc' ORDER BY id)::text[] AS containers,
    ARRAY(SELECT DISTINCT id FROM templates WHERE kind = 'vm_linux' ORDER BY id)::text[] AS linux_vms,
    ARRAY(SELECT DISTINCT id FROM templates WHERE kind = 'vm_windows' ORDER BY id)::text[] AS windows_vms,
    ARRAY(SELECT id FROM egress_sets ORDER BY id)::text[] AS egress_sets,
    ARRAY(SELECT id FROM package_profiles ORDER BY id)::text[] AS package_profiles,
    ARRAY(SELECT id FROM ai_providers ORDER BY id)::text[] AS ai_providers,
    ARRAY(SELECT id FROM repo_locations ORDER BY id)::text[] AS repo_locations,
    ARRAY(SELECT id FROM repo_templates ORDER BY id)::text[] AS repo_templates,
    ARRAY(SELECT DISTINCT lang FROM runtimes ORDER BY lang)::text[] AS runtimes,
    -- A source and one way to sign in to it, such as nas:service.
    ARRAY(SELECT d.slug || ':' || m FROM data_sources d, unnest(d.auth_modes_allowed) m ORDER BY d.slug, m)::text[] AS data_sources,
    (SELECT coalesce(max(cores), 0) FROM capacity_nodes)::int AS cores,
    (SELECT coalesce(max(memory_mb), 0) FROM capacity_nodes)::bigint AS memory_mb,
    (SELECT coalesce(max(storage_gb), 0) FROM capacity_nodes)::bigint AS storage_gb,
    (SELECT coalesce(max(gpus), 0) FROM capacity_nodes)::int AS gpus,
    EXISTS (SELECT 1 FROM settings WHERE key = 'backup.storage' AND value_json <> '""') AS backup_storage;

-- name: HomeHTTPS :one
SELECT https_ca_pem, https_key_enc, https_hosts, https_only FROM installation WHERE kind = 'home';

-- name: SetHomeCertificate :exec
UPDATE installation SET https_ca_pem = @ca_pem, https_key_enc = @key_enc, https_hosts = @hosts WHERE kind = 'home';

-- name: SetHTTPSOnly :exec
-- Refusing plain HTTP ends the sign-ins of assistants and of the iglu command,
-- whose tokens may have crossed the network where somebody could read them.
WITH ended AS (UPDATE cli_tokens SET revoked_at = now() WHERE @https_only AND revoked_at IS NULL)
UPDATE installation SET https_only = @https_only WHERE kind = 'home';

-- name: HomeBackups :one
SELECT backup_passphrase_enc, backup_folder, backup_at, backup_problem FROM installation WHERE kind = 'home';

-- name: SetBackupPassphrase :execrows
UPDATE installation SET backup_passphrase_enc = @passphrase_enc WHERE kind = 'home';

-- name: SetBackupFolder :exec
UPDATE installation SET backup_folder = @folder, backup_at = @at, backup_problem = '' WHERE kind = 'home';

-- name: SetBackupOutcome :exec
-- Of a backup into that folder: the owner may have chosen another one meanwhile.
UPDATE installation SET backup_at = @at, backup_problem = @problem WHERE kind = 'home' AND backup_folder = @folder;

-- name: EndTokens :exec
-- Signs out every assistant and iglu command.
UPDATE cli_tokens SET revoked_at = now() WHERE revoked_at IS NULL;

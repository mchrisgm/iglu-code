-- +goose Up
-- Cold archive (spec §12.8). archive_ref, there since 00026, names the backup
-- an igloo has on the archive storage. archived_at is when it was made, and
-- is set for as long as that backup, not a container, is the igloo: from the
-- archiving until a resume has it running again. The container id stays the
-- igloo's while the backup is there, as Proxmox files backups by it.
ALTER TABLE igloos
    ADD COLUMN archived_at   timestamptz,
    ADD COLUMN archive_vmid  integer,
    ADD COLUMN archive_node  text, -- where it was made; the igloo may move on
    ADD COLUMN archive_ip    inet, -- the address to ask for again
    ADD COLUMN archive_bytes bigint NOT NULL DEFAULT 0 CHECK (archive_bytes >= 0),
    -- The last warning its owner got, as <stage>:<date>, and when.
    ADD COLUMN archive_notice    text NOT NULL DEFAULT '',
    ADD COLUMN archive_notice_at timestamptz,
    -- When its last resume from the archive began: a backup filed under its
    -- container id before that is an earlier igloo's.
    ADD COLUMN resumed_at timestamptz;

-- saved_at is now kept: since when the igloo has been saved, through a move
-- to another node or an archiving that failed.
UPDATE igloos SET saved_at = status_at WHERE status = 'saved';

-- +goose Down
ALTER TABLE igloos
    DROP COLUMN resumed_at,
    DROP COLUMN archive_notice_at,
    DROP COLUMN archive_notice,
    DROP COLUMN archive_bytes,
    DROP COLUMN archive_ip,
    DROP COLUMN archive_node,
    DROP COLUMN archive_vmid,
    DROP COLUMN archived_at;

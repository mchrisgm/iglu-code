-- Virtual machine igloos (spec §12.18): what a template's igloos are, and the
-- save point that holds the running programs of a saved one.

-- +goose Up
ALTER TABLE templates ADD COLUMN kind text NOT NULL DEFAULT 'lxc' CHECK (kind IN ('lxc', 'vm_linux', 'vm_windows'));

-- Set by a Finish that kept the memory (saving.vm_ram_snapshots): resuming goes
-- back to this save point. Anything else that starts the igloo clears it.
ALTER TABLE igloos ADD COLUMN programs_point text;

-- The igloo's disk went back to a save point, whose agent may have credentials
-- from before the last rotation (spec §12.3): it may enrol again until it has
-- new ones.
ALTER TABLE igloos ADD COLUMN agent_rolled_back boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE igloos DROP COLUMN agent_rolled_back;
ALTER TABLE igloos DROP COLUMN programs_point;
ALTER TABLE templates DROP COLUMN kind;

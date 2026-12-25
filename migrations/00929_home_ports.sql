-- +goose Up
-- The port that an app of an igloo or a site has at home, in place of a name
-- of its own (extension spec §47). A row stays when its igloo or site is gone:
-- the port that was given longest ago is the next to be given again.
CREATE TABLE home_ports (
    port     integer     PRIMARY KEY CHECK (port BETWEEN 1 AND 65535),
    igloo_id uuid        REFERENCES igloos (id) ON DELETE SET NULL,
    app      text        NOT NULL DEFAULT '',
    site_id  uuid        REFERENCES sites (id) ON DELETE SET NULL,
    given_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (igloo_id, app),
    UNIQUE (site_id)
);

-- +goose Down
DROP TABLE home_ports;

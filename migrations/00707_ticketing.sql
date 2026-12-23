-- +goose Up
-- Ticketing with ServiceNow and Jira (spec §13.5): which tools Iglu reaches,
-- and which of its requests become tickets there.
CREATE TABLE ticket_integrations (
    id         text        PRIMARY KEY,
    name       text        NOT NULL,
    provider   text        NOT NULL CHECK (provider IN ('servicenow', 'jira_cloud', 'jira_dc')),
    -- Where people open it, such as https://firm.service-now.com.
    base_url   text        NOT NULL,
    auth       text        NOT NULL CHECK (auth IN ('oauth', 'basic', 'token')),
    -- The client id (oauth) or the account (basic); empty with a token.
    username   text        NOT NULL DEFAULT '',
    -- Jira Cloud's id of the site, which its API addresses hold with oauth.
    cloud_id   text        NOT NULL DEFAULT '',
    -- Names in Key Vault, never the secrets.
    secret_ref         text NOT NULL,
    webhook_secret_ref text NOT NULL DEFAULT '',
    -- Where webhooks may come from; ServiceNow needs at least one.
    webhook_ips cidr[]      NOT NULL DEFAULT '{}',
    enabled    boolean     NOT NULL,
    version    integer     NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ticket_integrations_name ON ticket_integrations (lower(name));

-- One row for each kind of request that an admin has mapped.
CREATE TABLE ticket_mappings (
    kind            text    PRIMARY KEY,
    create_ticket   boolean NOT NULL,
    integration_id  text    NOT NULL REFERENCES ticket_integrations (id),
    -- A ServiceNow table, or a Jira project's key.
    target          text    NOT NULL,
    -- A ServiceNow category, or a Jira issue type.
    category        text    NOT NULL DEFAULT '',
    -- The tool's field to the template of its value.
    fields          jsonb   NOT NULL,
    approval_source text    NOT NULL DEFAULT 'iglu' CHECK (approval_source IN ('iglu', 'ticket', 'either')),
    -- The field that holds the decision (ServiceNow; Jira's is its status).
    state_field     text    NOT NULL DEFAULT '',
    approved_states text[]  NOT NULL DEFAULT '{}',
    rejected_states text[]  NOT NULL DEFAULT '{}',
    -- The state a ticket gets once its request is over; empty leaves it alone.
    closed_state    text    NOT NULL DEFAULT '',
    close_fields    jsonb   NOT NULL DEFAULT '{}',
    version         integer NOT NULL DEFAULT 1,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ticket_mappings_integration ON ticket_mappings (integration_id);

-- +goose Down
DROP TABLE ticket_mappings;
DROP TABLE ticket_integrations;

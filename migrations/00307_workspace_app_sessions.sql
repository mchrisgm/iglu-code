-- +goose Up
-- Each workspace app has its own host, https://<short id>--<app>.<domain>/
-- (spec §12.15), so a ticket and the cookie it buys are for one app.
ALTER TABLE workspace_tickets ADD COLUMN app text NOT NULL DEFAULT 'vscode'
    CHECK (app IN ('vscode', 'jupyterlab', 'rstudio', 'terminal'));
ALTER TABLE workspace_sessions ADD COLUMN app text NOT NULL DEFAULT 'vscode'
    CHECK (app IN ('vscode', 'jupyterlab', 'rstudio', 'terminal'));

-- +goose Down
ALTER TABLE workspace_sessions DROP COLUMN app;
ALTER TABLE workspace_tickets DROP COLUMN app;

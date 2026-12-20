-- +goose Up
-- The workspace apps each template version ships (spec §12.15,
-- templates.apps[]). Every template built so far ships code-server only.
ALTER TABLE templates ADD COLUMN apps text[] NOT NULL DEFAULT '{vscode}'
    CHECK (cardinality(apps) BETWEEN 1 AND 5 AND apps <@ '{vscode,jupyterlab,rstudio,terminal,desktop}');

-- +goose Down
ALTER TABLE templates DROP COLUMN apps;

-- +goose Up
-- The guided samples (spec §29.1). The learning.samples policy field offers
-- them, so no policy has to list them as repository templates.
INSERT INTO repo_templates (id, name, description, source, ref, placeholders, suggested_igloo_template) VALUES
    ('analyst-sample', 'Analyst sample', 'A guided sample: load a CSV, chart it in a notebook and host it as my-first-app.', 'builtin', 'analyst-sample', '{project,owner_name,year}', 'python-data'),
    ('developer-sample', 'Developer sample', 'A guided sample: a small API with tests and a hosted docs page.', 'builtin', 'developer-sample', '{project,owner_name,year}', 'python-data')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM repo_templates WHERE id IN ('analyst-sample', 'developer-sample') AND source = 'builtin';

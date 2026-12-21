-- +goose Up
-- Who has ticked the firm's AI usage policy for which provider (spec
-- §12.11): once per person and provider, with the words they ticked.
CREATE TABLE ai_policy_acks (
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider_id     text        NOT NULL REFERENCES ai_providers (id),
    text            text        NOT NULL CHECK (length(text) BETWEEN 1 AND 500),
    acknowledged_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, provider_id)
);

-- +goose Down
DROP TABLE ai_policy_acks;

-- +goose Up
-- Offers to hand an igloo over to someone else (spec §25.2): its owner's, or
-- an admin's, whose message is their reason. The igloo stays where it is until
-- the recipient accepts.
CREATE TABLE transfer_offers (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    igloo_id     uuid        NOT NULL REFERENCES igloos (id) ON DELETE CASCADE,
    from_user_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    to_user_id   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- Who offered it: from_user_id, or an admin.
    offered_by   uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    message      text        NOT NULL DEFAULT '' CHECK (length(message) <= 2000),
    status       text        NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'accepted', 'declined', 'withdrawn', 'expired')),
    -- Why the recipient's last yes did not go through, while the offer is open.
    problem      text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    decided_at   timestamptz,
    CHECK (from_user_id <> to_user_id)
);
CREATE UNIQUE INDEX transfer_offers_open ON transfer_offers (igloo_id) WHERE status = 'open';
CREATE INDEX transfer_offers_igloo ON transfer_offers (igloo_id);
CREATE INDEX transfer_offers_from ON transfer_offers (from_user_id);
CREATE INDEX transfer_offers_to ON transfer_offers (to_user_id);
CREATE INDEX transfer_offers_by ON transfer_offers (offered_by);

-- +goose Down
DROP TABLE transfer_offers;

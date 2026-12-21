-- The outbox table every service copies into its own migrations. Rows are written in the same
-- transaction as the state change and published by the relay.
CREATE TABLE outbox (
    id           bigserial   PRIMARY KEY,
    subject      text        NOT NULL,
    envelope     jsonb       NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    attempts     integer     NOT NULL DEFAULT 0,
    last_error   text
);

-- The relay polls only unpublished rows, in id order.
CREATE INDEX outbox_pending_idx ON outbox (id) WHERE published_at IS NULL;

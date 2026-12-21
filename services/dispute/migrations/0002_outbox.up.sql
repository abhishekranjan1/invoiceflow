-- Transactional outbox (same shape as pkg/platform/outbox/outbox.sql) and the consumer dedupe table.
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

-- A consumer records (event id, consumer name) here in the same transaction as its effect.
CREATE TABLE processed_events (
    event_id     text        NOT NULL,
    consumer     text        NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, consumer)
);

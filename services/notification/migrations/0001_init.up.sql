-- Notification service schema.

-- One row per reminder email attempt that reached a final outcome.
CREATE TABLE deliveries (
    id               text        PRIMARY KEY,
    tenant_id        text        NOT NULL,
    -- One delivery per command: a redelivered command can never record (or send) twice.
    command_id       text        NOT NULL UNIQUE,
    invoice_id       text        NOT NULL,
    step             integer     NOT NULL CHECK (step BETWEEN 1 AND 3),
    -- Only a masked address is kept (for example a***@example.com), never the full one.
    recipient_masked text        NOT NULL,
    status           text        NOT NULL CHECK (status IN ('sent', 'failed')),
    error            text,
    sent_at          timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    version          integer     NOT NULL DEFAULT 1
);

-- Serves "what was sent for this invoice" lookups.
CREATE INDEX deliveries_invoice_idx ON deliveries (tenant_id, invoice_id);

-- Idempotency guard for send-reminder commands, written in the same transaction as the delivery.
CREATE TABLE processed_commands (
    command_id   text        PRIMARY KEY,
    processed_at timestamptz NOT NULL DEFAULT now()
);

-- Copy of pkg/platform/outbox/outbox.sql: events (reminder.delivered, reminder.failed) are
-- written here in the same transaction as the delivery and published by the relay.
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

-- Copy of the platform inbox table: an event is handled once per consumer.
CREATE TABLE processed_events (
    event_id     text        NOT NULL,
    consumer     text        NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, consumer)
);

-- Collections service schema. Every domain row carries tenant_id, created_at, updated_at and a
-- version column for optimistic locking.

-- One plan per overdue invoice.
CREATE TABLE reminder_plans (
    id            text        PRIMARY KEY,
    tenant_id     text        NOT NULL,
    invoice_id    text        NOT NULL,
    overdue_since date        NOT NULL,
    next_step     integer     NOT NULL CHECK (next_step >= 1),
    next_send_at  timestamptz,
    status        text        NOT NULL CHECK (status IN ('active', 'completed', 'cancelled')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    version       integer     NOT NULL DEFAULT 1,
    -- Planning the same invoice twice must not create a second plan.
    UNIQUE (tenant_id, invoice_id)
);

-- Serves GET /reminder-plans?status=.
CREATE INDEX reminder_plans_status_idx ON reminder_plans (tenant_id, status, created_at);

-- One row per ladder step of a plan.
CREATE TABLE reminders (
    id                 text        PRIMARY KEY,
    tenant_id          text        NOT NULL,
    plan_id            text        NOT NULL REFERENCES reminder_plans (id),
    invoice_id         text        NOT NULL,
    step               integer     NOT NULL CHECK (step >= 1),
    due_at             timestamptz NOT NULL,
    state              text        NOT NULL CHECK (state IN ('scheduled', 'sending', 'sent', 'suppressed', 'failed')),
    suppression_reason text,
    resume_at          timestamptz,
    -- A runner that leased this row until this time; another replica skips it until it passes.
    lease_until        timestamptz,
    attempts           integer     NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    version            integer     NOT NULL DEFAULT 1,
    -- A step exists once per plan.
    UNIQUE (plan_id, step)
);

-- Serves the runner's lease query (due reminders by state, oldest first).
CREATE INDEX reminders_due_idx ON reminders (state, due_at);

-- Serves GET /invoices/{invoice_id}/reminders (the timeline).
CREATE INDEX reminders_invoice_idx ON reminders (tenant_id, invoice_id, step);

-- Copy of pkg/platform/outbox/outbox.sql: send-reminder commands are written here in the same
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

-- Copy of the platform inbox table: an event is handled once per consumer.
CREATE TABLE processed_events (
    event_id     text        NOT NULL,
    consumer     text        NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, consumer)
);

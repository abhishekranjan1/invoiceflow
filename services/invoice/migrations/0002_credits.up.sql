-- Credits from resolved disputes, and the consumer dedupe table. Expand only: nothing is
-- changed or dropped, so the previous service version keeps working against this schema.

CREATE TABLE credits (
    id           text        PRIMARY KEY,
    tenant_id    text        NOT NULL,
    invoice_id   text        NOT NULL REFERENCES invoices (id),
    dispute_id   text        NOT NULL,
    amount_minor bigint      NOT NULL CHECK (amount_minor > 0),
    outcome      text        NOT NULL CHECK (outcome IN ('upheld', 'settled')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    version      integer     NOT NULL DEFAULT 1,
    -- One credit per dispute: a redelivered or repeated event can never credit twice.
    UNIQUE (tenant_id, dispute_id)
);

-- Loading an invoice reads its credits by invoice.
CREATE INDEX credits_invoice_idx ON credits (tenant_id, invoice_id);

-- Copy of the platform inbox table: an event is handled once per consumer.
CREATE TABLE processed_events (
    event_id     text        NOT NULL,
    consumer     text        NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, consumer)
);
